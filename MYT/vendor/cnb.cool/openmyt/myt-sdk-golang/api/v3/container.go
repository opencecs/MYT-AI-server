package v3

import (
	"context"
	"fmt"
	"net/url"
)

// StartAndroidContainer 启动安卓云机
func (c *Controller) StartAndroidContainer(ctx context.Context, req *StartAndroidContainerReq) (res *StartAndroidContainerRes, err error) {
	if err = c.doPost(ctx, "/android/start", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &StartAndroidContainerRes{}, nil
}

// StopAndroidContainer 停止安卓云机
func (c *Controller) StopAndroidContainer(ctx context.Context, req *StopAndroidContainerReq) (res *StopAndroidContainerRes, err error) {
	if err = c.doPost(ctx, "/android/stop", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &StopAndroidContainerRes{}, nil
}

// RestartAndroidContainer 重启安卓云机
func (c *Controller) RestartAndroidContainer(ctx context.Context, req *RestartAndroidContainerReq) (res *RestartAndroidContainerRes, err error) {
	if err = c.doPost(ctx, "/android/restart", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &RestartAndroidContainerRes{}, nil
}

// DeleteAndroidContainer 删除安卓云机
func (c *Controller) DeleteAndroidContainer(ctx context.Context, req *DeleteAndroidContainerReq) (res *DeleteAndroidContainerRes, err error) {
	path := fmt.Sprintf("/android?name=%s", url.QueryEscape(req.Name))
	if err = c.doDelete(ctx, path, nil, nil); err != nil {
		return nil, err
	}
	return &DeleteAndroidContainerRes{}, nil
}

// RenameAndroidContainer 重命名安卓云机
func (c *Controller) RenameAndroidContainer(ctx context.Context, req *RenameAndroidContainerReq) (res *RenameAndroidContainerRes, err error) {
	if err = c.doPost(ctx, "/android/rename", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &RenameAndroidContainerRes{}, nil
}

// ExportAndroidContainer 导出安卓云机
func (c *Controller) ExportAndroidContainer(ctx context.Context, req *ExportAndroidContainerReq) (res *ExportAndroidContainerRes, err error) {
	var data struct {
		ExportName string `json:"exportName"`
	}
	if err = c.doPost(ctx, "/android/export", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &ExportAndroidContainerRes{ExportName: data.ExportName}, nil
}

// ImportAndroidContainer 导入安卓云机
func (c *Controller) ImportAndroidContainer(ctx context.Context, req *ImportAndroidContainerReq) (res *ImportAndroidContainerRes, err error) {
	var data struct {
		Name string `json:"name"`
	}
	if err = c.doPost(ctx, "/android/import", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &ImportAndroidContainerRes{Name: data.Name}, nil
}

// SetMacvlan 设置Macvlan
func (c *Controller) SetMacvlan(ctx context.Context, req *SetMacvlanReq) (res *SetMacvlanRes, err error) {
	if err = c.doPost(ctx, "/android/macvlan", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &SetMacvlanRes{}, nil
}

// AndroidContainerExec 安卓云机执行命令
func (c *Controller) AndroidContainerExec(ctx context.Context, req *AndroidContainerExecReq) (res *AndroidContainerExecRes, err error) {
	if err = c.doPost(ctx, "/android/exec", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &AndroidContainerExecRes{}, nil
}

// GetAndroidContainerList 获取安卓云机列表
func (c *Controller) GetAndroidContainerList(ctx context.Context, req *GetAndroidContainerListReq) (res *GetAndroidContainerListRes, err error) {
	query := map[string]string{}
	if req != nil {
		if req.Name != "" {
			query["name"] = req.Name
		}
		if req.Running {
			query["running"] = "true"
		}
		if req.IndexNum > 0 {
			query["indexNum"] = fmt.Sprintf("%d", req.IndexNum)
		}
	}

	var data struct {
		Count int           `json:"count"`
		List  []AndroidItem `json:"list"`
	}
	if err = c.doGet(ctx, "/android", query, &data); err != nil {
		return nil, err
	}
	return &GetAndroidContainerListRes{Count: data.Count, List: data.List}, nil
}
