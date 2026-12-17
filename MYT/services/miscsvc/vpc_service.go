// Package miscsvc 杂项服务域：VPC 管理、MCP server 热启停、客户端自升级
// 与更新命令行参数解析。
package miscsvc

import (
	"strconv"
	"time"

	mytsdkapi "github.com/moyunteng/myt/internal/sdkapi"
	sdkapisvc "github.com/moyunteng/myt/services/sdkapi"
)

type VpcServiceWrapper struct {
	sdkApiSvc sdkapisvc.ClientFactory
}

// NewVpcServiceWrapper 创建 VPC 服务（经 SDK 客户端访问设备）。
func NewVpcServiceWrapper(sdkApiSvc sdkapisvc.ClientFactory) *VpcServiceWrapper {
	return &VpcServiceWrapper{sdkApiSvc: sdkApiSvc}
}

// ListVpcGroups 拉取设备 VPC 分组列表。
func (s *VpcServiceWrapper) ListVpcGroups(deviceIP string) ([]mytsdkapi.VpcGroup, error) {
	return s.sdkApiSvc.NewClient(deviceIP).ListVpcGroups()
}

// CreateVpcGroup 创建 VPC 分组。
func (s *VpcServiceWrapper) CreateVpcGroup(deviceIP, alias, url string, source int, addresses []string, viaVpcIds []int, viaAddresses []string) error {
	return s.sdkApiSvc.NewClient(deviceIP).CreateVpcGroup(mytsdkapi.CreateVpcGroupRequest{
		Alias:        alias,
		URL:          url,
		Source:       source,
		Addresses:    addresses,
		ViaVpcIds:    viaVpcIds,
		ViaAddresses: viaAddresses,
	})
}

// DeleteVpcGroup 删除 VPC 分组。
func (s *VpcServiceWrapper) DeleteVpcGroup(deviceIP, idStr string) error {
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return err
	}
	return s.sdkApiSvc.NewClient(deviceIP).DeleteVpcGroup(id)
}

// UpdateVpcGroup 更新 VPC 分组。
func (s *VpcServiceWrapper) UpdateVpcGroup(deviceIP, idStr string) error {
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return err
	}
	return s.sdkApiSvc.NewClient(deviceIP).UpdateVpcGroup(id)
}

// UpdateVpcGroupAlias 更新 VPC 分组别名。
func (s *VpcServiceWrapper) UpdateVpcGroupAlias(deviceIP, idStr, newAlias string) error {
	id, err := strconv.Atoi(idStr)
	if err != nil {
		return err
	}
	return s.sdkApiSvc.NewClient(deviceIP).UpdateVpcGroupAlias(id, newAlias)
}

// GetContainerRules 拉取容器网络规则。
func (s *VpcServiceWrapper) GetContainerRules(deviceIP string) ([]mytsdkapi.VpcNodeRule, error) {
	return s.sdkApiSvc.NewClient(deviceIP).GetContainerRules()
}

// AddVpcRule 添加单条 VPC 规则。
func (s *VpcServiceWrapper) AddVpcRule(deviceIP, name string, vpcID int) error {
	return s.sdkApiSvc.NewClient(deviceIP).AddVpcRule(name, vpcID)
}

// AddVpcRuleBatch 批量添加 VPC 规则。
func (s *VpcServiceWrapper) AddVpcRuleBatch(deviceIP string, names []string, vpcID int) error {
	return s.sdkApiSvc.NewClient(deviceIP).AddVpcRuleBatch(names, vpcID)
}

// DeleteVpcRule 删除单条 VPC 规则。
func (s *VpcServiceWrapper) DeleteVpcRule(deviceIP, name string) error {
	return s.sdkApiSvc.NewClient(deviceIP).DeleteVpcRule(name)
}

// DeleteVpcRuleBatch 批量删除 VPC 规则。
func (s *VpcServiceWrapper) DeleteVpcRuleBatch(deviceIP string, names []string) error {
	return s.sdkApiSvc.NewClient(deviceIP).DeleteVpcRuleBatch(names)
}

