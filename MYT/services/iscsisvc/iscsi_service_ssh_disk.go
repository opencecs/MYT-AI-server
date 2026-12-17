package iscsisvc

import (
	"fmt"
	"log"
	"strings"
	"time"
)

// autoInitDiskSSH 自动初始化 iSCSI 磁盘（与 SDK 一致：sfdisk/fdisk GPT 分区 → 仅无文件系统时 mkfs.ext4 分区）
func (s *IscsiServiceWrapper) autoInitDiskSSH(deviceIP, device string) (string, error) {
	safeDev, err := validateBlockDevPath(device)
	if err != nil {
		return "", err
	}
	device = safeDev
	qDev := shellEscape(device)

	s.sshSudo(deviceIP, fmt.Sprintf("partprobe %s 2>/dev/null || true; udevadm settle -t 3 2>/dev/null || true", qDev))

	// Step 1: 检查分区是否已存在（兼容 /dev/sdX1 和 /dev/sdX-part1 命名）
	partition := s.findExistingPartitionSSH(deviceIP, device)
	if partition != "" {
		safePart, err := validateBlockDevPath(partition)
		if err != nil {
			return "", err
		}
		partition = safePart
		qPart := shellEscape(partition)
		log.Printf("[iSCSI] 分区 %s 已存在，检查现有文件系统", partition)

		// 安全防护：已有完好文件系统则绝不重新格式化；blkid 超时/异常同样禁止格式化
		blkidOut, blkidErr := s.sshSudoChecked(deviceIP, fmt.Sprintf("blkid %s", qPart))
		if blkidErr == nil && strings.Contains(blkidOut, "TYPE=") {
			log.Printf("[iSCSI] 分区 %s 文件系统完好(%s)，跳过格式化", partition, strings.TrimSpace(blkidOut))
			return partition, nil
		}
		if blkidErr != nil && !strings.HasPrefix(blkidErr.Error(), "exit 2:") {
			return "", fmt.Errorf("检测分区 %s 文件系统失败（为防数据丢失已中止格式化）: %w", partition, blkidErr)
		}
		if blkidErr == nil && strings.TrimSpace(blkidOut) != "" {
			return "", fmt.Errorf("分区 %s 存在未知数据(%s)，拒绝自动格式化", partition, strings.TrimSpace(blkidOut))
		}
		log.Printf("[iSCSI] 分区 %s 无文件系统，准备格式化为 ext4", partition)
	} else {
		// Step 2: GPT 分区（优先 sfdisk，fallback fdisk，最后 parted）
		log.Printf("[iSCSI] 对 %s 执行 GPT 分区", device)

		sfdiskPath, _ := s.sshSudo(deviceIP, "which sfdisk 2>/dev/null")
		fdiskPath, _ := s.sshSudo(deviceIP, "which fdisk 2>/dev/null")
		partedPath, _ := s.sshSudo(deviceIP, "which parted 2>/dev/null")

		if strings.TrimSpace(sfdiskPath) != "" {
			out, err := s.sshSudoChecked(deviceIP, fmt.Sprintf("printf 'label: gpt\\n, L\\n' | sfdisk -q %s", qDev))
			log.Printf("[iSCSI] sfdisk %s: out=%q err=%v", device, out, err)
			if err != nil {
				return "", fmt.Errorf("sfdisk 分区失败: %w (%s)", err, out)
			}
		} else if strings.TrimSpace(fdiskPath) != "" {
			out, err := s.sshSudoChecked(deviceIP, fmt.Sprintf("printf 'g\\nn\\n1\\n\\n\\nw\\n' | fdisk %s", qDev))
			log.Printf("[iSCSI] fdisk %s: out=%q err=%v", device, out, err)
			if err != nil {
				return "", fmt.Errorf("fdisk 分区失败: %w (%s)", err, out)
			}
		} else if strings.TrimSpace(partedPath) != "" {
			out, err := s.sshSudoChecked(deviceIP, fmt.Sprintf("parted -s %s mklabel gpt mkpart primary 0%% 100%% 2>&1", qDev))
			log.Printf("[iSCSI] parted %s: out=%q err=%v", device, out, err)
			if err != nil {
				return "", fmt.Errorf("parted 分区失败: %w (%s)", err, out)
			}
		} else {
			return "", fmt.Errorf("自动分区失败: 需要 sfdisk、fdisk 或 parted，请安装其一")
		}

		// Step 3: 通知内核重读分区表 + 等待分区设备出现
		s.sshSudo(deviceIP, fmt.Sprintf("partprobe %s 2>/dev/null || true; udevadm settle -t 3 2>/dev/null || sleep 1", qDev))

		lsOut, _ := s.sshSudo(deviceIP, fmt.Sprintf("ls %s* 2>/dev/null || true", qDev))
		log.Printf("[iSCSI] 分区后 %s*: %s", device, lsOut)

		partition = s.findExistingPartitionSSH(deviceIP, device)
		if partition == "" {
			lsblkOut, _ := s.sshSudo(deviceIP, fmt.Sprintf("lsblk %s 2>/dev/null || true", qDev))
			return "", fmt.Errorf("分区后未找到分区设备 (ls %s*: %s, lsblk: %s)", device, lsOut, lsblkOut)
		}
		safePart, err := validateBlockDevPath(partition)
		if err != nil {
			return "", err
		}
		partition = safePart
		log.Printf("[iSCSI] 分区完成: %s", partition)
	}

	// Step 4: mkfs.ext4 格式化分区（lazy init 跳过全盘 inode 写入，大磁盘秒级完成）
	qPart := shellEscape(partition)
	out, err := s.sshSudoLongChecked(deviceIP,
		fmt.Sprintf("mkfs.ext4 -F -E lazy_itable_init=1,lazy_journal_init=1 %s", qPart),
		600*time.Second)
	log.Printf("[iSCSI] mkfs.ext4 %s: out=%q err=%v", partition, out, err)
	if err != nil {
		return "", fmt.Errorf("格式化失败: %w (%s)", err, out)
	}

	probe, _ := s.sshSudo(deviceIP, fmt.Sprintf("blkid %s 2>/dev/null || true", qPart))
	if !strings.Contains(probe, `TYPE="ext4"`) && !strings.Contains(probe, "TYPE=ext4") {
		return "", fmt.Errorf("格式化后未检测到 ext4 文件系统: %s", probe)
	}

	return partition, nil
}

