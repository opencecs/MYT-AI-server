package v3

import "context"

// AndroidItem 安卓云机信息
type AndroidItem struct {
	Id           string                   `json:"id" dc:"云机容器ID"`
	Name         string                   `json:"name" dc:"云机名称"`
	Status       string                   `json:"status" dc:"状态"`
	AndroidType  string                   `json:"androidType" dc:"安卓类型"`
	IndexNum     int                      `json:"indexNum" dc:"云机实例位序号"`
	DataPath     string                   `json:"dataPath" dc:"云机Data文件在设备里的路径"`
	ModelPath    string                   `json:"modelPath" dc:"云机机型文件在设备里的路径"`
	Image        string                   `json:"image" dc:"云机所用的镜像"`
	Ip           string                   `json:"ip" dc:"云机局域网IP"`
	NetworkName  string                   `json:"networkName" dc:"容器网卡名称"`
	PortBindings map[string][]PortBinding `json:"portBindings" dc:"端口绑定"`
	Dns          string                   `json:"dns" dc:"云机DNS"`
	DoboxFps     string                   `json:"doboxFps" dc:"云机FPS"`
	DoboxWidth   string                   `json:"doboxWidth" dc:"云机宽度"`
	DoboxHeight  string                   `json:"doboxHeight" dc:"云机高度"`
	DoboxDpi     string                   `json:"doboxDpi" dc:"云机DPI"`
	Mgenable     string                   `json:"mgenable" dc:"是否启用MG"`
	Gmsenable    string                   `json:"gmsenable" dc:"是否启用GMS"`
	S5User       string                   `json:"s5User" dc:"S5代理用户名"`
	S5Password   string                   `json:"s5Password" dc:"S5代理密码"`
	S5IP         string                   `json:"s5IP" dc:"S5代理IP"`
	S5Port       string                   `json:"s5Port" dc:"S5代理端口"`
	S5Type       string                   `json:"s5Type" dc:"S5代理类型"`
	Created      string                   `json:"created" dc:"创建时间"`
	Started      string                   `json:"started" dc:"启动时间"`
	Finished     string                   `json:"finished" dc:"完成时间"`
	CustomBinds  []string                 `json:"customBinds" dc:"自定义绑定"`
	PINCode      string                   `json:"PINCode" dc:"PIN码"`
	AdbPort      int                      `json:"adbPort" dc:"ADB端口"`
	RandomFile   bool                     `json:"randomFile" dc:"是否随机文件"`
}

// PortBinding 端口绑定
type PortBinding struct {
	HostIp   string `json:"HostIp" dc:"主机IP"`
	HostPort string `json:"HostPort" dc:"主机端口"`
}

// GetAndroidContainerListReq 获取安卓云机列表请求
type GetAndroidContainerListReq struct {
	Name     string `json:"name" dc:"可根据云机名过滤"`
	Running  bool   `json:"running" dc:"根据云机容器是否运行过滤，false是查询所有"`
	IndexNum int    `json:"indexNum" dc:"根据云机实例位序号过滤"`
}

// GetAndroidContainerListRes 获取安卓云机列表响应
type GetAndroidContainerListRes struct {
	Count int           `json:"count" dc:"总数"`
	List  []AndroidItem `json:"list" dc:"安卓云机列表"`
}

// DeleteAndroidContainerReq 删除安卓云机请求
type DeleteAndroidContainerReq struct {
	Name string `json:"name" dc:"云机名称" v:"required"`
}

// DeleteAndroidContainerRes 删除安卓云机响应
type DeleteAndroidContainerRes struct{}

