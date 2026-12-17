package clientcore

// api_p34.go — P3/P4 修改类方法（ModuleMgr/UploadKeybox/BackupDeviceInfo 等，
// 两端逐字节相同）。InstallApks/UploadFromURL 在 P2 段文件尾（流水线共用）。

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/moyunteng/myt/internal/util"
)

// ModuleMgr 模块管理（Magisk/GMS 安装/卸载/查询）
func (t *Transport) ModuleMgr(cmd, module string) (map[string]interface{}, error) {
	path := fmt.Sprintf("/modulemgr?cmd=%s&module=%s", cmd, module)
	return t.Get(path)
}

// UploadKeybox 上传 Google 证书（PEM格式）
func (t *Transport) UploadKeybox(certPath string) error {
	file, err := os.Open(certPath)
	if err != nil {
		return fmt.Errorf("打开证书文件失败: %w", err)
	}
	defer file.Close()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	part, err := writer.CreateFormFile("file", filepath.Base(certPath))
	if err != nil {
		return fmt.Errorf("创建表单失败: %w", err)
	}
	if _, err := io.Copy(part, file); err != nil {
		return fmt.Errorf("写入文件失败: %w", err)
	}
	writer.Close()

	url := t.BuildURL("/uploadkeybox")
	req, err := http.NewRequest("POST", url, body)
	if err != nil {
		return fmt.Errorf("create request failed: %w", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("上传证书失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil
	}
	if !IsSuccess(result) {
		return fmt.Errorf("上传证书失败: %v", result)
	}
	return nil
}

// BackupDeviceInfo 备份设备信息（/modifydev?cmd=8）
func (t *Transport) BackupDeviceInfo() (map[string]interface{}, error) {
	return t.Get("/modifydev?cmd=8")
}

// RestoreDeviceInfo 还原设备信息（/modifydev?cmd=9&data=encoded）
func (t *Transport) RestoreDeviceInfo(data string) error {
	path := fmt.Sprintf("/modifydev?cmd=9&data=%s", url.QueryEscape(data))
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("还原设备信息失败: %v", result)
	}
	return nil
}

// SetGlobalDomain 设置全球域名加速（/modifydev?sethost=H）
func (t *Transport) SetGlobalDomain(host string) error {
	path := fmt.Sprintf("/modifydev?sethost=%s", url.QueryEscape(host))
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置域名加速失败: %v", result)
	}
	return nil
}

// SetLocation 设置经纬度（/modifydev?cmd=12&lat=L&lng=G）
func (t *Transport) SetLocation(lat, lng float64) error {
	path := fmt.Sprintf("/modifydev?cmd=12&lat=%f&lng=%f", lat, lng)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置经纬度失败: %v", result)
	}
	return nil
}

// packages 为需要隐藏的应用包名列表
func (t *Transport) HideApp(packages []string) error {
	arr, _ := json.Marshal(packages)
	encoded := base64.URLEncoding.EncodeToString(arr)
	path := fmt.Sprintf("/modifydev?cmd=3&data=%s", encoded)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("隐藏应用失败: %v", result)
	}
	return nil
}

// InstallApks 批量安装 APK/XAPK（ZIP 压缩包）。
// 流式上传（io.Pipe + ProgressReader，避免大包整体读入内存），onProgress 透出上传字节进度。
// 响应校验统一走 InstallApksResponseError 严格路径——原 emulator 端
// 「unmarshal 失败即成功」的假成功路径已随收敛消除（行为变更，经任务确认）。
func (t *Transport) InstallApks(zipPath string, onProgress func(uploaded, total int64)) error {
	rawURL := t.BuildURL("/installapks")
	file, err := os.Open(zipPath)
	if err != nil {
		return fmt.Errorf("打开文件失败: %w", err)
	}
	defer file.Close()

	fi, err := file.Stat()
	if err != nil {
		return fmt.Errorf("获取文件信息失败: %w", err)
	}

	pr, pw := io.Pipe()
	writer := multipart.NewWriter(pw)

	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("[PANIC] installapks goroutine recovered: %v", r)
			}
		}()
		defer pw.Close()
		defer writer.Close()

		part, partErr := writer.CreateFormFile("file", filepath.Base(zipPath))
		if partErr != nil {
			pw.CloseWithError(partErr)
			return
		}
		progReader := &ProgressReader{R: file, Total: fi.Size(), OnProg: onProgress}
		if _, copyErr := io.Copy(part, progReader); copyErr != nil {
			pw.CloseWithError(copyErr)
			return
		}
	}()

	longClient := &http.Client{Timeout: 7200 * time.Second}
	req, err := http.NewRequest("POST", rawURL, pr)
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

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		return fmt.Errorf("安装APK失败: 读取响应失败: %w", readErr)
	}
	return InstallApksResponseError(resp.StatusCode, respBody)
}