// findExistingPartitionSSH 查找设备的第一个分区（兼容不同命名：sdX1, sdXp1, sdX-part1）
func (s *IscsiServiceWrapper) findExistingPartitionSSH(deviceIP, device string) string {
	safeDev, err := validateBlockDevPath(device)
	if err != nil {
		return ""
	}
	candidates := []string{
		safeDev + "1",
		safeDev + "p1",
		safeDev + "-part1",
	}
	for _, c := range candidates {
		out, _ := s.sshSudo(deviceIP, fmt.Sprintf("test -b %s && echo exists", shellEscape(c)))
		if strings.TrimSpace(out) == "exists" {
			return c
		}
	}
	out, _ := s.sshSudo(deviceIP, fmt.Sprintf("ls %s* 2>/dev/null | head -2", shellEscape(safeDev)))
	for _, line := range strings.Fields(out) {
		if line != safeDev && strings.HasPrefix(line, safeDev) {
			if valid, err := validateBlockDevPath(line); err == nil {
				return valid
			}
		}
	}
	return ""
}

// findFirstPartitionSSH 查找设备的第一个分区，无分区则返回整盘设备
func (s *IscsiServiceWrapper) findFirstPartitionSSH(deviceIP, device string) (string, error) {
	safeDev, err := validateBlockDevPath(device)
	if err != nil {
		return "", err
	}
	out, _ := s.sshSudo(deviceIP, fmt.Sprintf("ls %s* 2>/dev/null", shellEscape(safeDev)))
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && line != safeDev && strings.HasPrefix(line, safeDev) {
			if valid, err := validateBlockDevPath(line); err == nil {
				return valid, nil
			}
		}
	}
	return safeDev, nil
}

// mountIscsiFilesystemSSH 挂载 iSCSI 文件系统到 /mnt/iscsi
func (s *IscsiServiceWrapper) mountIscsiFilesystemSSH(deviceIP, partition string) error {
	safePart, err := validateBlockDevPath(partition)
	if err != nil {
		return err
	}
	qPart := shellEscape(safePart)
	s.sshSudo(deviceIP, "mkdir -p /mnt/iscsi")

	out, _ := s.sshSudo(deviceIP, fmt.Sprintf("ls %s 2>&1", qPart))
	if strings.Contains(out, "No such file") {
		return fmt.Errorf("分区设备 %s 不存在，请先分区", safePart)
	}

	mountCmd := fmt.Sprintf("mount %s /mnt/iscsi", qPart)
	out, err = s.sshSudoChecked(deviceIP, mountCmd)
	if err != nil {
		probe, _ := s.sshSudo(deviceIP, fmt.Sprintf("blkid %s 2>/dev/null || file -sL %s 2>/dev/null || true", qPart, qPart))
		dmesg, _ := s.sshSudo(deviceIP, "dmesg | tail -20 2>/dev/null || true")
		return fmt.Errorf("mount 失败: %w\n[probe] %s\n[dmesg] %s", err, probe, dmesg)
	}
	if strings.Contains(strings.ToLower(out), "error") || strings.Contains(strings.ToLower(out), "failed") {
		return fmt.Errorf("mount 失败: %s", out)
	}
	return nil
}

// umountIscsiFilesystemSSH 卸载 /mnt/iscsi
func (s *IscsiServiceWrapper) umountIscsiFilesystemSSH(deviceIP string) error {
	out, err := s.sshSudoChecked(deviceIP, "umount /mnt/iscsi")
	if err != nil {
		return fmt.Errorf("umount 失败: %w (%s)", err, out)
	}
	if strings.Contains(strings.ToLower(out), "error") || strings.Contains(strings.ToLower(out), "busy") {
		return fmt.Errorf("umount 失败: %s", out)
	}
	return nil
}