// CreateAndroidContainerReq 创建安卓云机请求
type CreateAndroidContainerReq struct {
	Name          string            `json:"name" dc:"云机名称" v:"required"`
	ModelId       string            `json:"modelId" dc:"线上机型ID"`
	ModelName     string            `json:"modelName" dc:"线上机型名称"`
	LocalModel    string            `json:"localModel" dc:"本地机型名称"`
	ModelStatic   string            `json:"modelStatic" dc:"本地静态机型名称"`
	IndexNum      int               `json:"indexNum" dc:"实例序号"`
	ImageUrl      string            `json:"imageUrl" dc:"镜像完整地址" v:"required"`
	SandboxSize   string            `json:"sandboxSize" dc:"沙盒大小"`
	Dns           string            `json:"dns" dc:"云机DNS" v:"required"`
	Offset        string            `json:"offset" dc:"云机的开机时间"`
	DoboxFps      string            `json:"doboxFps" dc:"云机FPS"`
	DoboxWidth    string            `json:"doboxWidth" dc:"云机分辨率的宽"`
	DoboxHeight   string            `json:"doboxHeight" dc:"云机分辨率的高"`
	DoboxDpi      string            `json:"doboxDpi" dc:"云机DPI"`
	MacVlanIp     string            `json:"macVlanIp" dc:"独立IP设置"`
	Start         bool              `json:"start" dc:"创建完成开机，默认开机"`
	Mgenable      string            `json:"mgenable" dc:"magisk开关，0-关，1-开"`
	Gmsenable     string            `json:"gmsenable" dc:"gms开关，0-关，1-开"`
	Latitude      float64           `json:"latitude" dc:"纬度"`
	Longitude     float64           `json:"longitude" dc:"经度"`
	CountryCode   string            `json:"countryCode" dc:"国家代码"`
	PortMappings  []PortMappingItem `json:"portMappings" dc:"增加自定义端口映射"`
	S5User        string            `json:"s5User" dc:"s5的用户名"`
	S5Password    string            `json:"s5Password" dc:"s5的密码"`
	S5IP          string            `json:"s5IP" dc:"s5的IP"`
	S5Port        string            `json:"s5Port" dc:"s5的端口"`
	S5Type        string            `json:"s5Type" dc:"代理类型"`
	VpcID         int               `json:"vpcID" dc:"添加的魔云腾VPC节点ID"`
	WhiteListDns  []string          `json:"whiteListDns" dc:"dns白名单"`
	MytBridgeName string            `json:"mytBridgeName" dc:"myt_bridge网卡名"`
	CustomBinds   []string          `json:"customBinds" dc:"自定义文件映射"`
	PINCode       string            `json:"PINCode" dc:"自定义屏幕锁屏密码"`
	AdbPort       int               `json:"adbPort" dc:"自定义adb端口"`
	RandomFile    bool              `json:"randomFile" dc:"随机系统文件名"`
}

// PortMappingItem 端口映射项
type PortMappingItem struct {
	ContainerPort int    `json:"containerPort" dc:"容器内端口"`
	HostPort      int    `json:"hostPort" dc:"主机端口"`
	HostIP        string `json:"hostIP" dc:"主机IP"`
	Protocol      string `json:"protocol" dc:"协议"`
}

// CreateAndroidContainerRes 创建安卓云机响应
type CreateAndroidContainerRes struct {
	Id string `json:"id" dc:"云机容器ID"`
}

// CreateAndroidContainerV2Req 创建V2镜像安卓云机请求
type CreateAndroidContainerV2Req struct {
	Name        string `json:"name" dc:"云机名称" v:"required"`
	ImageUrl    string `json:"imageUrl" dc:"镜像完整地址" v:"required"`
	SandboxSize string `json:"sandboxSize" dc:"沙盒大小，例如16GB，32GB"`
	IndexNum    int    `json:"indexNum" dc:"实例序号，P1范围1-24，Q1范围1-12，传0将自动分配一个空闲实例序号"`
	Dns         string `json:"dns" dc:"云机DNS，例如223.5.5.5" v:"required"`
	Offset      string `json:"offset" dc:"云机的开机时间"`
	DoboxFps    string `json:"doboxFps" dc:"云机FPS"`
	DoboxWidth  string `json:"doboxWidth" dc:"云机分辨率的宽"`
	DoboxHeight string `json:"doboxHeight" dc:"云机分辨率的高"`
	DoboxDpi    string `json:"doboxDpi" dc:"云机DPI"`
	Enforce     bool   `json:"enforce" dc:"安全模式，默认开启"`
	MacVlanIp   string `json:"macVlanIp" dc:"独立IP设置"`
	Start       bool   `json:"start" dc:"创建完成开机，默认开机"`
	VpcID       int    `json:"vpcID" dc:"添加的魔云腾VPC节点ID"`
}

