package iscsisvc

import (
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
)

// rsyncBackToLocalSSH rsync /mnt/iscsi/ → /mmc/（旧固件 SSH 回退卸载前数据回传）
func (s *IscsiServiceWrapper) rsyncBackToLocalSSH(deviceIP string) (bool, error) {
	out, _ := s.sshSudo(deviceIP, "ls /mnt/iscsi/data 2>/dev/null")
	if strings.TrimSpace(out) == "" {
		return false, nil
	}

	_, err := s.sshSudoLong(deviceIP, "rsync -a /mnt/iscsi/ /mmc/", 300*time.Second)
	if err != nil {
		return false, fmt.Errorf("rsync 回传失败: %w", err)
	}
	return true, nil
}

// stopContainersForMigrationSSH 写存储模式标记并停止运行中的容器（供卸载先回传/释放挂载再重拉）
func (s *IscsiServiceWrapper) stopContainersForMigrationSSH(deviceIP, mode string) (int, []string, error) {
	if mode != "iscsi" && mode != "local" {
		return 0, nil, fmt.Errorf("无效存储模式: %q", mode)
	}
	if _, err := s.sshSudo(deviceIP, fmt.Sprintf("mkdir -p /etc/myt && echo %s > /etc/myt/storage_mode", mode)); err != nil {
		log.Printf("[iSCSI] 写入存储模式标记失败: %v", err)
	}

	client := s.sdkApiSvc.NewClient(deviceIP)
	containers, err := client.ListAndroids()
	if err != nil {
		return 0, nil, fmt.Errorf("获取容器列表失败: %w", err)
	}

	count := 0
	var runningNames []string
	for _, c := range containers {
		if c.Status == "running" {
			runningNames = append(runningNames, c.Name)
			if stopErr := client.StopAndroid(c.Name); stopErr != nil {
				log.Printf("[iSCSI] 停止容器 %s 失败: %v", c.Name, stopErr)
			}
			count++
		}
	}
	return count, runningNames, nil
}

func (s *IscsiServiceWrapper) startContainersAfterMigrationSSH(deviceIP string, runningNames []string) {
	if len(runningNames) == 0 {
		return
	}
	time.Sleep(2 * time.Second)
	client := s.sdkApiSvc.NewClient(deviceIP)
	for _, name := range runningNames {
		if startErr := client.StartAndroid(name); startErr != nil {
			log.Printf("[iSCSI] 启动容器 %s 失败: %v", name, startErr)
		}
	}
}

// getIscsiStatusSSH 通过 SSH 查询 iSCSI 存储状态（旧固件 fallback）
func (s *IscsiServiceWrapper) getIscsiStatusSSH(deviceIP string) (*mytsdkapi.IscsiStorageStatus, error) {
	status := &mytsdkapi.IscsiStorageStatus{}

	modeOut, _ := s.sshSudo(deviceIP, "cat /etc/myt/storage_mode 2>/dev/null")
	status.StorageMode = strings.TrimSpace(modeOut)
	if status.StorageMode != "iscsi" && status.StorageMode != "local" {
		status.StorageMode = "local"
	}
	status.MountPoint = "/mnt/iscsi"

	mountOut, _ := s.sshSudo(deviceIP, "cat /proc/mounts 2>/dev/null")
	for _, line := range strings.Split(mountOut, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[1] == "/mnt/iscsi" {
			status.IsMounted = true
			status.Device = fields[0]
			break
		}
	}

	if status.IsMounted {
		dfOut, _ := s.sshSudo(deviceIP, "df -m /mnt/iscsi 2>/dev/null | tail -1")
		fields := strings.Fields(dfOut)
		if len(fields) >= 4 {
			status.TotalMB, _ = strconv.ParseInt(fields[1], 10, 64)
			status.UsedMB, _ = strconv.ParseInt(fields[2], 10, 64)
			status.AvailMB, _ = strconv.ParseInt(fields[3], 10, 64)
		}
	}

	return status, nil
}

// resizeIscsiDeviceSSH 设备端扩容：rescan LUN + growpart + resize2fs
func (s *IscsiServiceWrapper) resizeIscsiDeviceSSH(deviceIP string) error {
	mountOut, _ := s.sshSudo(deviceIP, "cat /proc/mounts 2>/dev/null")
	var blockDev string
	for _, line := range strings.Split(mountOut, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "/mnt/iscsi" {
			safePart, err := validateBlockDevPath(fields[0])
			if err != nil {
				return err
			}
			baseName := strings.TrimPrefix(safePart, "/dev/")
			blockDev = baseName
			// 先匹配长后缀再匹配短后缀，避免 nvme0n1p1 被错截成 nvme0n1p
			for _, suffix := range []string{"-part1", "p1", "1"} {
				if strings.HasSuffix(blockDev, suffix) {
					blockDev = blockDev[:len(blockDev)-len(suffix)]
					break
				}
			}
			break
		}
	}
	if blockDev == "" {
		return fmt.Errorf("未找到 iSCSI 挂载的块设备")
	}
	fullDev, err := validateBlockDevPath("/dev/" + blockDev)
	if err != nil {
		return err
	}

	rescanPath := shellEscape("/sys/block/" + blockDev + "/device/rescan")
	out, err := s.sshSudo(deviceIP, fmt.Sprintf("echo 1 > %s 2>&1", rescanPath))
	log.Printf("[iSCSI] rescan %s: out=%q err=%v", blockDev, out, err)

	qFullDev := shellEscape(fullDev)
	out, err = s.sshSudoChecked(deviceIP, fmt.Sprintf("growpart %s 1 2>&1 || true", qFullDev))
	log.Printf("[iSCSI] growpart %s 1: out=%q err=%v", fullDev, out, err)

	partition := s.findExistingPartitionSSH(deviceIP, fullDev)
	if partition == "" {
		return fmt.Errorf("扩分区后未找到分区设备")
	}
	safePart, err := validateBlockDevPath(partition)
	if err != nil {
		return err
	}
	out, err = s.sshSudoLongChecked(deviceIP, fmt.Sprintf("resize2fs %s 2>&1", shellEscape(safePart)), 120*time.Second)
	log.Printf("[iSCSI] resize2fs %s: out=%q err=%v", safePart, out, err)
	if err != nil {
		return fmt.Errorf("resize2fs 失败: %w (%s)", err, out)
	}

	return nil
}
