package iscsisvc

import (
	"fmt"
	"log"
	"strings"
	"time"

	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
)

// ─── 发现 / 登录 / 登出 / 列出 ───

func (s *IscsiServiceWrapper) discoverIscsiSSH(deviceIP, portal string) ([]mytsdkapi.IscsiTargetInfo, error) {
	safePortal, err := validateIscsiPortal(portal)
	if err != nil {
		return nil, err
	}
	out, _ := s.sshIscsiadm(deviceIP, fmt.Sprintf("-m discovery -t sendtargets -p %s", shellEscape(safePortal)))

	if strings.Contains(out, "Connection refused") || strings.Contains(out, "Could not perform") {
		return nil, fmt.Errorf("发现失败: 无法连接到 %s", safePortal)
	}

	var targets []mytsdkapi.IscsiTargetInfo
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "iSCSI ERROR") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) >= 2 {
			portalAddr := stripPortalTPGT(parts[0])
			targets = append(targets, mytsdkapi.IscsiTargetInfo{
				IQN:    parts[1],
				Portal: portalAddr,
			})
		}
	}

	if len(targets) == 0 {
		return nil, fmt.Errorf("未发现 iSCSI Target (portal: %s)", safePortal)
	}
	return targets, nil
}

func (s *IscsiServiceWrapper) loginIscsiSSH(deviceIP, portal, iqn string) error {
	safePortal, err := validateIscsiPortal(portal)
	if err != nil {
		return err
	}
	safeIQN, err := validateIscsiIQN(iqn)
	if err != nil {
		return err
	}
	qPortal := shellEscape(safePortal)
	qIQN := shellEscape(safeIQN)

	// Step 0: 禁用 discovery 自动登录（防止 discovery 发现新 target 时自动 login）
	s.sshIscsiadm(deviceIP, fmt.Sprintf("-m discoverydb -t sendtargets -p %s --op update -n discovery.sendtargets.iscsi.use_discoveryd -v No", qPortal))
	// 禁用已有 node 的自动登录
	s.sshIscsiadm(deviceIP, fmt.Sprintf("-m node -p %s --op update -n node.startup -v manual", qPortal))

	// Step 1: Discovery（仅发现，不自动 login）
	discOut, _ := s.sshIscsiadm(deviceIP, fmt.Sprintf("-m discovery -t sendtargets -p %s", qPortal))
	log.Printf("[iSCSI] discovery output: %q", discOut)
	if strings.Contains(discOut, "Connection refused") || strings.Contains(discOut, "Could not") {
		return fmt.Errorf("发现失败（Target %s 可能未运行或不可达）: %s", safePortal, discOut)
	}

	// 禁用所有发现 target 的自动登录，只保留指定的 IQN
	s.sshIscsiadm(deviceIP, fmt.Sprintf("-m node -p %s --op update -n node.startup -v manual", qPortal))
	s.sshIscsiadm(deviceIP, fmt.Sprintf("-m node -T %s -p %s --op update -n node.startup -v automatic", qIQN, qPortal))

	// Step 2: 清理残留会话（如有）
	sessOut, _ := s.sshIscsiadm(deviceIP, "-m session")
	if strings.Contains(sessOut, safeIQN) {
		log.Printf("[iSCSI] 检测到残留会话，先 logout")
		s.sshIscsiadm(deviceIP, fmt.Sprintf("-m node -T %s -p %s --logout", qIQN, qPortal))
		time.Sleep(time.Second)
	}

	// Step 3: Login
	out, _ := s.sshIscsiadm(deviceIP, fmt.Sprintf("-m node -T %s -p %s -l", qIQN, qPortal))
	log.Printf("[iSCSI] login output: %q", out)
	if strings.Contains(out, "Could not log into") || strings.Contains(out, "failed") {
		return fmt.Errorf("登录失败: %s", out)
	}

	// Step 4: 验证会话
	time.Sleep(2 * time.Second)
	sessOut, _ = s.sshIscsiadm(deviceIP, "-m session")
	log.Printf("[iSCSI] login 后会话检查: %q", sessOut)
	if strings.Contains(sessOut, "No active sessions") {
		return fmt.Errorf("登录后无活跃会话")
	}
	for _, line := range strings.Split(sessOut, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "tcp:") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) >= 4 && parts[3] != safeIQN {
			log.Printf("[iSCSI] 警告: 发现非目标会话 %s（预期只有 %s）", parts[3], safeIQN)
		}
	}

	return nil
}

