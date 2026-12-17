// flash.go 固件刷写链：本地缓存 zip → 解包定位 FIT → SSH 推设备 → POST kernel/upgrade。
//
// 设备端接口要 U-Boot FIT boot 镜像（magic d00dfeed），zip 原样推送会被 magic
// 校验拒（实测「不是 FIT 镜像」）——刷写前本地解包定位 FIT 再推。
// zip 结构（用户保证 + 实测 208/209 缓存包）：内含唯一 .img entry，即 FIT
// boot 镜像（~54MB）；仍校验 magic 防呆（img 头非 d00dfeed → 明确报错）。
// 接口实测（192.0.2.202 v3 / 干跑）：
//   - POST /server/kernel/upgrade 无鉴权（admin/myt Basic 加不加一样）
//   - 空参 → code=51 "The image_path field is required"
//   - 假路径 → code=1001 "打开镜像失败: open /nonexistent/x.itb: no such file"
//     （链路到设备参数校验层，code=51/1001 均为业务码非 HTTP 错误）
package firmware

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/consts"
	"github.com/moyunteng/myt/internal/maintenance"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	// deviceFwDir 设备端固件暂存目录（刷写接口消费后由设备端清理或下次覆盖）
	deviceFwDir = "/tmp/myt_fw"
	// upgradeTimeout 刷写接口调用超时（设备端可能立即返回也可能做校验）
	upgradeTimeout = 30 * time.Second
	// fitMagicText FIT magic 字面量（错误信息展示）；magic 数组非常量表达式，
	// 走 var（zip.File 双重取址同因，见 zipEntry 遍历处）
	fitMagicText = "d00dfeed"
)

// fitMagic U-Boot FIT (Flattened Image Tree) 镜像 magic（大端 0xd00dfeed）
var fitMagic = [4]byte{0xd0, 0x0d, 0xfe, 0xed}

// upgradeClient 刷写接口专用 client
var upgradeClient = &http.Client{Timeout: upgradeTimeout}

// FlashProgress 上传进度回调（bytesDone, bytesTotal；0,0 表示校验/解包阶段）
type FlashProgress func(bytesDone, bytesTotal int64)

// DeviceFirmwarePath 设备端固件落位路径（/tmp/myt_fw/{文件名}；localPath 为 FIT 文件）
func DeviceFirmwarePath(localPath string) string {
	return deviceFwDir + "/" + localBasename(localPath)
}

// localBasename 提取本地路径文件名（路径由本包构造，/ 或 \ 均处理）
func localBasename(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// sha256File 计算文件 SHA256（刷写接口要求客户端算好随参传）
func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// isFITHeader 判断文件头 4 字节是否 FIT magic（d00dfeed 大端）
func isFITHeader(r io.Reader) bool {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return false
	}
	return head == fitMagic
}

