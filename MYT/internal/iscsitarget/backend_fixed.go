package iscsitarget

import (
	"fmt"
	"log"
	"os"
	"sync"
	"sync/atomic"
)

// FixedBackend 固定大小的磁盘映像文件
type FixedBackend struct {
	file *os.File
	size atomic.Int64
	mu   sync.Mutex
}

// NewFixedBackend 创建预分配（fixed）后端。
func NewFixedBackend(path string, sizeGB int64) (*FixedBackend, error) {
	size := sizeGB * 1024 * 1024 * 1024
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, fmt.Errorf("create image file: %w", err)
	}
	// Windows NTFS 必须在首次写文件尾部前开启稀疏标记，否则写 GPT 备份表会触发全盘填零卡死
	if err := setFileSparse(f); err != nil {
		log.Printf("[iSCSI Target] set sparse warning (%s): %v", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("stat image file: %w", err)
	}
	if info.Size() < size {
		if err := f.Truncate(size); err != nil {
			f.Close()
			return nil, fmt.Errorf("truncate image file: %w", err)
		}
	}
	b := &FixedBackend{file: f}
	b.size.Store(size)
	return b, nil
}

// OpenFixedBackend 打开预分配后端文件。
func OpenFixedBackend(path string) (*FixedBackend, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open image file: %w", err)
	}
	if err := setFileSparse(f); err != nil {
		log.Printf("[iSCSI Target] set sparse warning (%s): %v", path, err)
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("stat image file: %w", err)
	}
	b := &FixedBackend{file: f}
	b.size.Store(info.Size())
	return b, nil
}

// Read 读取后端数据块。
func (b *FixedBackend) Read(at int64, buf []byte) error {
	_, err := b.file.ReadAt(buf, at)
	return err
}

// Write 写入后端数据块。
func (b *FixedBackend) Write(at int64, buf []byte) error {
	_, err := b.file.WriteAt(buf, at)
	return err
}

// Size 返回后端容量。
func (b *FixedBackend) Size() int64 { return b.size.Load() }

// Sync 落盘同步（fsync）。
func (b *FixedBackend) Sync() error { return b.file.Sync() }

// Close 关闭后端文件。
func (b *FixedBackend) Close() error { return b.file.Close() }

// Truncate 扩大 FixedBackend 的大小（只能扩不能缩）
func (b *FixedBackend) Truncate(newSize int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cur := b.size.Load()
	if newSize <= cur {
		return fmt.Errorf("new size %d must be larger than current %d", newSize, cur)
	}
	if err := b.file.Truncate(newSize); err != nil {
		return fmt.Errorf("truncate image file: %w", err)
	}
	b.size.Store(newSize)
	return nil
}