// CreateAndroidContainerV2Res 创建V2镜像安卓云机响应
type CreateAndroidContainerV2Res struct {
	Id string `json:"id" dc:"云机容器ID"`
}

// ResetAndroidContainerV2Req 重置V2镜像安卓云机请求
type ResetAndroidContainerV2Req struct {
	Name string `json:"name" dc:"云机名称" v:"required"`
}

// ResetAndroidContainerV2Res 重置V2镜像安卓云机响应
type ResetAndroidContainerV2Res struct{}

// SwitchAndroidImageV2Req 切换V2镜像请求
type SwitchAndroidImageV2Req struct {
	Name        string `json:"name" dc:"云机名称" v:"required"`
	ImageUrl    string `json:"imageUrl" dc:"镜像完整地址" v:"required"`
	Dns         string `json:"dns" dc:"云机DNS，例如223.5.5.5"`
	Offset      string `json:"offset" dc:"云机的开机时间"`
	DoboxFps    string `json:"doboxFps" dc:"云机FPS"`
	DoboxWidth  string `json:"doboxWidth" dc:"云机分辨率的宽"`
	DoboxHeight string `json:"doboxHeight" dc:"云机分辨率的高"`
	DoboxDpi    string `json:"doboxDpi" dc:"云机DPI"`
	Enforce     bool   `json:"enforce" dc:"安全模式，默认开启"`
	MacVlanIp   string `json:"macVlanIp" dc:"独立IP设置"`
	Start       bool   `json:"start" dc:"创建完成开机，默认不开机"`
	VpcID       int    `json:"vpcID" dc:"添加的魔云腾VPC节点ID"`
	AdbPort     int    `json:"adbPort" dc:"自定义adb端口，默认5555，设置端口0的时候不开启adb"`
}

// SwitchAndroidImageV2Res 切换V2镜像响应
type SwitchAndroidImageV2Res struct {
	Message string `json:"message" dc:"消息"`
}

// StartAndroidContainerReq 启动安卓云机请求
type StartAndroidContainerReq struct {
	Name string `json:"name" dc:"云机名称" v:"required"`
}

// StartAndroidContainerRes 启动安卓云机响应
type StartAndroidContainerRes struct{}

// StopAndroidContainerReq 停止安卓云机请求
type StopAndroidContainerReq struct {
	Name string `json:"name" dc:"云机名称" v:"required"`
}

// StopAndroidContainerRes 停止安卓云机响应
type StopAndroidContainerRes struct{}

// RestartAndroidContainerReq 重启安卓云机请求
type RestartAndroidContainerReq struct {
	Name string `json:"name" dc:"云机名称" v:"required"`
}

// RestartAndroidContainerRes 重启安卓云机响应
type RestartAndroidContainerRes struct{}

// ResetAndroidContainerReq 重置安卓云机请求
type ResetAndroidContainerReq struct {
	Name        string  `json:"name" dc:"云机名称" v:"required"`
	Latitude    float64 `json:"latitude" dc:"纬度"`
	Longitude   float64 `json:"longitude" dc:"经度"`
	CountryCode string  `json:"countryCode" dc:"国家代码"`
}

// ResetAndroidContainerRes 重置安卓云机响应
type ResetAndroidContainerRes struct{}

// RenameAndroidContainerReq 重命名安卓云机请求
type RenameAndroidContainerReq struct {
	Name    string `json:"name" dc:"云机名称" v:"required"`
	NewName string `json:"newName" dc:"云机新名称" v:"required"`
}

