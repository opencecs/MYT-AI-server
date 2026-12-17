package iscsitarget

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestThinBackendV2EmptyAndFullReopenAndPartialBlockEOF(t *testing.T) {
	dir := t.TempDir()

	// 1. 新建空 thin 盘：用 Manager + LoadExisting 重启打开，不能被退化成 8B fixed 盘
	mgr1 := NewManager(dir)
	lun, err := mgr1.CreateAutoID("emptythin", 1, true, "")
	if err != nil {
		t.Fatalf("CreateAutoID empty thin: %v", err)
	}
	if err := lun.Backend.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	mgr2 := NewManager(dir)
	if err := mgr2.LoadExisting(); err != nil {
		t.Fatalf("LoadExisting empty thin: %v", err)
	}
	loaded, ok := mgr2.Get(lun.ID)
	if !ok {
		t.Fatalf("expected loaded thin LUN %d", lun.ID)
	}
	if !loaded.Thin || loaded.Type() != "thin" {
		t.Fatalf("expected thin type after reopen, got %s", loaded.Type())
	}
	if loaded.Backend.Size() != 1024*1024*1024 {
		t.Fatalf("expected 1GB size, got %d", loaded.Backend.Size())
	}

	// 2. 部分写末尾块：只写该 1MB 块前 512 字节，读回整块后面扇区不得报 io.EOF，须返回全零
	lastBlkOff := loaded.Backend.Size() - thinBlockSize
	payload := []byte("gpt-backup-head-partial")
	if err := loaded.Backend.Write(lastBlkOff, payload); err != nil {
		t.Fatalf("write last block start: %v", err)
	}
	tailBuf := make([]byte, 4096)
	if err := loaded.Backend.Read(lastBlkOff+512, tailBuf); err != nil {
		t.Fatalf("read unwritten tail of allocated block must not fail: %v", err)
	}
	if !bytes.Equal(tailBuf, make([]byte, 4096)) {
		t.Fatal("expected zero-filled tail on partially written block")
	}

	// 3. 写满最后一个 1MB 块（物理大小 > virtSize）再重启，依然必须识别为 thin 而非 fixed
	fullLastBlock := bytes.Repeat([]byte{0x5A}, thinBlockSize)
	if err := loaded.Backend.Write(lastBlkOff, fullLastBlock); err != nil {
		t.Fatalf("write full last block: %v", err)
	}
	if err := loaded.Backend.Write(0, bytes.Repeat([]byte{0x3C}, 4096)); err != nil {
		t.Fatalf("write LBA0: %v", err)
	}
	mgr2.CloseAll()

	mgr3 := NewManager(dir)
	if err := mgr3.LoadExisting(); err != nil {
		t.Fatalf("LoadExisting full thin: %v", err)
	}
	loadedFull, ok := mgr3.Get(lun.ID)
	if !ok || !loadedFull.Thin {
		t.Fatalf("full thin disk misdetected after reopen: ok=%v thin=%v", ok, loadedFull != nil && loadedFull.Thin)
	}
	gotLBA0 := make([]byte, 4096)
	if err := loadedFull.Backend.Read(0, gotLBA0); err != nil {
		t.Fatalf("read LBA0: %v", err)
	}
	if !bytes.Equal(gotLBA0, bytes.Repeat([]byte{0x3C}, 4096)) {
		t.Fatal("LBA0 data corrupted after full-thin reopen")
	}
	mgr3.CloseAll()
}