func (s *IscsiServiceWrapper) logoutIscsiSSH(deviceIP, portal, iqn string) error {
	safePortal, err := validateIscsiPortal(portal)
	if err != nil {
		return err
	}
	safeIQN, err := validateIscsiIQN(iqn)
	if err != nil {
		return err
	}
	out, _ := s.sshIscsiadm(deviceIP, fmt.Sprintf("-m node -T %s -p %s --logout", shellEscape(safeIQN), shellEscape(safePortal)))
	if strings.Contains(out, "No sessions") || strings.Contains(out, "No matching sessions") {
		return nil
	}
	if strings.Contains(out, "Could not logout") {
		return fmt.Errorf("登出失败: %s", out)
	}
	return nil
}

func (s *IscsiServiceWrapper) listIscsiSSH(deviceIP string) ([]mytsdkapi.IscsiSessionInfo, error) {
	mountOut, _ := s.sshSudo(deviceIP, "cat /proc/mounts 2>/dev/null")
	var sessions []mytsdkapi.IscsiSessionInfo
	seen := map[string]bool{}
	for _, line := range strings.Split(mountOut, "\n") {
		if !strings.HasPrefix(line, "/dev/sd") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "/mnt/iscsi" {
			continue
		}
		device := fields[0]
		if seen[device] {
			continue
		}
		seen[device] = true

		iqn, portal := s.getIscsiSessionInfoSSH(deviceIP, device)
		sessions = append(sessions, mytsdkapi.IscsiSessionInfo{
			IQN:    iqn,
			Portal: portal,
			Device: fmt.Sprintf("iscsi://%s", device),
		})
	}

	if len(sessions) == 0 {
		out, _ := s.sshIscsiadm(deviceIP, "-m session")
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "iSCSI ERROR") {
				continue
			}
			parts := strings.Fields(line)
			if len(parts) >= 4 && strings.HasPrefix(parts[0], "tcp:") {
				portal := stripPortalTPGT(parts[2])
				sessions = append(sessions, mytsdkapi.IscsiSessionInfo{
					IQN:    parts[3],
					Portal: portal,
				})
			}
		}
	}

	return sessions, nil
}

// getIscsiSessionInfoSSH 从 sysfs 获取 iSCSI session 的 IQN 和 portal
func (s *IscsiServiceWrapper) getIscsiSessionInfoSSH(deviceIP, device string) (iqn, portal string) {
	safeDev, err := validateBlockDevPath(device)
	if err != nil {
		return device, ""
	}
	baseName := strings.TrimPrefix(safeDev, "/dev/")
	if !sysfsTokenRe.MatchString(baseName) {
		return device, ""
	}
	qSysDevice := shellEscape("/sys/block/" + baseName + "/device")

	sessOut, _ := s.sshSudo(deviceIP, fmt.Sprintf(
		"basename $(readlink -f %s) 2>/dev/null | grep -o 'session[0-9]*' || "+
			"ls %s 2>/dev/null | grep -o 'session[0-9]*' | head -1",
		qSysDevice, qSysDevice))
	sessID := strings.TrimSpace(sessOut)

	if sessID == "" {
		sessOut, _ = s.sshSudo(deviceIP, fmt.Sprintf(
			"for s in /sys/class/iscsi_session/session*; do "+
				"if ls $s/device/target*/[0-9]*:*/block/%s >/dev/null 2>&1; then "+
				"basename $s; break; fi; done", baseName))
		sessID = strings.TrimSpace(sessOut)
	}

	if sessID == "" || !sysfsTokenRe.MatchString(sessID) {
		return device, ""
	}

	iqnOut, _ := s.sshSudo(deviceIP, fmt.Sprintf("cat %s 2>/dev/null", shellEscape("/sys/class/iscsi_session/"+sessID+"/targetname")))
	iqn = strings.TrimSpace(iqnOut)
	if iqn == "" {
		iqn = device
	}

	portalOut, _ := s.sshSudo(deviceIP, fmt.Sprintf(
		"cat %s 2>/dev/null || cat %s/connection*/portal 2>/dev/null || true",
		shellEscape("/sys/class/iscsi_session/"+sessID+"/portal"),
		"/sys/class/iscsi_session/"+sessID))
	portal = stripPortalTPGT(strings.TrimSpace(portalOut))
	return
}