// RenameAndroidContainerRes 重命名安卓云机响应
type RenameAndroidContainerRes struct{}

// SwitchAndroidImageReq 切换安卓镜像请求
type SwitchAndroidImageReq struct {
	Name          string            `json:"name" dc:"云机名称" v:"required"`
	ImageUrl      string            `json:"imageUrl" dc:"镜像完整地址" v:"required"`
	Dns           string            `json:"dns" dc:"云机DNS"`
	Offset        string            `json:"offset" dc:"云机的开机时间"`
	DoboxFps      string            `json:"doboxFps" dc:"云机FPS"`
	DoboxWidth    string            `json:"doboxWidth" dc:"云机分辨率的宽"`
	DoboxHeight   string            `json:"doboxHeight" dc:"云机分辨率的高"`
	DoboxDpi      string            `json:"doboxDpi" dc:"云机DPI"`
	MacVlanIp     string            `json:"macVlanIp" dc:"独立IP设置"`
	Start         bool              `json:"start" dc:"创建完成开机"`
	Mgenable      string            `json:"mgenable" dc:"magisk开关"`
	Gmsenable     string            `json:"gmsenable" dc:"gms开关"`
	Latitude      float64           `json:"latitude" dc:"纬度"`
	Longitude     float64           `json:"longitude" dc:"经度"`
	CountryCode   string            `json:"countryCode" dc:"国家代码"`
	S5User        string            `json:"s5User" dc:"s5的用户名"`
	S5Password    string            `json:"s5Password" dc:"s5的密码"`
	S5IP          string            `json:"s5IP" dc:"s5的IP"`
	S5Port        string            `json:"s5Port" dc:"s5的端口"`
	S5Type        string            `json:"s5Type" dc:"代理类型"`
	VpcID         int               `json:"vpcID" dc:"添加的魔云腾VPC节点ID"`
	WhiteListDns  []string          `json:"whiteListDns" dc:"dns白名单"`
	PortMappings  []PortMappingItem `json:"portMappings" dc:"增加自定义端口映射"`
	MytBridgeName string            `json:"mytBridgeName" dc:"myt_bridge网卡名"`
	CustomBinds   []string          `json:"customBinds" dc:"自定义文件映射"`
	AdbPort       int               `json:"adbPort" dc:"自定义adb端口"`
	RandomFile    bool              `json:"randomFile" dc:"随机系统文件名"`
}

// SwitchAndroidImageRes 切换安卓镜像响应
type SwitchAndroidImageRes struct {
	Message string `json:"message" dc:"消息"`
}

// SwitchAndroidPhoneModelReq 切换安卓机型请求
type SwitchAndroidPhoneModelReq struct {
	Name        string  `json:"name" dc:"云机名称" v:"required"`
	ModelId     string  `json:"modelId" dc:"机型ID"`
	LocalModel  string  `json:"localModel" dc:"本地机型名称"`
	ModelStatic string  `json:"modelStatic" dc:"本地静态机型名称"`
	Latitude    float64 `json:"latitude" dc:"纬度"`
	Longitude   float64 `json:"longitude" dc:"经度"`
	CountryCode string  `json:"countryCode" dc:"国家代码"`
}

// SwitchAndroidPhoneModelRes 切换安卓机型响应
type SwitchAndroidPhoneModelRes struct{}

// PullAndroidImageReq 拉取安卓镜像请求
type PullAndroidImageReq struct {
	ImageUrl string `json:"imageUrl" dc:"镜像完整地址" v:"required"`
}

// PullAndroidImageRes 拉取安卓镜像响应
type PullAndroidImageRes struct {
	Status  string `json:"status"`  // 拉取状态：success/No operation等
	Message string `json:"message"` // 状态详情
}

// PullProgress 拉取进度事件
type PullProgress struct {
	Status         string         `json:"status"`                   // Downloading, Pulling fs layer, success, No operation...
	Message        string         `json:"message,omitempty"`        // 状态详情
	ID             string         `json:"id,omitempty"`             // 层ID
	Progress       string         `json:"progress,omitempty"`       // 进度条 [=====>] 50.2MB/1.653GB
	ProgressDetail ProgressDetail `json:"progressDetail,omitempty"` // 进度详情（Total 为 0 表示未知大小）
}

