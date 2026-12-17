package iscsisvc

import (
	"fmt"
	"log"
	"strings"
	"time"

	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
)

// ─── Mount 一体化（SSH 回退） ───

func (s *IscsiServiceWrapper) mountIscsiSSH(deviceIP, portal, iqn string, autoInit bool, localIP string) (*mytsdkapi.IscsiMountResult, error) {
	safePortal, err := validateIscsiPortal(portal)
	if err != nil {
		return nil, err
	}
	safeIQN, err := validateIscsiIQN(iqn)
	if err != nil {
		return nil, err
	}

	// Step 1: iSCSI Login（含 discovery + 清理残留会话）
	if err := s.loginIscsiSSH(deviceIP, safePortal, safeIQN); err != nil {
		return nil, fmt.Errorf("iSCSI 登录失败: %w", err)
	}

	// Step 2: 通过 /sys/class/iscsi_session 精确匹配 IQN 查找块设备（禁用跨 session 兜底）
	device, err := s.findIscsiBlockDeviceSSH(deviceIP, safeIQN)
	if err != nil {
		return nil, fmt.Errorf("查找块设备失败: %w", err)
	}
	log.Printf("[iSCSI] 块设备: %s", device)

	// 限制 max_sectors_kb <= 128（避免大 scatter-gather I/O 击穿 Target/链路）
	devName := strings.TrimPrefix(device, "/dev/")
	if sysfsTokenRe.MatchString(devName) {
		qSys := shellEscape("/sys/block/" + devName + "/queue/max_sectors_kb")
		s.sshSudo(deviceIP, fmt.Sprintf("cur=$(cat %s 2>/dev/null || echo 0); [ \"$cur\" -eq 0 ] || [ \"$cur\" -gt 128 ] && echo 128 > %s 2>/dev/null || true", qSys, qSys))
	}

	// Step 3: autoInit — 自动分区 + 格式化（已有文件系统则自动跳过）
	var partition string
	if autoInit {
		partition, err = s.autoInitDiskSSH(deviceIP, device)
		if err != nil {
			return nil, fmt.Errorf("自动分区格式化失败: %w", err)
		}
	} else {
		partition, err = s.findFirstPartitionSSH(deviceIP, device)
		if err != nil {
			return nil, fmt.Errorf("查找分区失败: %w", err)
		}
	}

	// Step 4: 挂载文件系统
	if err := s.mountIscsiFilesystemSSH(deviceIP, partition); err != nil {
		return nil, fmt.Errorf("挂载文件系统失败: %w", err)
	}

	// Step 5: 写存储模式标记
	s.sshSudo(deviceIP, "mkdir -p /etc/myt && echo iscsi > /etc/myt/storage_mode")
	verifyMode, _ := s.sshSudo(deviceIP, "cat /etc/myt/storage_mode 2>/dev/null")
	log.Printf("[iSCSI] 挂载完成，存储模式: %s", strings.TrimSpace(verifyMode))

	// Step 6: 切换 Docker data-root 到 iSCSI 磁盘（尽量保留已有 daemon.json 字段并备份原配置）
	dockerSwitchCmd := "mkdir -p /mnt/iscsi/docker && " +
		"if [ -f /etc/docker/daemon.json ] && [ ! -f /etc/docker/daemon.json.bak ]; then " +
		"cp /etc/docker/daemon.json /etc/docker/daemon.json.bak; fi && " +
		"if command -v jq >/dev/null 2>&1 && [ -s /etc/docker/daemon.json ]; then " +
		"jq '. + {\"data-root\": \"/mnt/iscsi/docker\"}' /etc/docker/daemon.json > /etc/docker/daemon.json.tmp && mv /etc/docker/daemon.json.tmp /etc/docker/daemon.json; " +
		"else echo '{\"data-root\": \"/mnt/iscsi/docker\"}' > /etc/docker/daemon.json; fi && " +
		"(systemctl restart docker 2>/dev/null || /etc/init.d/docker restart 2>/dev/null || true)"
	dockerOut, dockerErr := s.sshSudoLong(deviceIP, dockerSwitchCmd, 60*time.Second)
	if dockerErr != nil {
		log.Printf("[iSCSI] Docker data-root 切换警告: %v (%s)", dockerErr, dockerOut)
	} else {
		log.Printf("[iSCSI] Docker data-root 已切换到 /mnt/iscsi/docker")
	}

	return &mytsdkapi.IscsiMountResult{
		Device:             device,
		MountPoint:         "/mnt/iscsi",
		StorageMode:        "iscsi",
		MigratedContainers: 0,
		Success:            true,
	}, nil
}

// ─── Umount 一体化（SSH 回退） ───

