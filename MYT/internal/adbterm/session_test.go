package adbterm

import (
	"bytes"
	"net"
	"testing"
	"time"
)

// fakeConn 最小 net.Conn 桩：仅供 sendAck/writePacketLocked 拿到可写的 io.Writer
type fakeConn struct{ bytes.Buffer }

func (c *fakeConn) Read(b []byte) (int, error)         { return 0, net.ErrClosed }
func (c *fakeConn) Close() error                       { return nil }
func (c *fakeConn) LocalAddr() net.Addr                { return nil }
func (c *fakeConn) RemoteAddr() net.Addr               { return nil }
func (c *fakeConn) SetDeadline(t time.Time) error      { return nil }
func (c *fakeConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *fakeConn) SetWriteDeadline(t time.Time) error { return nil }

// countingWriter 统计 Write 调用次数（验证 writePacket 单缓冲单次写）
type countingWriter struct {
	bytes.Buffer
	writes int
}

func (w *countingWriter) Write(p []byte) (int, error) {
	w.writes++
	return w.Buffer.Write(p)
}

// TestWritePacketSingleWrite writePacket 必须"头+载荷"拼同一缓冲一次 Write，
// 两次 conn.Write 之间的并发交错窗口是拆包 corruption 的根源
func TestWritePacketSingleWrite(t *testing.T) {
	w := &countingWriter{}
	payload := []byte("abc")
	if err := writePacket(w, cmdWRTE, 1, 2, payload); err != nil {
		t.Fatalf("writePacket error: %v", err)
	}
	if w.writes != 1 {
		t.Fatalf("应单次 Write，实际 %d 次", w.writes)
	}
	if w.Buffer.Len() != headerLen+len(payload) {
		t.Fatalf("写入长度异常: %d", w.Buffer.Len())
	}
}

// TestHandshakeRecordsMaxPeerPayload 握手 CNXN 须记录设备端宣告的 max_payload
func TestHandshakeRecordsMaxPeerPayload(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	s := &Session{conn: client, closed: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- s.handshake() }()

	// 设备侧：收 CNXN → 回 CNXN（宣告 8192）→ 收 OPEN → 回 OKAY
	p, err := readPacket(server)
	if err != nil || p.cmd != cmdCNXN {
		t.Fatalf("未收到 CNXN: %v %+v", err, p)
	}
	if err := writePacket(server, cmdCNXN, adbVersion, 8192, nil); err != nil {
		t.Fatalf("回 CNXN 失败: %v", err)
	}
	p, err = readPacket(server)
	if err != nil || p.cmd != cmdOPEN {
		t.Fatalf("未收到 OPEN: %v %+v", err, p)
	}
	if err := writePacket(server, cmdOKAY, 7, p.arg0, nil); err != nil {
		t.Fatalf("回 OKAY 失败: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("handshake 失败: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handshake 超时")
	}
	if s.maxPeerPayload != 8192 {
		t.Fatalf("maxPeerPayload 未记录: %d", s.maxPeerPayload)
	}
	if s.remoteID != 7 {
		t.Fatalf("remoteID 异常: %d", s.remoteID)
	}
}

// TestHandshakeIgnoresAnomalousPayload 设备宣告异常值（0 / 超过本地上限）时不采用
func TestHandshakeIgnoresAnomalousPayload(t *testing.T) {
	for _, declared := range []uint32{0, maxPayload + 1, 1 << 30} {
		client, server := net.Pipe()
		s := &Session{conn: client, closed: make(chan struct{})}
		done := make(chan error, 1)
		go func() { done <- s.handshake() }()

		if _, err := readPacket(server); err != nil { // CNXN
			t.Fatal(err)
		}
		if err := writePacket(server, cmdCNXN, adbVersion, declared, nil); err != nil {
			t.Fatal(err)
		}
		p, err := readPacket(server) // OPEN
		if err != nil {
			t.Fatal(err)
		}
		if err := writePacket(server, cmdOKAY, 7, p.arg0, nil); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err != nil {
			t.Fatalf("declared=%d: handshake 失败: %v", declared, err)
		}
		if s.maxPeerPayload != 0 {
			t.Fatalf("declared=%d: 异常值不应被记录，got %d", declared, s.maxPeerPayload)
		}
		client.Close()
		server.Close()
	}
}

// TestWriteMaxPayload 单包载荷上限：本地与设备端取小，v2 再扣消息头
func TestWriteMaxPayload(t *testing.T) {
	cases := []struct {
		peer uint32
		v2   bool
		want int
	}{
		{0, true, defaultMaxPeerPayload - shellHeaderLen}, // 未协商 → 保守默认
		{0, false, defaultMaxPeerPayload},                 // 未协商 raw
		{8192, true, 8192 - shellHeaderLen},               // 协商值生效
		{8192, false, 8192},                               // raw 无消息头开销
		{100, true, 100 - shellHeaderLen},                 // 小协商值
		{maxPayload + 1, false, defaultMaxPeerPayload},    // 超限异常值回退默认
		{maxPayload, true, maxPayload - shellHeaderLen},   // 恰为本地值
	}
	for _, c := range cases {
		s := &Session{maxPeerPayload: c.peer, v2: c.v2}
		if got := s.writeMaxPayload(); got != c.want {
			t.Fatalf("peer=%d v2=%v: got %d want %d", c.peer, c.v2, got, c.want)
		}
	}
}

// TestWriteChunkedV2 超过单包上限时分片循环发送：每片独立 shellMessage+WRTE，
// 顺序保持、内容完整；对端不回 OKAY 时 Write 也必须返回（不引入 ACK 等待）
func TestWriteChunkedV2(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	s := &Session{
		conn:           client,
		localID:        1,
		remoteID:       2,
		v2:             true,
		maxPeerPayload: 100,
		closed:         make(chan struct{}),
	}

	// 设备侧读循环：只收集不回 ACK
	type got struct {
		cmd  uint32
		data []byte
	}
	packets := make(chan got, 16)
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer close(packets)
		for {
			p, err := readPacket(server)
			if err != nil {
				return
			}
			packets <- got{p.cmd, append([]byte(nil), p.data...)}
		}
	}()

	data := bytes.Repeat([]byte("x"), 200) // chunk=95 → 3 片：95+95+10
	if err := s.Write(data); err != nil {
		t.Fatalf("Write 失败: %v", err)
	}
	client.Close() // 结束设备读循环
	<-serverDone

	var payloads []byte
	n := 0
	for p := range packets {
		if p.cmd != cmdWRTE {
			t.Fatalf("应只有 WRTE，got %#x", p.cmd)
		}
		id, chunk, ok := parseShellMessage(p.data)
		if !ok || id != shStdin {
			t.Fatalf("第 %d 片消息异常: ok=%v id=%d", n, ok, id)
		}
		payloads = append(payloads, chunk...)
		n++
	}
	if n != 3 {
		t.Fatalf("应分 3 片，实际 %d", n)
	}
	if !bytes.Equal(payloads, data) {
		t.Fatalf("分片内容不完整: got %d bytes want %d", len(payloads), len(data))
	}
}