// extractFITFromZip 解包本地缓存 zip：定位唯一 .img entry（magic 校验 d00dfeed
// 防呆），解到 zip 旁 {stem}.extracted.img（存在则覆盖）。返回 FIT 本地路径。
// zip 内无 .img / 多 .img / magic 不符 → 明确报错（宁可不刷不猜）。
func extractFITFromZip(zipPath string, onProgress FlashProgress) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("打开固件包失败: %w", err)
	}
	defer zr.Close()

	// 找唯一 .img entry
	var imgEntry *zip.File
	for i := range zr.File {
		if strings.EqualFold(filepath.Ext(zr.File[i].Name), ".img") {
			if imgEntry != nil {
				return "", fmt.Errorf("固件包内有多个 .img（%s / %s），无法定位刷写镜像",
					imgEntry.Name, zr.File[i].Name)
			}
			imgEntry = zr.File[i]
		}
	}
	if imgEntry == nil {
		return "", fmt.Errorf("固件包内没有 .img 镜像文件")
	}

	// magic 校验（防呆：img 必须是 FIT 镜像）；头部 4 字节读掉校验后要写回
	// 产物（否则解出的文件缺 4 字节 magic，设备端再校验同样拒）
	rc, err := imgEntry.Open()
	if err != nil {
		return "", fmt.Errorf("读取镜像 %s 失败: %w", imgEntry.Name, err)
	}
	var head [4]byte
	if _, err := io.ReadFull(rc, head[:]); err != nil {
		rc.Close()
		return "", fmt.Errorf("读取镜像 %s 失败: %w", imgEntry.Name, err)
	}
	if head != fitMagic {
		rc.Close()
		return "", fmt.Errorf("镜像 %s 格式异常（头部非 FIT magic %s）", imgEntry.Name, fitMagicText)
	}

	// 解到系统临时目录的独占文件（避免多台并发刷机互相截断，且不残留 ~52MB 文件污染 firmware/）
	stem := strings.TrimSuffix(localBasename(zipPath), filepath.Ext(zipPath))
	out, err := os.CreateTemp(os.TempDir(), fmt.Sprintf("myt-fw-%s-*.extracted.img", stem))
	if err != nil {
		rc.Close()
		return "", fmt.Errorf("创建解包临时文件失败: %w", err)
	}
	fitPath := out.Name()
	if _, err := out.Write(head[:]); err != nil {
		rc.Close()
		out.Close()
		os.Remove(fitPath)
		return "", fmt.Errorf("解包写入失败: %w", err)
	}

	// 拷贝（进度按解包字节数回调；onProgress(0,0) 已在调用方标注解包阶段）
	_, err = io.Copy(out, rc)
	rc.Close()
	if err != nil {
		out.Close()
		os.Remove(fitPath)
		return "", fmt.Errorf("解包写入失败: %w", err)
	}
	if err := out.Close(); err != nil {
		os.Remove(fitPath)
		return "", fmt.Errorf("解包收尾失败: %w", err)
	}
	return fitPath, nil
}

