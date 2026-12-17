package v3

import (
	"context"
	"fmt"
	"net/url"
)

// CreateAndroidContainer 创建V3镜像安卓云机
func (c *Controller) CreateAndroidContainer(ctx context.Context, req *CreateAndroidContainerReq) (res *CreateAndroidContainerRes, err error) {
	var data struct {
		Id string `json:"id"`
	}
	if err = c.doPost(ctx, "/android", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &CreateAndroidContainerRes{Id: data.Id}, nil
}

// ResetAndroidContainer 重置V3镜像安卓云机
func (c *Controller) ResetAndroidContainer(ctx context.Context, req *ResetAndroidContainerReq) (res *ResetAndroidContainerRes, err error) {
	if err = c.doPut(ctx, "/android", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &ResetAndroidContainerRes{}, nil
}

// SwitchAndroidImage 切换V3镜像
func (c *Controller) SwitchAndroidImage(ctx context.Context, req *SwitchAndroidImageReq) (res *SwitchAndroidImageRes, err error) {
	var data struct {
		Message string `json:"message"`
	}
	if err = c.doPost(ctx, "/android/switchImage", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &SwitchAndroidImageRes{Message: data.Message}, nil
}

// SwitchAndroidPhoneModel 切换安卓机型
func (c *Controller) SwitchAndroidPhoneModel(ctx context.Context, req *SwitchAndroidPhoneModelReq) (res *SwitchAndroidPhoneModelRes, err error) {
	if err = c.doPost(ctx, "/android/switchModel", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &SwitchAndroidPhoneModelRes{}, nil
}

// GetPhoneModel 获取机型列表
func (c *Controller) GetPhoneModel(ctx context.Context, req *GetPhoneModelReq) (res *GetPhoneModelRes, err error) {
	var data struct {
		List  []PhoneModelItem `json:"list"`
		Total int              `json:"total"`
	}
	if err = c.doGet(ctx, "/android/phoneModel", nil, &data); err != nil {
		return nil, err
	}
	return &GetPhoneModelRes{List: data.List, Total: data.Total}, nil
}

// GetCountryCodeList 获取国家代码列表
func (c *Controller) GetCountryCodeList(ctx context.Context, req *GetCountryCodeListReq) (res *GetCountryCodeListRes, err error) {
	var data struct {
		Count int               `json:"count"`
		List  []CountryCodeItem `json:"list"`
	}
	if err = c.doGet(ctx, "/android/countryCode", nil, &data); err != nil {
		return nil, err
	}
	return &GetCountryCodeListRes{Count: data.Count, List: data.List}, nil
}

// GetPhoneModelBackupList 获取机型备份列表
func (c *Controller) GetPhoneModelBackupList(ctx context.Context, req *GetPhoneModelBackupListReq) (res *GetPhoneModelBackupListRes, err error) {
	var data struct {
		Count int                    `json:"count"`
		List  []PhoneModelBackupItem `json:"list"`
	}
	if err = c.doGet(ctx, "/android/backup/model", nil, &data); err != nil {
		return nil, err
	}
	return &GetPhoneModelBackupListRes{Count: data.Count, List: data.List}, nil
}

// RemovePhoneModelBackup 删除机型备份
func (c *Controller) RemovePhoneModelBackup(ctx context.Context, req *RemovePhoneModelBackupReq) (res *RemovePhoneModelBackupRes, err error) {
	path := fmt.Sprintf("/android/backup/model?name=%s", url.QueryEscape(req.Name))
	if err = c.doDelete(ctx, path, nil, nil); err != nil {
		return nil, err
	}
	return &RemovePhoneModelBackupRes{}, nil
}

// SavePhoneModelBackup 保存机型备份
func (c *Controller) SavePhoneModelBackup(ctx context.Context, req *SavePhoneModelBackupReq) (res *SavePhoneModelBackupRes, err error) {
	if err = c.doPost(ctx, "/android/backup/model", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &SavePhoneModelBackupRes{}, nil
}

// ExportPhoneModelBackup 导出机型备份
func (c *Controller) ExportPhoneModelBackup(ctx context.Context, req *ExportPhoneModelBackupReq) (res *ExportPhoneModelBackupRes, err error) {
	query := map[string]string{
		"name": req.Name,
	}
	if err = c.doGet(ctx, "/android/backup/modelExport", query, nil); err != nil {
		return nil, err
	}
	return &ExportPhoneModelBackupRes{}, nil
}

// ImportPhoneModelBackup 导入机型备份
func (c *Controller) ImportPhoneModelBackup(ctx context.Context, req *ImportPhoneModelBackupReq) (res *ImportPhoneModelBackupRes, err error) {
	if err = c.doPost(ctx, "/android/backup/modelImport", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &ImportPhoneModelBackupRes{}, nil
}