// TestWriteChunkedRaw raw 模式分片：载荷不加 shell 消息头
func TestWriteChunkedRaw(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	s := &Session{
		conn:           client,
		localID:        1,
		remoteID:       2,
		v2:             false,
		maxPeerPayload: 100,
		closed:         make(chan struct{}),
	}
	packets := make(chan []byte, 16)
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer close(packets)
		for {
			p, err := readPacket(server)
			if err != nil {
				return
			}
			packets <- append([]byte(nil), p.data...)
		}
	}()

	data := bytes.Repeat([]byte("y"), 250) // chunk=100 → 3 片
	if err := s.Write(data); err != nil {
		t.Fatalf("Write 失败: %v", err)
	}
	client.Close()
	<-serverDone

	var payloads []byte
	n := 0
	for chunk := range packets {
		payloads = append(payloads, chunk...)
		n++
	}
	if n != 3 {
		t.Fatalf("应分 3 片，实际 %d", n)
	}
	if !bytes.Equal(payloads, data) {
		t.Fatalf("分片内容不完整: got %d bytes want %d", len(payloads), len(data))
	}
}

// TestWriteWithinSingleChunk 未超限的数据不分片（单帧路径不回归）
func TestWriteWithinSingleChunk(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	s := &Session{
		conn:           client,
		localID:        1,
		remoteID:       2,
		v2:             true,
		maxPeerPayload: 4096,
		closed:         make(chan struct{}),
	}
	packets := make(chan uint32, 4)
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer close(packets)
		for {
			p, err := readPacket(server)
			if err != nil {
				return
			}
			packets <- p.cmd
		}
	}()

	if err := s.Write([]byte("ls\n")); err != nil {
		t.Fatalf("Write 失败: %v", err)
	}
	client.Close()
	<-serverDone

	n := 0
	for range packets {
		n++
	}
	if n != 1 {
		t.Fatalf("短输入应单帧，实际 %d 帧", n)
	}
}

// TestSendAckNotBlockedByWriteMu 锁解耦判据：writeMu 被长时间持有时，
// readLoop 的 ACK 仍能立即发出（原实现会死锁在写锁上）
func TestSendAckNotBlockedByWriteMu(t *testing.T) {
	s := &Session{conn: &fakeConn{}, closed: make(chan struct{})}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.sendAck(1, 2)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("sendAck 被 writeMu 阻塞（死锁环未消除）")
	}
}