func TestThinBackendV1LegacyCompat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy_v1.img")
	const virtSize int64 = 1024 * 1024 * 1024
	const blkCount = (virtSize + thinBlockSize - 1) / thinBlockSize
	metaSize := int64((8 + blkCount + 1 + 4095) & ^4095)

	// 手工构造旧版无 Magic 头的 8 字节头 + 写块 2 的文件
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	var sizeBuf [8]byte
	binary.LittleEndian.PutUint64(sizeBuf[:], uint64(virtSize))
	if _, err := f.WriteAt(sizeBuf[:], 0); err != nil {
		t.Fatalf("write v1 header: %v", err)
	}
	if _, err := f.WriteAt([]byte("v1-payload"), metaSize+2*thinBlockSize); err != nil {
		t.Fatalf("write v1 data: %v", err)
	}
	if _, err := f.WriteAt([]byte{1}, 8+2); err != nil {
		t.Fatalf("write v1 bitmap: %v", err)
	}
	f.Close()

	b, thin, err := openBackend(path, "thin")
	if err != nil {
		t.Fatalf("openBackend legacy v1: %v", err)
	}
	defer b.Close()
	if !thin {
		t.Fatal("expected legacy v1 disk detected as thin")
	}
	got := make([]byte, len("v1-payload"))
	if err := b.Read(2*thinBlockSize, got); err != nil {
		t.Fatalf("read legacy v1: %v", err)
	}
	if string(got) != "v1-payload" {
		t.Fatalf("got %q, want v1-payload", got)
	}
}

func TestFixedBackendConcurrentTruncateSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "resize.img")
	fb, err := NewFixedBackend(path, 1)
	if err != nil {
		t.Fatalf("NewFixedBackend: %v", err)
	}
	defer fb.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 100; i++ {
			_ = fb.Size()
		}
	}()
	go func() {
		defer wg.Done()
		_ = fb.Truncate(fb.Size() + 4096)
	}()
	wg.Wait()
}

