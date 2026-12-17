package maintenance

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	sshUser     = "user"
	sshPassword = "myt"
	sshPort     = 22
)

// errResult 维护操作的统一失败返回（taskqueue handler 只读 success/message 两键）。
// ErrResult 导出版供 main 包的 v2 面板实现复用（同构返回结构）。
func errResult(format string, args ...interface{}) map[string]interface{} {
	return map[string]interface{}{
		"success": false,
		"message": fmt.Sprintf(format, args...),
	}
}

// ErrResult errResult 的导出别名（跨包复用）。
func ErrResult(format string, args ...interface{}) map[string]interface{} {
	return errResult(format, args...)
}

// dialSSHWithTimeout 建立 SSH 连接（本包统一建连入口）。
// InsecureIgnoreHostKey 是局域网设备的既有决策（设备为一次性环境，无 host key
// 基础设施）——将来加 host key 校验只需改这里，所有调用点自动生效。
func dialSSHWithTimeout(deviceIP string, timeout time.Duration) (*ssh.Client, error) {
	ip := extractPureIP(deviceIP)
	config := &ssh.ClientConfig{
		User:            sshUser,
		Auth:            []ssh.AuthMethod{ssh.Password(sshPassword)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // 局域网设备既有决策，见函数注释
		Timeout:         timeout,
	}
	addr := fmt.Sprintf("%s:%d", ip, sshPort)
	return ssh.Dial("tcp", addr, config)
}

func dialSSH(deviceIP string) (*ssh.Client, error) {
	return dialSSHWithTimeout(deviceIP, 10*time.Second)
}

// DialSSH 导出，供 agent 包跨包调用
func DialSSH(deviceIP string) (*ssh.Client, error) {
	return dialSSH(deviceIP)
}

func runSSHCmd(client *ssh.Client, cmd string) (string, error) {
	return sshExecWithOutput(client, cmd)
}

// RunSSHCmd 导出，供 agent 包跨包调用
func RunSSHCmd(client *ssh.Client, cmd string) (string, error) {
	return runSSHCmd(client, cmd)
}

func sshExecWithOutput(client *ssh.Client, cmd string) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("创建SSH session失败: %w", err)
	}
	defer session.Close()

	done := make(chan struct{})
	var output []byte
	var execErr error
	go func() {
		output, execErr = session.CombinedOutput(cmd)
		close(done)
	}()

	select {
	case <-done:
		if execErr != nil {
			// 命令级日志：命令 + 输出 + 退出码。之前只报「执行命令失败: Process
			// exited with status 1」，现场无法定位是哪条命令、sudo 说了什么。
			var exitCode int
			var exitErr *ssh.ExitError
			if errors.As(execErr, &exitErr) {
				exitCode = exitErr.ExitStatus()
			}
			log.Printf("[ssh] 命令失败 exit=%d cmd=%q output=%q", exitCode, cmd, truncateForLog(string(output), 400))
			return string(output), fmt.Errorf("执行命令失败(exit=%d): %w", exitCode, execErr)
		}
		return string(output), nil
	case <-time.After(5 * time.Minute):
		session.Close()
		return "", fmt.Errorf("执行命令超时")
	}
}

// truncateForLog 日志截断（防 sudo 提示/大输出刷屏）。
func truncateForLog(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func detectDeviceOS(client *ssh.Client) (string, error) {
	output, err := sshExecWithOutput(client, "cat /etc/os-release 2>/dev/null | grep -i alpine || echo 'NOT_ALPINE'")
	if err == nil && strings.Contains(strings.ToLower(output), "alpine") {
		return "alpine", nil
	}
	output2, err2 := sshExecWithOutput(client, "which apk 2>/dev/null || echo 'NO_APK'")
	if err2 == nil && strings.Contains(output2, "apk") && !strings.Contains(output2, "NO_APK") {
		return "alpine", nil
	}
	return "debian", nil
}

func sftpUploadFile(client *sftp.Client, localPath, remotePath string, perm os.FileMode) error {
	localFile, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("打开本地文件失败 %s: %w", localPath, err)
	}
	defer localFile.Close()

	remoteFile, err := client.Create(remotePath)
	if err != nil {
		return fmt.Errorf("创建远程文件失败 %s: %w", remotePath, err)
	}
	defer remoteFile.Close()

	// ReadFrom 无内在超时：TCP 半开（设备掉电/网络中断未 RST）会永久阻塞——
	// 曾致安装任务永远「处理中」且 installMu 永不释放（其他安装任务全被拒）。
	// 后台 goroutine 拷贝 + 定时器守护，超时强返回（SFTP 连接随之作废，由
	// 调用方关闭 ssh client 兜底）。
	done := make(chan error, 1)
	go func() {
		_, err := remoteFile.ReadFrom(localFile)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("写入远程文件失败 %s: %w", remotePath, err)
		}
	case <-time.After(10 * time.Minute):
		return fmt.Errorf("SFTP 上传超时（10 分钟）: %s", remotePath)
	}
	client.Chmod(remotePath, perm)
	return nil
}