func (s *IscsiServiceWrapper) umountIscsiSSH(deviceIP, portal, iqn string) (*mytsdkapi.IscsiUmountResult, error) {
	safePortal, err := validateIscsiPortal(portal)
	if err != nil {
		return nil, err
	}
	safeIQN, err := validateIscsiIQN(iqn)
	if err != nil {
		return nil, err
	}

	var errMsgs []string

	// Step 1: 停止运行中容器并切存储模式标记回 local
	count, runningNames, stopErr := s.stopContainersForMigrationSSH(deviceIP, "local")
	if stopErr != nil {
		errMsgs = append(errMsgs, fmt.Sprintf("停止容器失败: %v", stopErr))
	}

	// Step 2: rsync 数据回本地（先于重拉 Docker 与卸载）
	if _, err := s.rsyncBackToLocalSSH(deviceIP); err != nil {
		errMsgs = append(errMsgs, fmt.Sprintf("rsync回传失败: %v", err))
	}

	// Step 3: 恢复 Docker daemon.json 并重启 Docker，释放对 /mnt/iscsi/docker 的占用
	restoreDockerCmd := "if [ -f /etc/docker/daemon.json.bak ]; then mv /etc/docker/daemon.json.bak /etc/docker/daemon.json; " +
		"elif [ -f /etc/docker/daemon.json ]; then rm -f /etc/docker/daemon.json; fi && " +
		"(systemctl restart docker 2>/dev/null || /etc/init.d/docker restart 2>/dev/null || true)"
	if out, dErr := s.sshSudoLong(deviceIP, restoreDockerCmd, 60*time.Second); dErr != nil {
		log.Printf("[iSCSI] 恢复 Docker daemon.json 警告: %v (%s)", dErr, out)
	}

	// Step 4: 卸载文件系统
	if err := s.umountIscsiFilesystemSSH(deviceIP); err != nil {
		errMsgs = append(errMsgs, fmt.Sprintf("卸载失败: %v", err))
	} else {
		// Step 5: 仅在卸载成功后登出 iSCSI，最后重拉本地容器
		if err := s.logoutIscsiSSH(deviceIP, safePortal, safeIQN); err != nil {
			errMsgs = append(errMsgs, fmt.Sprintf("登出失败: %v", err))
		}
		s.startContainersAfterMigrationSSH(deviceIP, runningNames)
	}

	if len(errMsgs) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(errMsgs, "; "))
	}
	return &mytsdkapi.IscsiUmountResult{
		StorageMode:        "local",
		MigratedContainers: count,
		Success:            true,
	}, nil
}

// ─── Mount/Umount 子步骤 ───

// findIscsiBlockDeviceSSH 通过 /sys/class/iscsi_session 精确匹配 IQN 查找块设备（禁用跨 session 兜底）
func (s *IscsiServiceWrapper) findIscsiBlockDeviceSSH(deviceIP, iqn string) (string, error) {
	safeIQN, err := validateIscsiIQN(iqn)
	if err != nil {
		return "", err
	}
	for i := 0; i < 15; i++ {
		if i > 0 {
			time.Sleep(time.Second)
		}

		sessOut, _ := s.sshSudo(deviceIP, "ls /sys/class/iscsi_session/ 2>/dev/null || true")
		sessIDs := strings.Fields(sessOut)
		log.Printf("[iSCSI] findBlockDevice 第%d秒: sessions=%v, 目标IQN=%s", i+1, sessIDs, safeIQN)

		for _, sessID := range sessIDs {
			if !sysfsTokenRe.MatchString(sessID) {
				continue
			}
			targetName, _ := s.sshSudo(deviceIP, fmt.Sprintf("cat %s 2>/dev/null", shellEscape("/sys/class/iscsi_session/"+sessID+"/targetname")))
			trimmedTarget := strings.TrimSpace(targetName)
			log.Printf("[iSCSI] findBlockDevice: session=%s targetname=%q", sessID, trimmedTarget)

			if trimmedTarget != safeIQN {
				continue
			}

			devicePath := "/sys/class/iscsi_session/" + sessID + "/device"
			targetOut, _ := s.sshSudo(deviceIP, fmt.Sprintf("ls %s 2>/dev/null", shellEscape(devicePath)))
			for _, te := range strings.Fields(targetOut) {
				if !strings.HasPrefix(te, "target") || !sysfsTokenRe.MatchString(te) {
					continue
				}
				lunOut, _ := s.sshSudo(deviceIP, fmt.Sprintf("ls %s 2>/dev/null", shellEscape(devicePath+"/"+te)))
				for _, le := range strings.Fields(lunOut) {
					if !sysfsTokenRe.MatchString(le) {
						continue
					}
					blockOut, _ := s.sshSudo(deviceIP, fmt.Sprintf("ls %s 2>/dev/null", shellEscape(devicePath+"/"+te+"/"+le+"/block")))
					for _, be := range strings.Fields(blockOut) {
						if strings.HasPrefix(be, "sd") && sysfsTokenRe.MatchString(be) {
							dev := "/dev/" + be
							log.Printf("[iSCSI] 通过 iscsi_session 找到块设备: %s (session=%s)", dev, sessID)
							return dev, nil
						}
					}
				}
			}
		}
	}

	diag1, _ := s.sshIscsiadm(deviceIP, "-m session")
	diag2, _ := s.sshSudo(deviceIP, "ls /sys/class/iscsi_session/ 2>/dev/null || true")
	diag3, _ := s.sshSudo(deviceIP, "for s in /sys/class/iscsi_session/session*/targetname; do echo \"$s: $(cat $s 2>/dev/null)\"; done 2>/dev/null || true")
	return "", fmt.Errorf("15秒内未找到 iSCSI 块设备 (iqn=%s)\n[session] %s\n[iscsi_session] %s\n[targetnames] %s", safeIQN, diag1, diag2, diag3)
}