// ProgressDetail 拉取进度详情
type ProgressDetail struct {
	Current int64 `json:"current,omitempty"` // 已下载字节数
	Total   int64 `json:"total,omitempty"`   // 总字节数（0 表示未知）
}

// PullOption 拉取选项（Functional Options 模式）
type PullOption func(*pullConfig)

// pullConfig 拉取配置
type pullConfig struct {
	onProgress func(PullProgress)
}

// WithProgress 设置进度回调函数
func WithProgress(fn func(PullProgress)) PullOption {
	return func(c *pullConfig) {
		if fn != nil {
			c.onProgress = fn
		}
	}
}

// DockerImageItem Docker镜像项
type DockerImageItem struct {
	Id       string            `json:"id" dc:"镜像ID"`
	ImageUrl string            `json:"imageUrl" dc:"镜像完整地址"`
	Size     string            `json:"size" dc:"镜像大小"`
	Created  string            `json:"created" dc:"创建时间"`
	Labels   map[string]string `json:"labels" dc:"镜像labels"`
}

// GetDockerImageListReq 获取Docker镜像列表请求
type GetDockerImageListReq struct {
	ImageName string `json:"imageName" dc:"根据镜像名过滤"`
}

// GetDockerImageListRes 获取Docker镜像列表响应
type GetDockerImageListRes struct {
	Count int               `json:"count" dc:"总数"`
	List  []DockerImageItem `json:"list" dc:"本地镜像列表"`
}

// RemoveAndroidImageReq 删除安卓镜像请求
type RemoveAndroidImageReq struct {
	Image string `json:"image" dc:"可以是镜像ID或在镜像的完整URL地址"`
}

// RemoveAndroidImageRes 删除安卓镜像响应
type RemoveAndroidImageRes struct{}

// ImageFileItem 镜像文件项
type ImageFileItem struct {
	Name string `json:"name" dc:"镜像压缩包名称"`
	Size string `json:"size" dc:"镜像压缩包大小"`
}

// GetAndroidImageTarListReq 获取安卓镜像压缩包列表请求
type GetAndroidImageTarListReq struct {
	Filename string `json:"filename" dc:"可根据文件名过滤"`
}

// GetAndroidImageTarListRes 获取安卓镜像压缩包列表响应
type GetAndroidImageTarListRes struct {
	Count int             `json:"count" dc:"总数"`
	List  []ImageFileItem `json:"list" dc:"镜像压缩包列表"`
}

// RemoveAndroidImageTarReq 删除安卓镜像压缩包请求
type RemoveAndroidImageTarReq struct {
	Filename string `json:"filename" dc:"要删除的镜像压缩包名称"`
}

// RemoveAndroidImageTarRes 删除安卓镜像压缩包响应
type RemoveAndroidImageTarRes struct{}

// ExportAndroidImageReq 导出安卓镜像请求
type ExportAndroidImageReq struct {
	ImageUrl string `json:"imageUrl" dc:"要导出的镜像完整地址" v:"required"`
}

// ExportAndroidImageRes 导出安卓镜像响应
type ExportAndroidImageRes struct {
	Filename string `json:"filename" dc:"导出后的镜像包文件名"`
}

// DownloadImageTarFileReq 下载镜像压缩包请求
type DownloadImageTarFileReq struct {
	Filename string `json:"filename" dc:"要下载的镜像包名" v:"required"`
}

// DownloadImageTarFileRes 下载镜像压缩包响应
type DownloadImageTarFileRes struct{}

// ImportAndroidImageReq 导入安卓镜像请求
type ImportAndroidImageReq struct {
	File string `json:"file" dc:"导入镜像包文件，tar格式"`
}

// ImportAndroidImageRes 导入安卓镜像响应
type ImportAndroidImageRes struct{}