// SftpUploadFile 导出，供 agent 包跨包调用
func SftpUploadFile(client *sftp.Client, localPath, remotePath string, perm os.FileMode) error {
	return sftpUploadFile(client, localPath, remotePath, perm)
}

// SftpUploadDir 导出，供 agent 包跨包调用
func SftpUploadDir(client *sftp.Client, localDir, remoteDir string) error {
	return sftpUploadDir(client, localDir, remoteDir)
}

func sftpUploadDir(client *sftp.Client, localDir, remoteDir string) error {
	client.MkdirAll(remoteDir)
	entries, err := os.ReadDir(localDir)
	if err != nil {
		return fmt.Errorf("读取本地目录失败: %w", err)
	}
	for _, entry := range entries {
		lp := localDir + "/" + entry.Name()
		rp := remoteDir + "/" + entry.Name()
		if entry.IsDir() {
			if err := sftpUploadDir(client, lp, rp); err != nil {
				return err
			}
		} else {
			perm := os.FileMode(0644)
			if strings.HasSuffix(entry.Name(), ".sh") {
				perm = 0755
			}
			if err := sftpUploadFile(client, lp, rp, perm); err != nil {
				return err
			}
		}
	}
	return nil
}

func extractPureIP(ip string) string {
	if ip == "" {
		return ip
	}
	lastColon := strings.LastIndex(ip, ":")
	if lastColon == -1 {
		return ip
	}
	afterColon := ip[lastColon+1:]
	if isAllDigits(afterColon) {
		return ip[:lastColon]
	}
	return ip
}

// ExtractPureIP 导出，供 main/taskqueue 包跨包调用（tebox 安装锁键等）
func ExtractPureIP(ip string) string {
	return extractPureIP(ip)
}

func isAllDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return len(s) > 0
}

// SSHExecWithTimeout 可自定义超时的 SSH 执行（供 rsync/格式化等长操作使用）
func SSHExecWithTimeout(deviceIP, command string, timeout time.Duration) (string, error) {
	ip := extractPureIP(deviceIP)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	dialDone := make(chan struct{})
	var client *ssh.Client
	var dialErr error
	go func() {
		client, dialErr = dialSSHWithTimeout(ip, 10*time.Second)
		close(dialDone)
	}()

	select {
	case <-ctx.Done():
		return "", fmt.Errorf("SSH连接超时")
	case <-dialDone:
		if dialErr != nil {
			return "", fmt.Errorf("SSH连接失败: %w", dialErr)
		}
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("创建SSH session失败: %w", err)
	}
	defer session.Close()

	var stdout strings.Builder
	session.Stdout = &stdout
	session.Stderr = &stdout

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = session.Run(command)
		close(done)
	}()

	select {
	case <-ctx.Done():
		return stdout.String(), fmt.Errorf("命令执行超时")
	case <-done:
	}

	return strings.TrimSpace(stdout.String()), waitErr
}

// SSHExecSimple 简单 SSH 执行（30秒超时，供日志清理等使用）
func SSHExecSimple(deviceIP, command string) (string, error) {
	return SSHExecWithTimeout(deviceIP, command, 30*time.Second)
}

// SSHBatchExec 一次SSH连接执行多条命令，返回每条命令的输出
// cmds: 命令标签 -> 命令内容，返回: 标签 -> 输出
func SSHBatchExec(deviceIP string, cmds map[string]string) (map[string]string, error) {
	ip := extractPureIP(deviceIP)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	dialDone := make(chan struct{})
	var client *ssh.Client
	var dialErr error
	go func() {
		client, dialErr = dialSSHWithTimeout(ip, 10*time.Second)
		close(dialDone)
	}()

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("SSH连接超时")
	case <-dialDone:
		if dialErr != nil {
			return nil, fmt.Errorf("SSH连接失败: %w", dialErr)
		}
	}
	defer client.Close()

	// 用分号拼接所有命令，带标签前缀
	var parts []string
	for tag, cmd := range cmds {
		parts = append(parts, fmt.Sprintf("echo \"===%s===\"; %s", tag, cmd))
	}
	combined := strings.Join(parts, "; ")

	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("创建SSH session失败: %w", err)
	}
	defer session.Close()

	var stdout strings.Builder
	session.Stdout = &stdout
	session.Stderr = &stdout

	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = session.Run(combined)
		close(done)
	}()

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("命令执行超时")
	case <-done:
	}

	if waitErr != nil && stdout.Len() == 0 {
		return nil, fmt.Errorf("批量命令执行失败: %w", waitErr)
	}

	// 解析输出，按标签分割
	output := stdout.String()
	results := make(map[string]string)
	for tag := range cmds {
		marker := "===" + tag + "==="
		start := strings.Index(output, marker)
		if start == -1 {
			results[tag] = ""
			continue
		}
		start += len(marker)
		end := len(output)
		for t2 := range cmds {
			m2 := "===" + t2 + "==="
			if idx := strings.Index(output[start:], m2); idx >= 0 && start+idx < end {
				end = start + idx
			}
		}
		results[tag] = strings.TrimSpace(output[start:end])
	}

	return results, nil
}