func TestProtocolFBitAndSenseFramingAndMultiBatchRead(t *testing.T) {
	// 1. 验证 FBit / SetFBit 在 byte 1 bit 7，IBit 在 byte 0 bit 6
	var b BHS
	b.SetOpcode(OpR2T)
	b.SetFBit(true)
	if !b.FBit() || b[1]&0x80 == 0 || b.IBit() {
		t.Fatalf("FBit encoding wrong: b0=0x%02x b1=0x%02x", b[0], b[1])
	}

	// 2. 使用 net.Pipe 测试 multi-batch READ BufferOffset 累加、Sense 2B 前缀与 NOP-In StatSN 不递增
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	dir := t.TempDir()
	mgr := NewManager(dir)
	lun, err := mgr.CreateAutoID("disk1", 1, true, "")
	if err != nil {
		t.Fatalf("CreateAutoID: %v", err)
	}
	defer mgr.CloseAll()

	// 写入 16KB 模式数据（每扇区带递增编号）
	writeData := make([]byte, 16*1024)
	for i := 0; i < len(writeData); i += 512 {
		binary.BigEndian.PutUint32(writeData[i:], uint32(i/512+1))
	}
	if err := lun.Backend.Write(0, writeData); err != nil {
		t.Fatalf("Backend.Write: %v", err)
	}

	sess := &Session{
		Conn:                serverConn,
		IQN:                 "iqn.2024.com.myt:disk.disk1",
		StatSN:              10,
		LUNManager:          &SingleLUNProvider{Mgr: mgr, LunID: lun.ID},
		MaxRecvLen:          262144,
		InitiatorMaxRecvLen: 4096, // 强制把 16KB 读分成 4 个 batch
		MaxBurstLen:         65536,
		done:                make(chan struct{}),
	}
	sess.Active.Store(true)

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Test 1: unsolicited NOP-In ping must NOT increment StatSN (stays 10)
		if !sess.sendNOPInPing() {
			t.Error("sendNOPInPing failed")
			return
		}
		// Test 2: multi-batch READ(10) of 32 blocks (16KB), InitiatorMaxRecvLen=4096 -> 4 PDUs with BufferOffset 0,4096,8192,12288
		var readBHS BHS
		readBHS.SetOpcode(OpScsiCmd)
		readBHS.SetITT(0x1234)
		cdb := readBHS[32:48]
		cdb[0] = OpRead10
		binary.BigEndian.PutUint32(cdb[2:6], 0)
		binary.BigEndian.PutUint16(cdb[7:9], 32)
		sess.handleSCSICmd(&PDU{BasicHeader: readBHS})

		// Test 3: unsupported opcode triggers CHECK CONDITION with 2-byte SenseLength prefix
		var badBHS BHS
		badBHS.SetOpcode(OpScsiCmd)
		badBHS.SetITT(0x5678)
		badBHS[32] = OpUnmap
		sess.handleSCSICmd(&PDU{BasicHeader: badBHS})

		// Test 4: INQUIRY VPD 0x83 + MODE SENSE(6) page 0x08
		var inqBHS BHS
		inqBHS.SetOpcode(OpScsiCmd)
		inqBHS.SetITT(0x9abc)
		inqBHS[32] = OpInquiry
		inqBHS[33] = 0x01 // EVPD
		inqBHS[34] = 0x83
		binary.BigEndian.PutUint16(inqBHS[35:37], 255)
		sess.handleSCSICmd(&PDU{BasicHeader: inqBHS})

		var msBHS BHS
		msBHS.SetOpcode(OpScsiCmd)
		msBHS.SetITT(0xdef0)
		msBHS[32] = OpModeSense6
		msBHS[34] = 0x08 // Caching page
		msBHS[36] = 64
		sess.handleSCSICmd(&PDU{BasicHeader: msBHS})
	}()

	// Verify NOP-In ping StatSN=10 (next status PDU must still be 10)
	nopPDU, err := ReadPDU(clientConn, false, false)
	if err != nil {
		t.Fatalf("read nop-in: %v", err)
	}
	if nopPDU.BasicHeader.StatSN() != 10 {
		t.Fatalf("unsolicited NOP-In StatSN=%d, want 10", nopPDU.BasicHeader.StatSN())
	}

	// Verify 4 Data-In batches and their BufferOffsets
	assembled := make([]byte, 16*1024)
	for i := 0; i < 4; i++ {
		dpdu, err := ReadPDU(clientConn, false, false)
		if err != nil {
			t.Fatalf("read data-in %d: %v", i, err)
		}
		if dpdu.BasicHeader.Opcode() != OpScsiDataIn {
			t.Fatalf("batch %d opcode=0x%02x, want Data-In", i, dpdu.BasicHeader.Opcode())
		}
		bufOff := binary.BigEndian.Uint32(dpdu.BasicHeader[40:44])
		wantOff := uint32(i * 4096)
		if bufOff != wantOff {
			t.Fatalf("batch %d BufferOffset=%d, want %d", i, bufOff, wantOff)
		}
		if i == 3 && dpdu.BasicHeader.StatSN() != 10 {
			t.Fatalf("final Data-In StatSN=%d, want 10 (after NOP-In did not consume)", dpdu.BasicHeader.StatSN())
		}
		copy(assembled[bufOff:], dpdu.Data)
	}
	if !bytes.Equal(assembled, writeData) {
		t.Fatal("multi-batch READ reassembled payload corrupted")
	}

	// Verify SCSI Response SenseLength prefix (2 bytes BE = 18, total 20 bytes)
	respPDU, err := ReadPDU(clientConn, false, false)
	if err != nil {
		t.Fatalf("read scsi resp: %v", err)
	}
	if len(respPDU.Data) != 20 || binary.BigEndian.Uint16(respPDU.Data[:2]) != 18 {
		t.Fatalf("unexpected sense framing: len=%d prefix=%v", len(respPDU.Data), respPDU.Data[:2])
	}
	if respPDU.BasicHeader.StatSN() != 11 {
		t.Fatalf("scsi resp StatSN=%d, want 11", respPDU.BasicHeader.StatSN())
	}

	// Verify VPD 0x83 contains IQN
	vpdPDU, err := ReadPDU(clientConn, false, false)
	if err != nil {
		t.Fatalf("read vpd 0x83: %v", err)
	}
	if vpdPDU.Data[1] != 0x83 || !bytes.Contains(vpdPDU.Data, []byte(sess.IQN)) {
		t.Fatalf("VPD 0x83 missing page/IQN: %x", vpdPDU.Data)
	}

	// Verify MODE SENSE(6) Caching Page has WCE=1
	msPDU, err := ReadPDU(clientConn, false, false)
	if err != nil {
		t.Fatalf("read mode sense 6: %v", err)
	}
	if len(msPDU.Data) < 7 || msPDU.Data[4] != 0x08 || (msPDU.Data[6]&0x04) == 0 {
		t.Fatalf("MODE SENSE(6) missing WCE=1 caching page: %x", msPDU.Data)
	}

	<-done
}

