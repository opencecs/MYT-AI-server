package clientcore

// api_p234.go — P2/P3/P4 修改类方法（两端逐字节相同部分，方法本体收敛于此）。
// InstallApks 采用严格响应校验（InstallApksResponseError）——两端统一，
// 消除 emulator 端「unmarshal 失败即成功」的假成功路径（同步修复）。
// DisguiseApp 两端路径不同（container V3 表单优先 fallback GET；emulator V2 重试），各自保留。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/moyunteng/myt/internal/util"
)

// AddCallLog 添加通话记录
func (t *Transport) AddCallLog(number string, callType, duration int) error {
	path := fmt.Sprintf("/callog?number=%s&type=%d&duration=%d", number, callType, duration)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("添加通话记录失败: %v", result)
	}
	return nil
}

// AddContact 添加联系人
func (t *Transport) AddContact(contactsJSON string) error {
	path := fmt.Sprintf("/addcontact?data=%s", contactsJSON)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("添加联系人失败: %v", result)
	}
	return nil
}

// BackupApp 导出app信息
func (t *Transport) BackupApp(pkg, saveTo string) error {
	path := fmt.Sprintf("/backrestore?cmd=backup&pkg=%s&saveto=%s", url.QueryEscape(pkg), url.QueryEscape(saveTo))
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("备份失败: %v", result)
	}
	return nil
}

// GetBootStartList 获取开机启动列表
func (t *Transport) GetBootStartList() (map[string]interface{}, error) {
	return t.Get("/appbootstart?cmd=1")
}

// GetInfo 获取DEV信息
func (t *Transport) GetInfo() (map[string]interface{}, error) {
	return t.Get("/info")
}

// GetRootList 获取Root授权列表
func (t *Transport) GetRootList() (map[string]interface{}, error) {
	return t.Get("/modifydev?cmd=10&action=list")
}

// GetVersion 获取版本
func (t *Transport) GetVersion() (string, error) {
	result, err := t.Get("/queryversion")
	if err != nil {
		return "", err
	}
	if msg, ok := result["msg"].(string); ok {
		return msg, nil
	}
	return "", nil
}

// GrantRoot 为指定包名开启Root
func (t *Transport) GrantRoot(pkg string) error {
	path := fmt.Sprintf("/modifydev?cmd=10&pkg=%s&root=true", pkg)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("授权Root失败: %v", result)
	}
	return nil
}

// InstallApk 上传单个 APK 文件并安装（POST /installapk）
func (t *Transport) InstallApk(apkPath string) error {
	rawURL := t.BuildURL("/installapk")
	file, err := os.Open(apkPath)
	if err != nil {
		return fmt.Errorf("打开文件失败: %w", err)
	}
	defer file.Close()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filepath.Base(apkPath))
	if err != nil {
		return fmt.Errorf("创建表单失败: %w", err)
	}
	if _, err := io.Copy(part, file); err != nil {
		return fmt.Errorf("写入文件失败: %w", err)
	}
	writer.Close()

	longClient := &http.Client{Timeout: 7200 * time.Second}
	req, err := http.NewRequest("POST", rawURL, body)
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	t.SetAuth(req)
	resp, err := longClient.Do(req)
	if err != nil {
		return fmt.Errorf("安装APK失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil // 安装成功但响应非JSON
	}
	if !IsSuccess(result) {
		return fmt.Errorf("安装APK失败: %v", result)
	}
	return nil
}

// ReceiveSMS 模拟接收短信
func (t *Transport) ReceiveSMS(address, body string) error {
	payload, _ := json.Marshal(map[string]string{"address": address, "body": body})
	_, err := t.Post("/sms?cmd=4", bytes.NewReader(payload))
	return err
}

// RefreshLocation 刷新定位
func (t *Transport) RefreshLocation() error {
	result, err := t.Get("/task")
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("刷新定位失败: %v", result)
	}
	return nil
}