// ExportAndroidContainerReq 导出安卓云机请求
type ExportAndroidContainerReq struct {
	Name string `json:"name" dc:"云机名称" v:"required"`
}

// ExportAndroidContainerRes 导出安卓云机响应
type ExportAndroidContainerRes struct {
	ExportName string `json:"exportName" dc:"导出文件名"`
}

// ImportAndroidContainerReq 导入安卓云机请求
type ImportAndroidContainerReq struct {
	File     string `json:"file" dc:"导入使用本sdk导出的安卓云机"`
	IndexNum int    `json:"indexNum" dc:"实例序号"`
	Name     string `json:"name" dc:"导入后云机名称"`
}

// ImportAndroidContainerRes 导入安卓云机响应
type ImportAndroidContainerRes struct {
	Name string `json:"name" dc:"导入后云机名称"`
}

// PhoneModelItem 机型项
type PhoneModelItem struct {
	Id             string `json:"id" dc:"机型ID"`
	Name           string `json:"name" dc:"机型名称"`
	AndroidVersion string `json:"android_version" dc:"安卓版本"`
	Md5            string `json:"md5" dc:"机型文件MD5"`
	Status         string `json:"status" dc:"状态"`
	CurrentVersion int    `json:"currentVersion" dc:"当前版本"`
	SdkVer         string `json:"sdk_ver" dc:"对应sdk版本"`
	CreatedAt      int64  `json:"createdAt" dc:"创建时间"`
}

// GetPhoneModelReq 获取机型列表请求
type GetPhoneModelReq struct{}

// GetPhoneModelRes 获取机型列表响应
type GetPhoneModelRes struct {
	List  []PhoneModelItem `json:"list" dc:"机型列表"`
	Total int              `json:"total" dc:"机型数量"`
}

// CountryCodeItem 国家代码项
type CountryCodeItem struct {
	CountryName string `json:"countryName" dc:"国家名字"`
	CountryCode string `json:"countryCode" dc:"国家代码"`
}

// GetCountryCodeListReq 获取国家代码列表请求
type GetCountryCodeListReq struct{}

// GetCountryCodeListRes 获取国家代码列表响应
type GetCountryCodeListRes struct {
	Count int               `json:"count" dc:"总数"`
	List  []CountryCodeItem `json:"list" dc:"国家代码列表"`
}

// SetMacvlanReq 设置Macvlan请求
type SetMacvlanReq struct {
	Gw     string `json:"gw" dc:"网关" v:"required"`
	Subnet string `json:"subnet" dc:"掩码" v:"required"`
}

// SetMacvlanRes 设置Macvlan响应
type SetMacvlanRes struct{}

// PhoneModelBackupItem 机型备份项
type PhoneModelBackupItem struct {
	Name string `json:"name" dc:"机型备份名称"`
}

// GetPhoneModelBackupListReq 获取机型备份列表请求
type GetPhoneModelBackupListReq struct{}

// GetPhoneModelBackupListRes 获取机型备份列表响应
type GetPhoneModelBackupListRes struct {
	Count int                    `json:"count" dc:"总数"`
	List  []PhoneModelBackupItem `json:"list" dc:"机型备份列表"`
}

// RemovePhoneModelBackupReq 删除机型备份请求
type RemovePhoneModelBackupReq struct {
	Name string `json:"name" dc:"机型备份文件名称" v:"required"`
}

// RemovePhoneModelBackupRes 删除机型备份响应
type RemovePhoneModelBackupRes struct{}

// SavePhoneModelBackupReq 保存机型备份请求
type SavePhoneModelBackupReq struct {
	Name   string `json:"name" dc:"要备份机型数据的云机名称" v:"required"`
	Suffix string `json:"suffix" dc:"备份后机型数据的后缀名" v:"required"`
}

// SavePhoneModelBackupRes 保存机型备份响应
type SavePhoneModelBackupRes struct{}

