package clientcore

// api_map.go — P0/P1 中走 c.get 的小方法（两端逐字节相同，仅设备类型词归一）。

import (
	"fmt"
)

// GetClipboard 获取剪贴板
func (t *Transport) GetClipboard() (string, error) {
	result, err := t.Get("/clipboard")
	if err != nil {
		return "", err
	}
	if data, ok := result["data"].(map[string]interface{}); ok {
		if text, ok := data["text"].(string); ok {
			return text, nil
		}
	}
	return "", nil
}

// SetClipboard 设置剪贴板
func (t *Transport) SetClipboard(text string) error {
	path := fmt.Sprintf("/clipboard?cmd=2&text=%s", text)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("设置剪贴板失败: %v", result)
	}
	return nil
}

// QueryProxy 查询代理状态
func (t *Transport) QueryProxy() (map[string]interface{}, error) {
	return t.Get("/proxy")
}

// StartProxy 启动代理
func (t *Transport) StartProxy(ip string, port int, usr, pwd string, proxyType int) error {
	path := fmt.Sprintf("/proxy?cmd=2&ip=%s&port=%d&usr=%s&pwd=%s&type=%d",
		ip, port, usr, pwd, proxyType)
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("启动代理失败: %v", result)
	}
	return nil
}

// StopProxy 停止代理
func (t *Transport) StopProxy() error {
	result, err := t.Get("/proxy?cmd=3")
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("停止代理失败: %v", result)
	}
	return nil
}

// AutoClick 自动点击/按键操作
func (t *Transport) AutoClick(action string, id, x, y int, code ...int) error {
	path := fmt.Sprintf("/autoclick?action=%s&id=%d&x=%d&y=%d", action, id, x, y)
	if len(code) > 0 {
		path += fmt.Sprintf("&code=%d", code[0])
	}
	result, err := t.Get(path)
	if err != nil {
		return err
	}
	if !IsSuccess(result) {
		return fmt.Errorf("DEV点击失败: %v", result)
	}
	return nil
}