func TestWriteR2TWithInterleavedNopOutAndPipelinedCmd(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	mgr := NewManager(t.TempDir())
	lun, err := mgr.CreateAutoID("diskw", 1, true, "")
	if err != nil {
		t.Fatalf("CreateAutoID: %v", err)
	}
	defer mgr.CloseAll()

	sess := &Session{
		Conn:                serverConn,
		IQN:                 "iqn.2024.com.myt:disk.diskw",
		StatSN:              1,
		LUNManager:          &SingleLUNProvider{Mgr: mgr, LunID: lun.ID},
		MaxRecvLen:          262144,
		InitiatorMaxRecvLen: 262144,
		MaxBurstLen:         65536,
		done:                make(chan struct{}),
	}
	sess.Active.Store(true)

	go func() {
		sess.handleFullFeature(NewTarget("127.0.0.1:0", nil))
		close(sess.done)
	}()

	// Send WRITE(10) 4KB without immediate data -> target sends R2T
	var wBHS BHS
	wBHS.SetOpcode(OpWrite10)
	wBHS.SetOpcode(OpScsiCmd)
	wBHS.SetFBit(true)
	wBHS.SetITT(0x2222)
	binary.BigEndian.PutUint32(wBHS[20:24], 4096)
	binary.BigEndian.PutUint32(wBHS[32+2:], 10) // LBA 10
	binary.BigEndian.PutUint16(wBHS[32+7:], 8)  // 8 blocks = 4KB
	wBHS[32] = OpWrite10
	if err := WritePDU(clientConn, &PDU{BasicHeader: wBHS}, false, false); err != nil {
		t.Fatalf("write SCSI WRITE: %v", err)
	}

	// Expect R2T with F-bit set (byte1&0x80) and StatSN == 1 (unincremented)
	r2tPDU, err := ReadPDU(clientConn, false, false)
	if err != nil {
		t.Fatalf("read R2T: %v", err)
	}
	if r2tPDU.BasicHeader.Opcode() != OpR2T || !r2tPDU.BasicHeader.FBit() || r2tPDU.BasicHeader.StatSN() != 1 {
		t.Fatalf("unexpected R2T: op=0x%02x fbit=%v statsn=%d", r2tPDU.BasicHeader.Opcode(), r2tPDU.BasicHeader.FBit(), r2tPDU.BasicHeader.StatSN())
	}

	// Send interleaved NOP-Out ping + pipelined TEST UNIT READY before Data-Out!
	var nopBHS BHS
	nopBHS.SetOpcode(OpNopOut)
	nopBHS.SetFBit(true)
	nopBHS.SetITT(0x3333)
	if err := WritePDU(clientConn, &PDU{BasicHeader: nopBHS, Data: []byte("ping")}, false, false); err != nil {
		t.Fatalf("write nop-out: %v", err)
	}
	nopResp, err := ReadPDU(clientConn, false, false)
	if err != nil || nopResp.BasicHeader.Opcode() != OpNopIn || string(nopResp.Data) != "ping" {
		t.Fatalf("unexpected nop-in during R2T: err=%v pdu=%v", err, nopResp)
	}

	var turBHS BHS
	turBHS.SetOpcode(OpScsiCmd)
	turBHS.SetFBit(true)
	turBHS.SetITT(0x4444)
	if err := WritePDU(clientConn, &PDU{BasicHeader: turBHS}, false, false); err != nil {
		t.Fatalf("write pipelined TUR: %v", err)
	}

	// Now send solicited Data-Out for R2T
	payload := bytes.Repeat([]byte{0x7E}, 4096)
	var dataBHS BHS
	dataBHS.SetOpcode(OpScsiDataOut)
	dataBHS.SetFBit(true)
	dataBHS.SetITT(0x2222)
	dataBHS.SetTTT(r2tPDU.BasicHeader.TTT())
	binary.BigEndian.PutUint32(dataBHS[40:44], 0)
	if err := WritePDU(clientConn, &PDU{BasicHeader: dataBHS, Data: payload}, false, false); err != nil {
		t.Fatalf("write data-out: %v", err)
	}

	// Expect WRITE response, then queued TUR response, then logout cleanly
	wResp, err := ReadPDU(clientConn, false, false)
	if err != nil || wResp.BasicHeader.ITT() != 0x2222 || wResp.BasicHeader[BHSByte3] != StatusGood {
		t.Fatalf("unexpected write resp: err=%v pdu=%v", err, wResp)
	}
	turResp, err := ReadPDU(clientConn, false, false)
	if err != nil || turResp.BasicHeader.ITT() != 0x4444 || turResp.BasicHeader[BHSByte3] != StatusGood {
		t.Fatalf("unexpected queued TUR resp: err=%v pdu=%v", err, turResp)
	}

	got := make([]byte, 4096)
	if err := lun.Backend.Read(10*BlockSize, got); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("written data mismatch: err=%v", err)
	}

	var loBHS BHS
	loBHS.SetOpcode(OpLogoutReq)
	loBHS.SetFBit(true)
	loBHS.SetITT(0x5555)
	_ = WritePDU(clientConn, &PDU{BasicHeader: loBHS}, false, false)
	loResp, err := ReadPDU(clientConn, false, false)
	if err != nil && err != io.EOF {
		t.Fatalf("read logout resp: %v", err)
	}
	if err == nil && loResp.BasicHeader.Opcode() != OpLogoutResp {
		t.Fatalf("expected LogoutResp, got 0x%02x", loResp.BasicHeader.Opcode())
	}
	<-sess.done
}