// ExportPhoneModelBackupReq 导出机型备份请求
type ExportPhoneModelBackupReq struct {
	Name string `json:"name" dc:"备份机型数据文件名称" v:"required"`
}

// ExportPhoneModelBackupRes 导出机型备份响应
type ExportPhoneModelBackupRes struct{}

// ImportPhoneModelBackupReq 导入机型备份请求
type ImportPhoneModelBackupReq struct {
	File string `json:"file" dc:"导入备份机型数据ZIP包"`
}

// ImportPhoneModelBackupRes 导入机型备份响应
type ImportPhoneModelBackupRes struct{}

// AndroidContainerExecReq 安卓云机执行命令请求
type AndroidContainerExecReq struct {
	Name    string   `json:"name" dc:"云机名称" v:"required"`
	Command []string `json:"command" dc:"执行的命令" v:"required"`
}

// AndroidContainerExecRes 安卓云机执行命令响应
type AndroidContainerExecRes struct{}

// AndroidPruneAllImagesReq 清理所有镜像请求
type AndroidPruneAllImagesReq struct{}

// AndroidPruneAllImagesRes 清理所有镜像响应
type AndroidPruneAllImagesRes struct {
	PruneCount   int    `json:"pruneCount" dc:"清理数量"`
	ReleaseSpace string `json:"releaseSpace" dc:"释放空间"`
}

