// 导出/导入下载辅助：exportTransport 独立连接池与备份文件名回查。
// 导出/导入本体在 android_v2_dispatch.go（ExportAndroidWithProgress）与
// android_import.go（ImportAndroidFromFile），按 androidType 分派 V1/V2 路径。
package sdkapi

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// exportTransport 导出/下载专用独立 Transport，不共享连接池
// 避免被心跳/截图等并发请求阻塞
var exportTransport = &http.Transport{
	DialContext: (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	MaxIdleConns:        2,
	MaxIdleConnsPerHost: 2,
	MaxConnsPerHost:     2,
	IdleConnTimeout:     90 * time.Second,
	ReadBufferSize:      32 * 1024,
	WriteBufferSize:     32 * 1024,
	ForceAttemptHTTP2:   false,
}

// findLatestBackupName 从设备端备份列表中查找包含容器名的备份文件名
// 导出后设备端会产生一个备份文件，其文件名包含容器名
func (c *Client) findLatestBackupName(containerName string) (string, error) {
	backups, err := c.ListBackups()
	if err != nil {
		return "", err
	}
	// 优先精确匹配 "容器名.tar.gz"
	suffix := containerName + ".tar.gz"
	for _, b := range backups {
		if strings.HasSuffix(b.Name, suffix) {
			return b.Name, nil
		}
	}
	// fallback: 包含容器名即可（兼容非 .tar.gz 格式）
	for _, b := range backups {
		if strings.Contains(b.Name, containerName) {
			return b.Name, nil
		}
	}
	return "", fmt.Errorf("备份列表中未找到包含 %s 的文件", containerName)
}