func TestWriteR2TEmptyDataOutAbortsWithoutHang(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	mgr := NewManager(t.TempDir())
	lun, err := mgr.CreateAutoID("diskempty", 1, true, "")
	if err != nil {
		t.Fatalf("CreateAutoID: %v", err)
	}
	defer mgr.CloseAll()

	sess := &Session{
		Conn:                serverConn,
		IQN:                 "iqn.2024.com.myt:disk.diskempty",
		StatSN:              1,
		LUNManager:          &SingleLUNProvider{Mgr: mgr, LunID: lun.ID},
		MaxRecvLen:          262144,
		InitiatorMaxRecvLen: 262144,
		MaxBurstLen:         65536,
		done:                make(chan struct{}),
	}
	sess.Active.Store(true)

	go func() {
		sess.handleFullFeature(NewTarget("127.0.0.1:0", nil))
		close(sess.done)
	}()

	var wBHS BHS
	wBHS.SetOpcode(OpScsiCmd)
	wBHS.SetFBit(true)
	wBHS.SetITT(0x6666)
	binary.BigEndian.PutUint32(wBHS[20:24], 4096)
	binary.BigEndian.PutUint32(wBHS[32+2:], 0)
	binary.BigEndian.PutUint16(wBHS[32+7:], 8)
	wBHS[32] = OpWrite10
	if err := WritePDU(clientConn, &PDU{BasicHeader: wBHS}, false, false); err != nil {
		t.Fatalf("write SCSI WRITE: %v", err)
	}

	r2tPDU, err := ReadPDU(clientConn, false, false)
	if err != nil || r2tPDU.BasicHeader.Opcode() != OpR2T {
		t.Fatalf("expected R2T, err=%v pdu=%v", err, r2tPDU)
	}

	// 发送 0 字节异常 Data-Out PDU，Target 必须报错中止而非死循环
	var emptyDataBHS BHS
	emptyDataBHS.SetOpcode(OpScsiDataOut)
	emptyDataBHS.SetFBit(true)
	emptyDataBHS.SetITT(0x6666)
	emptyDataBHS.SetTTT(r2tPDU.BasicHeader.TTT())
	if err := WritePDU(clientConn, &PDU{BasicHeader: emptyDataBHS}, false, false); err != nil {
		t.Fatalf("write empty data-out: %v", err)
	}

	respPDU, err := ReadPDU(clientConn, false, false)
	if err != nil {
		t.Fatalf("read error resp: %v", err)
	}
	if respPDU.BasicHeader.Opcode() != OpScsiResp || respPDU.BasicHeader[BHSByte3] != StatusCheckCond {
		t.Fatalf("expected CHECK CONDITION response, got op=0x%02x status=0x%02x", respPDU.BasicHeader.Opcode(), respPDU.BasicHeader[BHSByte3])
	}
	<-sess.done
	if sess.Active.Load() {
		t.Fatal("session should be inactive after empty Data-Out abort")
	}
}

