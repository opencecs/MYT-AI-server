package v2host

import (
	"context"
	"fmt"
	"strings"
)

// dockerops_remove.go — 容器删除与重置（直连 2375）。
// 对齐 super_sdk common/dockerApi.py remove :131-164 / reset :171-203 的编排。

// RemoveContainerDirect 删除容器 + 清宿主数据目录（super_sdk remove）：
// stop → wait → DELETE /containers/{id} → nsenter 工具容器清数据目录。
// 不存在时按 dc_api code=2 语义报「容器不存在」。
func (c *Client) RemoveContainerDirect(ctx context.Context, ip, name string) error {
	exists, err := c.ContainerExists(ctx, ip, name)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("v2code=2: %s容器不存在", name)
	}
	ins, err := c.InspectContainer(ctx, ip, name)
	if err != nil {
		return err
	}
	if err := c.StopContainerDirect(ctx, ip, name); err != nil {
		return fmt.Errorf("停止容器失败: %w", err)
	}
	_ = c.WaitContainer(ctx, ip, name)
	delURL := fmt.Sprintf("%s/containers/%s?force=1", c.baseURL(ip), ins.ID)
	if _, _, err := c.doOpsReq(ctx, "DELETE", delURL, nil, 204, 404); err != nil {
		return fmt.Errorf("删除容器失败: %w", err)
	}
	// 清宿主数据目录：强制白名单校验 + POSIX 单引号转义，杜绝误删 /mmc/data 以外路径与命令注入
	dataDir := containerDataDir(ins)
	if dataDir == "" {
		return nil
	}
	targetDir := dataDir
	if isImgPath(dataDir) && strings.HasSuffix(dataDir, "/data.img") {
		targetDir = strings.TrimSuffix(dataDir, "/data.img")
	}
	safeTarget, vErr := validateV2DataPath(targetDir)
	if vErr != nil {
		return fmt.Errorf("清理数据目录被拒绝: %w", vErr)
	}
	if _, err := c.execHostCmd(ctx, ip, "rm -rf "+posixShellQuote(safeTarget)); err != nil {
		return fmt.Errorf("清理数据目录失败: %w", err)
	}
	return nil
}

// ResetContainerDirect 重置容器（super_sdk reset）：
// 记忆原状态 → stop → wait → 清数据盘（img: mkfs.ext4 -F -O project,quota；
// 目录: 直接清空并重建原 bind 挂载源目录）→ 根据 start 决定复位后是否开机
// （传 start 时按调用方明确意图，未传时回落原 wasRunning）。
func (c *Client) ResetContainerDirect(ctx context.Context, ip, name string, start ...bool) error {
	exists, err := c.ContainerExists(ctx, ip, name)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("v2code=2: %s容器不存在", name)
	}
	ins, err := c.InspectContainer(ctx, ip, name)
	if err != nil {
		return err
	}
	shouldStart := ins.State.Status == "running"
	if len(start) > 0 {
		shouldStart = start[0]
	}
	if err := c.StopContainerDirect(ctx, ip, name); err != nil {
		return fmt.Errorf("停止容器失败: %w", err)
	}
	_ = c.WaitContainer(ctx, ip, name)
	dataSource := containerDataMountSource(ins)
	if dataSource == "" {
		return fmt.Errorf("容器无数据挂载，无法重置")
	}
	safeSource, vErr := validateV2DataPath(dataSource)
	if vErr != nil {
		return fmt.Errorf("重置数据盘被拒绝: %w", vErr)
	}
	var cmd string
	if isImgPath(safeSource) {
		cmd = "mkfs.ext4 -F -O project,quota " + posixShellQuote(safeSource)
	} else {
		qSrc := posixShellQuote(safeSource)
		cmd = fmt.Sprintf("rm -rf %s && mkdir -p %s", qSrc, qSrc)
	}
	if _, err := c.execHostCmd(ctx, ip, cmd); err != nil {
		return fmt.Errorf("清理数据盘失败: %w", err)
	}
	if shouldStart {
		if err := c.StartContainerDirect(ctx, ip, name); err != nil {
			return fmt.Errorf("重新启动容器失败: %w", err)
		}
	}
	return nil
}