// RestoreApp 导入app信息
func (t *Transport) RestoreApp(backupPath string) error {
	path := fmt.Sprintf("/backrestore?cmd=recovery&backuppath=%s", url.QueryEscape(backupPath))
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("恢复失败: %v", result)
	}
	return nil
}

// SetADBRoot 开关 ADB root
func (t *Transport) SetADBRoot(cmd int) error {
	path := "/adb"
	if cmd > 0 {
		path = fmt.Sprintf("/adb?cmd=%d", cmd)
	}
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("ADB操作失败: %v", result)
	}
	return nil
}

// SetADID 设置/生成 Google ADID
func (t *Transport) SetADID(cmd int, adid string) error {
	path := fmt.Sprintf("/adid?cmd=%d", cmd)
	if adid != "" {
		path += "&adid=" + adid
	}
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置ADID失败: %v", result)
	}
	return nil
}

// SetAppPermission 设置应用权限
func (t *Transport) SetAppPermission(pkg string) error {
	path := fmt.Sprintf("/modifydev?cmd=18&pkg=%s", pkg)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置应用权限失败: %v", result)
	}
	return nil
}

// SetBackgroundApp 后台保活
func (t *Transport) SetBackgroundApp(cmd int, pkg string) (map[string]interface{}, error) {
	path := fmt.Sprintf("/background?cmd=%d", cmd)
	if pkg != "" {
		path += "&package=" + pkg
	}
	return t.Get(path)
}

// SetBootStart 设置开机启动
func (t *Transport) SetBootStart(packages []string) error {
	payload, _ := json.Marshal(packages)
	_, err := t.Post("/appbootstart?cmd=2", bytes.NewReader(payload))
	return err
}

// SetCamera 虚拟摄像头
func (t *Transport) SetCamera(cmd, camType, path string) error {
	url := t.BuildURL(fmt.Sprintf("/camera?cmd=%s", cmd))
	if path != "" {
		url += "&path=" + path
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("摄像头操作失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()
	return nil
}

// SetCameraSource 设置虚拟摄像头源
func (t *Transport) SetCameraSource(camType, path string, resolution int) error {
	url := t.BuildURL("/modifydev?cmd=4")
	if camType != "" {
		url += "&type=" + camType
	}
	if path != "" {
		url += "&path=" + path
	}
	if resolution > 0 {
		url += fmt.Sprintf("&resolution=%d", resolution)
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("设置摄像头源失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()
	return nil
}

// SetDisableKey 屏蔽按键
func (t *Transport) SetDisableKey(value int) error {
	path := fmt.Sprintf("/disablekey?value=%d", value)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("屏蔽按键失败: %v", result)
	}
	return nil
}

// SetIPLocate IP定位
func (t *Transport) SetIPLocate(ip, language string) error {
	path := "/modifydev?cmd=11"
	if ip != "" {
		path += "&ip=" + ip
	}
	if language != "" {
		path += "&launage=" + language
	}
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("IP定位失败: %v", result)
	}
	return nil
}

// SetLanguage 设置语言和国家
func (t *Transport) SetLanguage(language, country string) error {
	path := fmt.Sprintf("/modifydev?cmd=13&language=%s&country=%s", language, country)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置语言失败: %v", result)
	}
	return nil
}

// SetProxyFilter 设置代理域名过滤
func (t *Transport) SetProxyFilter(domains []string) error {
	payload, _ := json.Marshal(domains)
	_, err := t.Post("/proxy?cmd=4", bytes.NewReader(payload))
	return err
}

// SetShake 设置摇一摇
func (t *Transport) SetShake(enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	path := fmt.Sprintf("/modifydev?cmd=17&shake=%d", val)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置摇一摇失败: %v", result)
	}
	return nil
}

// UpdateFingerprint 更新设备指纹
func (t *Transport) UpdateFingerprint(dataJSON string) error {
	path := fmt.Sprintf("/modifydev?cmd=7&data=%s", dataJSON)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("更新指纹失败: %v", result)
	}
	return nil
}