func TestLoginRejectsConcurrentlyRemovedEntry(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	mgr := NewManager(t.TempDir())
	lun, err := mgr.CreateAutoID("race1", 1, true, "")
	if err != nil {
		t.Fatalf("CreateAutoID: %v", err)
	}
	defer mgr.CloseAll()

	iqn := "iqn.2024.com.myt:disk.race1"
	target := NewTarget("127.0.0.1:0", []*TargetEntry{
		{IQN: iqn, LUNs: &SingleLUNProvider{Mgr: mgr, LunID: lun.ID}},
	})

	sess := &Session{
		Conn:                serverConn,
		MaxRecvLen:          DefaultMaxRecvDataSegmentLength,
		InitiatorMaxRecvLen: DefaultMaxRecvDataSegmentLength,
		MaxBurstLen:         DefaultMaxBurstLength,
		done:                make(chan struct{}),
	}

	loginErrCh := make(chan error, 1)
	go func() {
		loginErrCh <- sess.handleLogin(target)
	}()

	// Step 1: SecurityNegotiation -> OperationalNegot (binds TargetName/IQN)
	var bhs1 BHS
	bhs1.SetOpcode(OpLoginReq)
	bhs1.SetLoginStage(StageSecurityNegotiation, StageOperationalNegot)
	bhs1[1] |= 0x80 // T-bit
	bhs1.SetITT(0x1111)
	kv1 := BuildKeyValue(map[string]string{
		"InitiatorName": "iqn.test:init",
		"TargetName":    iqn,
		"SessionType":   "Normal",
		"AuthMethod":    "None",
	})
	bhs1.SetDataSegLen(uint32(len(kv1)))
	if err := WritePDU(clientConn, &PDU{BasicHeader: bhs1, Data: kv1}, false, false); err != nil {
		t.Fatalf("write login stage1: %v", err)
	}
	resp1, err := ReadPDU(clientConn, false, false)
	if err != nil || resp1.BasicHeader.Opcode() != OpLoginResp {
		t.Fatalf("read login stage1 resp: err=%v pdu=%v", err, resp1)
	}

	// Simulate concurrent DeleteDisk removing the entry before FullFeature transition
	target.RemoveEntry(iqn)

	// Step 2: OperationalNegot -> FullFeature
	var bhs2 BHS
	bhs2.SetOpcode(OpLoginReq)
	bhs2.SetLoginStage(StageOperationalNegot, StageFullFeature)
	bhs2[1] |= 0x80 // T-bit
	bhs2.SetITT(0x1112)
	kv2 := BuildKeyValue(map[string]string{
		"HeaderDigest": "None",
		"DataDigest":   "None",
	})
	bhs2.SetDataSegLen(uint32(len(kv2)))
	if err := WritePDU(clientConn, &PDU{BasicHeader: bhs2, Data: kv2}, false, false); err != nil {
		t.Fatalf("write login stage2: %v", err)
	}
	resp2, err := ReadPDU(clientConn, false, false)
	if err != nil {
		t.Fatalf("read login reject resp: %v", err)
	}
	if resp2.BasicHeader.Opcode() != OpLoginResp || resp2.BasicHeader[36] != LoginInitiatorErr {
		t.Fatalf("expected login reject, got op=0x%02x statusClass=0x%02x", resp2.BasicHeader.Opcode(), resp2.BasicHeader[36])
	}
	if err := <-loginErrCh; err == nil {
		t.Fatal("expected handleLogin to return error when target entry removed concurrently")
	}
	if len(target.GetActiveIQNs()) != 0 {
		t.Fatalf("removed entry must not be registered in activeConns, got %v", target.GetActiveIQNs())
	}
}
