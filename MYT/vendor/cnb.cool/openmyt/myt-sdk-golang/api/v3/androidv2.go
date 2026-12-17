package v3

import "context"

// CreateAndroidContainerV2 创建V2镜像安卓云机
func (c *Controller) CreateAndroidContainerV2(ctx context.Context, req *CreateAndroidContainerV2Req) (res *CreateAndroidContainerV2Res, err error) {
	var data struct {
		Id string `json:"id"`
	}
	if err = c.doPost(ctx, "/androidV2", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &CreateAndroidContainerV2Res{Id: data.Id}, nil
}

// ResetAndroidContainerV2 重置V2镜像安卓云机
func (c *Controller) ResetAndroidContainerV2(ctx context.Context, req *ResetAndroidContainerV2Req) (res *ResetAndroidContainerV2Res, err error) {
	if err = c.doPut(ctx, "/androidV2", req, nil, nil, nil); err != nil {
		return nil, err
	}
	return &ResetAndroidContainerV2Res{}, nil
}

// SwitchAndroidImageV2 切换V2镜像
func (c *Controller) SwitchAndroidImageV2(ctx context.Context, req *SwitchAndroidImageV2Req) (res *SwitchAndroidImageV2Res, err error) {
	var data struct {
		Message string `json:"message"`
	}
	if err = c.doPost(ctx, "/androidV2/switchImage", req, nil, nil, &data); err != nil {
		return nil, err
	}
	return &SwitchAndroidImageV2Res{Message: data.Message}, nil
}