// DeleteVpc 删除 VPC 配置。
func (s *VpcServiceWrapper) DeleteVpc(deviceIP, vpcIDStr string) error {
	id, err := strconv.Atoi(vpcIDStr)
	if err != nil {
		return err
	}
	return s.sdkApiSvc.NewClient(deviceIP).DeleteVpc(id)
}

// UpdateVpcConfig 编辑VPC节点（PUT /mytVpc），保存后设备端自动重生成 xray 配置并同步云机
func (s *VpcServiceWrapper) UpdateVpcConfig(deviceIP string, vpcID int, remarks string, profile mytsdkapi.VpcProfile) error {
	return s.sdkApiSvc.NewClient(deviceIP).UpdateVpcConfig(vpcID, remarks, &profile)
}

// TestVpcLatency 测试 VPC 延迟。
func (s *VpcServiceWrapper) TestVpcLatency(deviceIP, address string) (*mytsdkapi.VpcTestResult, error) {
	// 测速是长耗时操作（设备端逐条探测代理链路），不走 15s 全局超时，专用 60s
	return s.sdkApiSvc.NewClientWithTimeout(deviceIP, 60*time.Second).TestVpcLatency(address)
}

// EnableWhiteListDNS 启用容器 DNS 白名单。
func (s *VpcServiceWrapper) EnableWhiteListDNS(deviceIP string, ruleID int, enable bool, whiteListDns []string) error {
	return s.sdkApiSvc.NewClient(deviceIP).EnableWhiteListDNS(ruleID, enable, whiteListDns)
}

// EnableVpcRule 启停 VPC 规则。
func (s *VpcServiceWrapper) EnableVpcRule(deviceIP string, ruleID int, enable bool) error {
	return s.sdkApiSvc.NewClient(deviceIP).EnableVpcRule(ruleID, enable)
}

// GetDomainFilters 拉取容器域名过滤配置。
func (s *VpcServiceWrapper) GetDomainFilters(deviceIP, containerID string) (*mytsdkapi.DomainFilter, error) {
	return s.sdkApiSvc.NewClient(deviceIP).GetDomainFilters(containerID)
}

// SetDomainFilter 设置容器域名过滤。
func (s *VpcServiceWrapper) SetDomainFilter(deviceIP, containerID string, domains []string) error {
	return s.sdkApiSvc.NewClient(deviceIP).SetDomainFilter(containerID, domains)
}

// ClearDomainFilter 清空容器域名过滤。
func (s *VpcServiceWrapper) ClearDomainFilter(deviceIP, containerID string) error {
	return s.sdkApiSvc.NewClient(deviceIP).ClearDomainFilter(containerID)
}

// GetGlobalDomainFilters 拉取全局域名过滤。
func (s *VpcServiceWrapper) GetGlobalDomainFilters(deviceIP string) (*mytsdkapi.DomainFilter, error) {
	return s.sdkApiSvc.NewClient(deviceIP).GetGlobalDomainFilters()
}

// SetGlobalDomainFilter 设置全局域名过滤。
func (s *VpcServiceWrapper) SetGlobalDomainFilter(deviceIP string, domains []string) error {
	return s.sdkApiSvc.NewClient(deviceIP).SetGlobalDomainFilter(domains)
}

// ClearGlobalDomainFilter 清空全局域名过滤。
func (s *VpcServiceWrapper) ClearGlobalDomainFilter(deviceIP string) error {
	return s.sdkApiSvc.NewClient(deviceIP).ClearGlobalDomainFilter()
}

// GetDomainDirects 拉取容器域名直连配置。
func (s *VpcServiceWrapper) GetDomainDirects(deviceIP, containerID string) (*mytsdkapi.DomainDirect, error) {
	return s.sdkApiSvc.NewClient(deviceIP).GetDomainDirects(containerID)
}

