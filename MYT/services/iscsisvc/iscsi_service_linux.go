//go:build linux

package iscsisvc

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ListLocalDisks 获取本机（Linux）挂载磁盘分区列表
func (s *IscsiServiceWrapper) ListLocalDisks() ([]LocalDiskInfo, error) {
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var result []LocalDiskInfo
	seen := map[string]bool{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}
		dev, mount, fstype := fields[0], fields[1], fields[2]
		if !strings.HasPrefix(dev, "/dev/") || strings.HasPrefix(dev, "/dev/loop") {
			continue
		}
		if fstype == "squashfs" || fstype == "tmpfs" || fstype == "devtmpfs" || fstype == "overlay" {
			continue
		}
		if strings.HasPrefix(mount, "/boot") || strings.HasPrefix(mount, "/snap") {
			continue
		}
		if seen[mount] {
			continue
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(mount, &st); err != nil {
			continue
		}
		total := st.Blocks * uint64(st.Bsize)
		free := st.Bavail * uint64(st.Bsize)
		if total == 0 {
			continue
		}
		seen[mount] = true
		label := filepath.Base(mount)
		if mount == "/" {
			label = "Root"
		}
		result = append(result, LocalDiskInfo{
			Drive:      mount,
			Label:      label,
			TotalBytes: total,
			FreeBytes:  free,
		})
	}
	return result, nil
}

// isVirtualNic 是 Linux 桩（对齐 iscsi_service_darwin.go 的签名）：判断网卡是否
// 为虚拟网卡。Linux 最小实现恒返 false（不过滤），所有非回环 Up 网卡都出现在
// iSCSI 绑定的候选网卡列表中，由用户自行选择。
func isVirtualNic(name, mac string) bool {
	return false
}