// UploadFromURL 通过URL下载文件到安卓设备，返回设备端文件路径
func (t *Transport) UploadFromURL(fileURL string) (string, error) {
	url := t.BuildURL(fmt.Sprintf("/?task=upload&file=%s", fileURL))
	log.Printf("[DEV] UploadFromURL: %s", url)

	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("create request failed: %w", err)
	}
	t.SetAuth(req)
	resp, err := t.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("URL上传失败: %s", util.FriendlyNetError(err))
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("读取上传响应失败: %w", err)
	}

	// 尝试解析 JSON 响应
	var result map[string]interface{}
	if err := json.Unmarshal(body, &result); err == nil {
		// 如果响应中有 data.path 或 data 字段，优先使用
		if data, ok := result["data"].(map[string]interface{}); ok {
			if p, ok := data["path"].(string); ok && p != "" {
				return p, nil
			}
			if p, ok := data["file"].(string); ok && p != "" {
				return p, nil
			}
		}
		if !IsSuccess(result) {
			return "", fmt.Errorf("URL上传失败: %v", result)
		}
	}

	// DEV上传成功后文件通常在 /sdcard/Download/ 目录
	// 从 URL 提取文件名
	parts := strings.Split(fileURL, "/")
	fileName := parts[len(parts)-1]
	if idx := strings.Index(fileName, "?"); idx > 0 {
		fileName = fileName[:idx]
	}
	return "/sdcard/Download/" + fileName, nil
}

// RotateCamera 旋转摄像头（/modifydev?cmd=22&rot=N&face=B）
// rotation: 0/1/2/3（对应 0/90/180/270 度）
// face: true=前置摄像头 false=后置摄像头
func (t *Transport) RotateCamera(rotation int, face bool) error {
	faceVal := 0
	if face {
		faceVal = 1
	}
	path := fmt.Sprintf("/modifydev?cmd=22&rot=%d&face=%d", rotation, faceVal)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("旋转摄像头失败: %v", result)
	}
	return nil
}

// SetAudio 设置音频资源（/modifydev?cmd=14&type=T&source=S&state=A）
// audioType: media/webrtc/rtmp/camera
// state: play/stop
func (t *Transport) SetAudio(audioType, source, state string) error {
	path := fmt.Sprintf("/modifydev?cmd=14&type=%s&source=%s&state=%s",
		audioType, url.QueryEscape(source), state)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置音频失败: %v", result)
	}
	return nil
}

// SetSensor 设置运动传感器灵敏度（/modifydev?cmd=17 扩展参数）
// orientation: 0/90/180/270/-1（-1=不设置）
// tilt: 0-90
// shake: 0=关闭 1=开启 ≥2=灵敏度等级
// shakeDelay: 摇一摇延迟（毫秒）
// scale: 灵敏度系数（≥1.0）
func (t *Transport) SetSensor(orientation, tilt, shake, shakeDelay int, scale float64) error {
	path := fmt.Sprintf("/modifydev?cmd=17&orientation=%d&tilt=%d&shake=%d&shake_delay=%d&scale=%f",
		orientation, tilt, shake, shakeDelay, scale)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置传感器失败: %v", result)
	}
	return nil
}