// SetDomainDirect 设置容器域名直连。
func (s *VpcServiceWrapper) SetDomainDirect(deviceIP, containerID string, domains []string) error {
	return s.sdkApiSvc.NewClient(deviceIP).SetDomainDirect(containerID, domains)
}

// ClearDomainDirect 清空容器域名直连。
func (s *VpcServiceWrapper) ClearDomainDirect(deviceIP, containerID string) error {
	return s.sdkApiSvc.NewClient(deviceIP).ClearDomainDirect(containerID)
}

// --- 域名中转路由 ---

// GetDomainRoutes 拉取容器域名路由配置。
func (s *VpcServiceWrapper) GetDomainRoutes(deviceIP, containerID string) (*mytsdkapi.DomainRoute, error) {
	return s.sdkApiSvc.NewClient(deviceIP).GetDomainRoutes(containerID)
}

// SetDomainRoutes 设置容器域名路由。
func (s *VpcServiceWrapper) SetDomainRoutes(deviceIP, containerID string, routes []mytsdkapi.DomainRouteEntry) error {
	return s.sdkApiSvc.NewClient(deviceIP).SetDomainRoutes(containerID, routes)
}

// ClearDomainRoutes 清空容器域名路由。
func (s *VpcServiceWrapper) ClearDomainRoutes(deviceIP, containerID string) error {
	return s.sdkApiSvc.NewClient(deviceIP).ClearDomainRoutes(containerID)
}

// --- 私有网卡 ---

// ListPrivateNics 列出容器私网网卡。
func (s *VpcServiceWrapper) ListPrivateNics(deviceIP string) ([]mytsdkapi.PrivateNic, error) {
	return s.sdkApiSvc.NewClient(deviceIP).ListPrivateNics()
}

// CreatePrivateNic 创建容器私网网卡。
func (s *VpcServiceWrapper) CreatePrivateNic(deviceIP, customName, cidr string) error {
	return s.sdkApiSvc.NewClient(deviceIP).CreatePrivateNic(customName, cidr)
}

// UpdatePrivateNic 更新容器私网配置。
func (s *VpcServiceWrapper) UpdatePrivateNic(deviceIP, name, newCidr string) error {
	return s.sdkApiSvc.NewClient(deviceIP).UpdatePrivateNic(name, newCidr)
}

// DeletePrivateNic 删除容器私网网卡。
func (s *VpcServiceWrapper) DeletePrivateNic(deviceIP, name string) error {
	return s.sdkApiSvc.NewClient(deviceIP).DeletePrivateNic(name)
}

// --- 公有网卡 ---

// GetPublicNicInfo 查询宿主公网网卡信息。
func (s *VpcServiceWrapper) GetPublicNicInfo(deviceIP string) (*mytsdkapi.PublicNicInfo, error) {
	return s.sdkApiSvc.NewClient(deviceIP).GetPublicNicInfo()
}

// UpdateMacVlan 更新容器 macvlan 配置。
func (s *VpcServiceWrapper) UpdateMacVlan(deviceIP, gw, subnet string) error {
	return s.sdkApiSvc.NewClient(deviceIP).UpdateMacVlan(gw, subnet)
}

// CreateMacVlan 创建 macvlan 网络。
func (s *VpcServiceWrapper) CreateMacVlan(deviceIP, gw, subnet string) error {
	return s.sdkApiSvc.NewClient(deviceIP).CreateMacVlan(gw, subnet)
}

// DeleteMacVlan 删除 macvlan 网络。
func (s *VpcServiceWrapper) DeleteMacVlan(deviceIP string) error {
	return s.sdkApiSvc.NewClient(deviceIP).DeleteMacVlan()
}

// GetNetworkInfo 查询设备网络信息。
func (s *VpcServiceWrapper) GetNetworkInfo(deviceIP string) (*mytsdkapi.NetworkInfo, error) {
	return s.sdkApiSvc.NewClient(deviceIP).GetNetworkInfo()
}
