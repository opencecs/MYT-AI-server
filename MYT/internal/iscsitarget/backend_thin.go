package iscsitarget

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"sync"
)

// ThinBackend 动态扩展（thin provisioning）的磁盘映像文件
type ThinBackend struct {
	file      *os.File
	size      int64
	blkSize   int64
	dataOff   int64
	bitmapOff int64
	blkCount  int64
	mu        sync.Mutex

	// bitmap 内存缓存：启动时读入，避免每次写都做 file.ReadAt 查 allocation 状态。
	// 新分配块的 bitmap 字节在 Write 内即时 WriteAt 落文件（与数据同走 page cache，
	// 由 Sync 统一持久化）——保证 target 进程崩溃（page cache 不丢）后重开映像时
	// bitmap 与数据一致，不会把已写块误判为未分配而读出全零
	bitmap []byte
}

const (
	thinBlockSize = 1024 * 1024 // 1MB per block
	thinMagic     = "MYTTHIN1"  // v2 带 Magic 头：[0:8] magic, [8:16] virtSize, [16:...] bitmap
)

// NewThinBackend 创建稀疏（thin）后端（v2 带 Magic 头并预置元数据区大小）。
func NewThinBackend(path string, sizeGB int64) (*ThinBackend, error) {
	size := sizeGB * 1024 * 1024 * 1024
	blkCount := (size + thinBlockSize - 1) / thinBlockSize

	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, fmt.Errorf("create thin image file: %w", err)
	}
	if err := setFileSparse(f); err != nil {
		log.Printf("[iSCSI Target] set sparse warning (%s): %v", path, err)
	}

	const bitmapOff = int64(16)
	metaSize := bitmapOff + blkCount + 1
	metaSize = (metaSize + 4095) & ^4095

	b := &ThinBackend{
		file:      f,
		size:      size,
		blkSize:   thinBlockSize,
		dataOff:   metaSize,
		bitmapOff: bitmapOff,
		blkCount:  blkCount,
	}

	var header [16]byte
	copy(header[:8], thinMagic)
	binary.LittleEndian.PutUint64(header[8:16], uint64(size))
	if _, err := f.WriteAt(header[:], 0); err != nil {
		f.Close()
		return nil, fmt.Errorf("write thin metadata: %w", err)
	}
	if err := f.Truncate(metaSize); err != nil {
		f.Close()
		return nil, fmt.Errorf("truncate thin metadata: %w", err)
	}

	// 初始化 bitmap（全零=全未分配），新建文件不需要读磁盘
	b.bitmap = make([]byte, blkCount+1)

	return b, nil
}

// OpenThinBackend 打开稀疏后端文件（兼容 v2 Magic 头与历史 v1 无 Magic 头）。
func OpenThinBackend(path string) (*ThinBackend, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open thin image file: %w", err)
	}
	if err := setFileSparse(f); err != nil {
		log.Printf("[iSCSI Target] set sparse warning (%s): %v", path, err)
	}

	var header [16]byte
	n, err := f.ReadAt(header[:], 0)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		f.Close()
		return nil, fmt.Errorf("read thin metadata: %w", err)
	}

	var size int64
	var bitmapOff int64
	if n >= 16 && bytes.Equal(header[:8], []byte(thinMagic)) {
		size = int64(binary.LittleEndian.Uint64(header[8:16]))
		bitmapOff = 16
	} else if n >= 8 {
		size = int64(binary.LittleEndian.Uint64(header[:8]))
		bitmapOff = 8
	} else {
		f.Close()
		return nil, fmt.Errorf("invalid thin metadata size: %d", n)
	}
	if size <= 0 {
		f.Close()
		return nil, fmt.Errorf("invalid thin virtual size: %d", size)
	}

	blkCount := (size + thinBlockSize - 1) / thinBlockSize
	metaSize := bitmapOff + blkCount + 1
	metaSize = (metaSize + 4095) & ^4095

	// 读入 bitmap 到内存缓存（允许新/部分写入文件的 EOF/UnexpectedEOF，真实 I/O 错误直接失败）
	bitmap := make([]byte, blkCount+1)
	if _, err := f.ReadAt(bitmap[:blkCount], bitmapOff); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		f.Close()
		return nil, fmt.Errorf("read thin bitmap: %w", err)
	}

	return &ThinBackend{
		file:      f,
		size:      size,
		blkSize:   thinBlockSize,
		dataOff:   metaSize,
		bitmapOff: bitmapOff,
		blkCount:  blkCount,
		bitmap:    bitmap,
	}, nil
}

func (b *ThinBackend) isAllocated(blk int64) bool {
	return b.bitmap[blk] == 1
}

func (b *ThinBackend) blockFileOffset(blk int64) int64 {
	return b.dataOff + blk*b.blkSize
}

// Read 读取稀疏后端数据块。
func (b *ThinBackend) Read(at int64, buf []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	offset := at
	remaining := len(buf)
	bufOff := 0

	for remaining > 0 {
		blk := offset / b.blkSize
		blkOff := offset % b.blkSize
		toRead := int64(remaining)
		if toRead > b.blkSize-blkOff {
			toRead = b.blkSize - blkOff
		}

		if blk >= b.blkCount {
			return fmt.Errorf("read beyond virtual size")
		}

		dst := buf[bufOff : bufOff+int(toRead)]
		if !b.isAllocated(blk) {
			clear(dst)
		} else {
			n, err := b.file.ReadAt(dst, b.blockFileOffset(blk)+blkOff)
			if err != nil {
				if errors.Is(err, io.EOF) {
					// 已分配 1MB 块仅写入了前部分（如文件尾部），未落盘字节按语义补零
					clear(dst[n:])
				} else {
					return err
				}
			}
		}

		offset += toRead
		bufOff += int(toRead)
		remaining -= int(toRead)
	}

	return nil
}

// Write 写入稀疏后端数据块。
func (b *ThinBackend) Write(at int64, buf []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	offset := at
	remaining := len(buf)
	bufOff := 0
	firstNew, lastNew := int64(-1), int64(-1)

	for remaining > 0 {
		blk := offset / b.blkSize
		blkOff := offset % b.blkSize
		toWrite := int64(remaining)
		if toWrite > b.blkSize-blkOff {
			toWrite = b.blkSize - blkOff
		}

		if blk >= b.blkCount {
			return fmt.Errorf("write beyond virtual size")
		}

		if _, err := b.file.WriteAt(buf[bufOff:bufOff+int(toWrite)], b.blockFileOffset(blk)+blkOff); err != nil {
			return err
		}

		if !b.isAllocated(blk) {
			b.bitmap[blk] = 1
			if firstNew < 0 || blk < firstNew {
				firstNew = blk
			}
			if blk > lastNew {
				lastNew = blk
			}
		}

		offset += toWrite
		bufOff += int(toWrite)
		remaining -= int(toWrite)
	}

	if firstNew >= 0 {
		if _, err := b.file.WriteAt(b.bitmap[firstNew:lastNew+1], b.bitmapOff+firstNew); err != nil {
			return fmt.Errorf("persist bitmap: %w", err)
		}
	}
	return nil
}

// Sync 持久化数据与 bitmap 到物理介质。bitmap 已随 Write 即时写入文件，
// 这里一次 file.Sync 把所有脏页（数据 + bitmap）刷下即可
func (b *ThinBackend) Sync() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.file.Sync()
}

// Size 返回后端容量。
func (b *ThinBackend) Size() int64  { return b.size }
// Close 关闭后端文件。
func (b *ThinBackend) Close() error { return b.file.Close() }