// DeviceV3 设备 V3 接口
type DeviceV3 interface {
	// GetAndroidContainerList 获取安卓云机列表
	GetAndroidContainerList(ctx context.Context, req *GetAndroidContainerListReq) (res *GetAndroidContainerListRes, err error)
	// DeleteAndroidContainer 删除安卓云机
	DeleteAndroidContainer(ctx context.Context, req *DeleteAndroidContainerReq) (res *DeleteAndroidContainerRes, err error)
	// CreateAndroidContainer 创建安卓云机
	CreateAndroidContainer(ctx context.Context, req *CreateAndroidContainerReq) (res *CreateAndroidContainerRes, err error)
	// CreateAndroidContainerV2 创建V2镜像安卓云机
	CreateAndroidContainerV2(ctx context.Context, req *CreateAndroidContainerV2Req) (res *CreateAndroidContainerV2Res, err error)
	// StartAndroidContainer 启动安卓云机
	StartAndroidContainer(ctx context.Context, req *StartAndroidContainerReq) (res *StartAndroidContainerRes, err error)
	// StopAndroidContainer 停止安卓云机
	StopAndroidContainer(ctx context.Context, req *StopAndroidContainerReq) (res *StopAndroidContainerRes, err error)
	// RestartAndroidContainer 重启安卓云机
	RestartAndroidContainer(ctx context.Context, req *RestartAndroidContainerReq) (res *RestartAndroidContainerRes, err error)
	// ResetAndroidContainer 重置安卓云机
	ResetAndroidContainer(ctx context.Context, req *ResetAndroidContainerReq) (res *ResetAndroidContainerRes, err error)
	// ResetAndroidContainerV2 重置V2镜像安卓云机
	ResetAndroidContainerV2(ctx context.Context, req *ResetAndroidContainerV2Req) (res *ResetAndroidContainerV2Res, err error)
	// RenameAndroidContainer 重命名安卓云机
	RenameAndroidContainer(ctx context.Context, req *RenameAndroidContainerReq) (res *RenameAndroidContainerRes, err error)
	// SwitchAndroidImage 切换安卓镜像
	SwitchAndroidImage(ctx context.Context, req *SwitchAndroidImageReq) (res *SwitchAndroidImageRes, err error)
	// SwitchAndroidImageV2 切换V2镜像
	SwitchAndroidImageV2(ctx context.Context, req *SwitchAndroidImageV2Req) (res *SwitchAndroidImageV2Res, err error)
	// SwitchAndroidPhoneModel 切换安卓机型
	SwitchAndroidPhoneModel(ctx context.Context, req *SwitchAndroidPhoneModelReq) (res *SwitchAndroidPhoneModelRes, err error)
	// PullAndroidImage 拉取安卓镜像，opts 可选进度回调
	PullAndroidImage(ctx context.Context, req *PullAndroidImageReq, opts ...PullOption) (res *PullAndroidImageRes, err error)
	// GetDockerImageList 获取Docker镜像列表
	GetDockerImageList(ctx context.Context, req *GetDockerImageListReq) (res *GetDockerImageListRes, err error)
	// RemoveAndroidImage 删除安卓镜像
	RemoveAndroidImage(ctx context.Context, req *RemoveAndroidImageReq) (res *RemoveAndroidImageRes, err error)
	// GetAndroidImageTarList 获取安卓镜像压缩包列表
	GetAndroidImageTarList(ctx context.Context, req *GetAndroidImageTarListReq) (res *GetAndroidImageTarListRes, err error)
	// RemoveAndroidImageTar 删除安卓镜像压缩包
	RemoveAndroidImageTar(ctx context.Context, req *RemoveAndroidImageTarReq) (res *RemoveAndroidImageTarRes, err error)
	// ExportAndroidImage 导出安卓镜像
	ExportAndroidImage(ctx context.Context, req *ExportAndroidImageReq) (res *ExportAndroidImageRes, err error)
	// DownloadImageTarFile 下载镜像压缩包
	DownloadImageTarFile(ctx context.Context, req *DownloadImageTarFileReq) (res *DownloadImageTarFileRes, err error)
	// ImportAndroidImage 导入安卓镜像
	ImportAndroidImage(ctx context.Context, req *ImportAndroidImageReq) (res *ImportAndroidImageRes, err error)
	// ExportAndroidContainer 导出安卓云机
	ExportAndroidContainer(ctx context.Context, req *ExportAndroidContainerReq) (res *ExportAndroidContainerRes, err error)
	// ImportAndroidContainer 导入安卓云机
	ImportAndroidContainer(ctx context.Context, req *ImportAndroidContainerReq) (res *ImportAndroidContainerRes, err error)
	// GetPhoneModel 获取机型列表
	GetPhoneModel(ctx context.Context, req *GetPhoneModelReq) (res *GetPhoneModelRes, err error)
	// GetCountryCodeList 获取国家代码列表
	GetCountryCodeList(ctx context.Context, req *GetCountryCodeListReq) (res *GetCountryCodeListRes, err error)
	// SetMacvlan 设置Macvlan
	SetMacvlan(ctx context.Context, req *SetMacvlanReq) (res *SetMacvlanRes, err error)
	// GetPhoneModelBackupList 获取机型备份列表
	GetPhoneModelBackupList(ctx context.Context, req *GetPhoneModelBackupListReq) (res *GetPhoneModelBackupListRes, err error)
	// RemovePhoneModelBackup 删除机型备份
	RemovePhoneModelBackup(ctx context.Context, req *RemovePhoneModelBackupReq) (res *RemovePhoneModelBackupRes, err error)
	// SavePhoneModelBackup 保存机型备份
	SavePhoneModelBackup(ctx context.Context, req *SavePhoneModelBackupReq) (res *SavePhoneModelBackupRes, err error)
	// ExportPhoneModelBackup 导出机型备份
	ExportPhoneModelBackup(ctx context.Context, req *ExportPhoneModelBackupReq) (res *ExportPhoneModelBackupRes, err error)
	// ImportPhoneModelBackup 导入机型备份
	ImportPhoneModelBackup(ctx context.Context, req *ImportPhoneModelBackupReq) (res *ImportPhoneModelBackupRes, err error)
	// AndroidContainerExec 安卓云机执行命令
	AndroidContainerExec(ctx context.Context, req *AndroidContainerExecReq) (res *AndroidContainerExecRes, err error)
	// AndroidPruneAllImages 清理所有镜像
	AndroidPruneAllImages(ctx context.Context, req *AndroidPruneAllImagesReq) (res *AndroidPruneAllImagesRes, err error)
}