// uploadWithProgress 带进度 SFTP 上传（逐块拷贝，回调已写字节数）。
// cancelCh 关闭即中断（删除半截远端文件——刷写接口会拒绝不完整文件）。
func uploadWithProgress(sftpClient *sftp.Client, localPath, remotePath string, onProgress FlashProgress, cancelCh <-chan struct{}) error {
	localFile, err := os.Open(localPath)
	if err != nil {
		return fmt.Errorf("打开本地固件失败: %w", err)
	}
	defer localFile.Close()
	st, err := localFile.Stat()
	if err != nil {
		return fmt.Errorf("读取固件大小失败: %w", err)
	}
	total := st.Size()

	if err := sftpClient.MkdirAll(deviceFwDir); err != nil {
		return fmt.Errorf("创建设备端目录失败: %w", err)
	}
	remoteFile, err := sftpClient.Create(remotePath)
	if err != nil {
		return fmt.Errorf("创建远程文件失败: %w", err)
	}
	defer remoteFile.Close()

	buf := make([]byte, 256*1024)
	var written int64
	for {
		select {
		case <-cancelCh:
			remoteFile.Close()
			_ = sftpClient.Remove(remotePath) // 清半截文件
			return fmt.Errorf("刷写已取消")
		default:
		}
		n, readErr := localFile.Read(buf)
		if n > 0 {
			if _, wErr := remoteFile.Write(buf[:n]); wErr != nil {
				remoteFile.Close()
				_ = sftpClient.Remove(remotePath)
				return fmt.Errorf("写入远程文件失败: %w", wErr)
			}
			written += int64(n)
			if onProgress != nil {
				onProgress(written, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			remoteFile.Close()
			_ = sftpClient.Remove(remotePath)
			return fmt.Errorf("读取本地固件失败: %w", readErr)
		}
	}
	if err := remoteFile.Chmod(0644); err != nil {
		return fmt.Errorf("设置远程文件权限失败: %w", err)
	}
	return nil
}

// upgradeRequest kernel/upgrade 请求体。
// mode 语义 = target_mode：要刷入的目标固件代际（v2/v3，取固件包自身代际）。
// 跨模式刷写（v2↔v3）需同时置 allow_cross_mode/clean_user_data/backup_boot：
// 设备端门禁（目标镜像模式与 target_mode 一致 + 跨模式三开关全 true），不符返回
// 1012-1016 业务码；跨模式行为 = 停容器→清理 /mmc→重启（数据全清，保留镜像/
// 固件缓存），开机自证比对实际模式。
type upgradeRequest struct {
	ImagePath     string `json:"image_path"`
	Version       string `json:"version"`
	Mode          string `json:"mode"`
	TargetMode    string `json:"target_mode,omitempty"`
	AllowCross    bool   `json:"allow_cross_mode,omitempty"`
	CleanUserData bool   `json:"clean_user_data,omitempty"`
	BackupBoot    bool   `json:"backup_boot,omitempty"`
	SHA256        string `json:"sha256"`
	Reboot        bool   `json:"reboot"`
}

// upgradeResponse kernel/upgrade 响应壳
type upgradeResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// postKernelUpgrade 调设备端刷写接口（无鉴权，实测确认）。
// 业务码语义：0=成功；非 0=业务失败（51=参数缺失 1001=镜像打不开、1012-1016=
// 跨模式门禁不符等），经 finishFlash 原样透传（code+message 进 flashState →
// firmware:flash-error 事件），无需针对性文案。
// currentGen = 设备当前运行代际（调用方优先用前端 identity.gen，SSH 查询兜底）。
func postKernelUpgrade(deviceIP, remotePath, version, mode, currentGen, sum string) (int, string, error) {
	req := upgradeRequest{
		ImagePath: remotePath,
		Version:   version,
		Mode:      mode,
		SHA256:    sum,
		Reboot:    true,
	}
	// 目标代际 ≠ 设备当前代际 → 跨模式刷写：三开关固定 true（产品决策，不暴露给用户）
	if currentGen != "" && mode != "" && mode != currentGen {
		req.TargetMode = mode
		req.AllowCross = true
		req.CleanUserData = true
		req.BackupBoot = true
	}
	body, _ := json.Marshal(req)
	url := fmt.Sprintf("http://%s:%d/server/kernel/upgrade", deviceIP, consts.DevicePort)
	httpReq, err := http.NewRequest(http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return 0, "", fmt.Errorf("创建请求失败: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := upgradeClient.Do(httpReq)
	if err != nil {
		return 0, "", fmt.Errorf("刷写请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return 0, "", fmt.Errorf("读取响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("刷写接口 HTTP %d: %s", resp.StatusCode, truncateResp(respBody))
	}
	var parsed upgradeResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return 0, "", fmt.Errorf("解析响应失败: %s", truncateResp(respBody))
	}
	return parsed.Code, parsed.Message, nil
}

// truncateResp 响应体截断（错误信息展示用）
func truncateResp(b []byte) string {
	s := string(b)
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// firmwareGen 从固件版本串尾缀解析代际（"QL-r1q-...-v3" → "v3"；无尾缀空串）。
// 与 sdkapi.firmwareGenRe / 前端 parseFirmwareGen 同源；就地小实现避免为尾缀解析
// 引入跨包依赖（sdkapi 较重）。
func firmwareGen(version string) string {
	if i := strings.LastIndex(version, "-v"); i >= 0 {
		tail := version[i+2:]
		if tail != "" && strings.IndexFunc(tail, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
			return "v" + tail
		}
	}
	return ""
}

// FirmwareGen 导出固件版本串代际解析（mirrorimg 刷写后轮询确认复用同一实现，
// 避免判代逻辑两处分叉）。
func FirmwareGen(version string) string {
	return firmwareGen(version)
}

// currentFirmwareGen 查设备当前固件代际（SSH get_host_ver → 版本串尾缀）。
// 复用刷写链已建立的 SSH 连接；查询失败/解析不出 → 空串，调用方按同模式处理
// （不加跨模式字段，旧设备忽略未知 JSON 键，行为兼容）。
// 注意：此通道在真机不可靠（v2 主机的 get_host_ver 是 81 端口 HTTP GET 而非
// SSH shell 命令，v3 SSH 环境也不同）——仅作 deviceGen 为空时的兜底，主判定
// 源是前端 identity.gen（RefreshDeviceInfo version 尾缀解析，界面徽标同源）。
func currentFirmwareGen(client *ssh.Client) string {
	out, err := maintenance.RunSSHCmd(client, "get_host_ver 2>/dev/null")
	if err != nil {
		return ""
	}
	return firmwareGen(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]))
}

// FlashFirmware 完整刷写链（同步阻塞，调用方负责 goroutine 化与取消桥接）：
// 本地缓存 zip 校验 → 解包定位 FIT（magic 校验）→ SHA256（对 FIT）→
// SSH/SFTP 推 FIT（进度）→ POST kernel/upgrade。
// mode 语义 = target_mode：要刷入的目标固件代际（取固件包自身代际）；跨模式
// 三开关由 postKernelUpgrade 按设备当前代际判定置位。
// deviceGen = 设备当前运行代际（前端 identity.gen：RefreshDeviceInfo version
// 尾缀解析，v2 走 81 get_host_ver、v3 走 8000 /info/device，可靠）；非空时
// 直接作主判定源，不再 SSH 查询；空串时回退 currentFirmwareGen SSH 兜底
// （真机该通道不可靠，失败按同模式处理，兼容旧设备）。
// crossMode=true 表示本次判定为跨模式刷写（target_mode ≠ 设备当前代际），
// 调用方据此决定是否轮询确认新模式生效。
// 返回业务码与 message；err 非 nil 表示链路级失败（SSH/HTTP/解包等）。
func FlashFirmware(deviceIP, localPath, version, mode, deviceGen string, onProgress FlashProgress, cancelCh <-chan struct{}) (int, string, bool, error) {
	if _, err := os.Stat(localPath); err != nil {
		return 0, "", false, fmt.Errorf("本地固件不存在（请先下载）: %s", localPath)
	}
	if onProgress != nil {
		onProgress(0, 0) // 解包/校验阶段占位
	}
	fitPath, err := extractFITFromZip(localPath, onProgress)
	if err != nil {
		return 0, "", false, err
	}
	defer os.Remove(fitPath)
	sum, err := sha256File(fitPath)
	if err != nil {
		return 0, "", false, fmt.Errorf("计算 SHA256 失败: %w", err)
	}

	sshClient, err := maintenance.DialSSH(deviceIP)
	if err != nil {
		return 0, "", false, fmt.Errorf("SSH 连接失败: %w", err)
	}
	defer sshClient.Close()

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		return 0, "", false, fmt.Errorf("SFTP 会话失败: %w", err)
	}
	defer sftpClient.Close()

	// 远端文件名使用稳定的原始 zip stem（避免把临时随机后缀带到设备端）
	stem := strings.TrimSuffix(localBasename(localPath), filepath.Ext(localPath))
	remotePath := DeviceFirmwarePath(stem + ".extracted.img")
	if err := uploadWithProgress(sftpClient, fitPath, remotePath, onProgress, cancelCh); err != nil {
		return 0, "", false, err
	}

	// 跨模式判定：优先用前端传入的 deviceGen（identity.gen，可靠）；空串时
	// 才走 SSH get_host_ver 兜底查询（真机不可靠，失败按同模式处理）
	currentGen := deviceGen
	if currentGen == "" {
		currentGen = currentFirmwareGen(sshClient)
	}
	code, message, err := postKernelUpgrade(deviceIP, remotePath, version, mode, currentGen, sum)
	return code, message, currentGen != "" && mode != "" && mode != currentGen, err
}
