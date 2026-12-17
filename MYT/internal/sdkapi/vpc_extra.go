package sdkapi

import (
	"encoding/json"
	"fmt"
)

// AddVpcRuleBatch 批量添加容器到VPC组
func (c *Client) AddVpcRuleBatch(names []string, vpcID int) error {
	payload := map[string]any{
		"names": names,
		"vpcID": vpcID,
	}
	body, err := c.postJSON("/mytVpc/addRule/batch", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// DeleteVpcRuleBatch 批量从VPC组移除容器
func (c *Client) DeleteVpcRuleBatch(names []string) error {
	payload := map[string]any{
		"name": names,
	}
	body, err := c.postJSON("/mytVpc/delRule/batch", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// GetGlobalDomainFilters 获取全局域名过滤列表
func (c *Client) GetGlobalDomainFilters() (*DomainFilter, error) {
	body, err := c.get("/mytVpc/domainFilter/global")
	if err != nil {
		return nil, err
	}
	if len(body) == 0 {
		return nil, nil
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return nil, nil
	}
	if resp.Data == nil || len(resp.Data) == 0 {
		return nil, nil
	}
	// data 是 {"domains":[...]} 结构，不是列表型 {"count":N,"list":[...]}
	// 不能用 parseData（它会走 parseListData 试图从 list 字段取值，导致 domains 丢失）
	var df DomainFilter
	if err := json.Unmarshal(resp.Data, &df); err != nil {
		return nil, nil
	}
	return &df, nil
}

// SetGlobalDomainFilter 设置全局域名过滤
func (c *Client) SetGlobalDomainFilter(domains []string) error {
	body, err := c.postJSON("/mytVpc/domainFilter/global", map[string]any{
		"domains": domains,
	})
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// ClearGlobalDomainFilter 清除全局域名过滤
func (c *Client) ClearGlobalDomainFilter() error {
	body, err := c.deleteWithQuery("/mytVpc/domainFilter/global")
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// Socks5Node SOCKS5 代理节点配置
type Socks5Node struct {
	Remarks       string `json:"remarks,omitempty"`
	SocksIP       string `json:"socksIp,omitempty"`
	SocksPort     int    `json:"socksPort,omitempty"`
	SocksUser     string `json:"socksUser,omitempty"`
	SocksPassword string `json:"socksPassword,omitempty"`
}

// SetVpcSocks 设置 VPC Socks5 代理
func (c *Client) SetVpcSocks(alias string, nodes []Socks5Node) error {
	payload := map[string]any{
		"alias": alias,
		"list":  nodes,
	}
	body, err := c.postJSON("/mytVpc/socks", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// EnableWhiteListDNS 启用白名单DNS
func (c *Client) EnableWhiteListDNS(ruleID int, enable bool, whiteListDns []string) error {
	payload := map[string]any{
		"ruleID":       ruleID,
		"enable":       enable,
		"whiteListDns": whiteListDns,
	}
	body, err := c.postJSON("/mytVpc/whiteListDns", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// EnableVpcRule 启用/停用云机VPC绑定（绑定关系保留：停用后流量恢复直连，重新启用即恢复走节点）
func (c *Client) EnableVpcRule(ruleID int, enable bool) error {
	payload := map[string]any{
		"ruleID": ruleID,
		"enable": enable,
	}
	body, err := c.postJSON("/mytVpc/enableRule", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// VpcProfile VPC 节点配置（完整对齐设备端 pkg/proxylink/model.ProfileItem，PUT /mytVpc 的 profile 字段）。
// 全字段透传以避免编辑任意节点（SOCKS/HTTP/Reality/gRPC/WireGuard/Hysteria2/SSTP/中转等）时截断扩展字段导致断网。
type VpcProfile struct {
	// 注意：ConfigType 不加 omitempty，避免 VMESS(0) 被省略
	ConfigType     int    `json:"configType"`
	SubscriptionID string `json:"subscriptionId,omitempty"`
	Remarks        string `json:"remarks,omitempty"`
	Server         string `json:"server,omitempty"`
	ServerPort     string `json:"serverPort,omitempty"`

	// 认证信息
	Password string `json:"password,omitempty"`
	Method   string `json:"method,omitempty"`
	Flow     string `json:"flow,omitempty"`
	Username string `json:"username,omitempty"`
	AlterId  int    `json:"alterId,omitempty"`

	// 传输层配置
	Network      string `json:"network,omitempty"`
	HeaderType   string `json:"headerType,omitempty"`
	Host         string `json:"host,omitempty"`
	Path         string `json:"path,omitempty"`
	Seed         string `json:"seed,omitempty"`
	QuicSecurity string `json:"quicSecurity,omitempty"`
	QuicKey      string `json:"quicKey,omitempty"`
	Mode         string `json:"mode,omitempty"`
	ServiceName  string `json:"serviceName,omitempty"`
	Authority    string `json:"authority,omitempty"`
	XhttpMode    string `json:"xhttpMode,omitempty"`
	XhttpExtra   string `json:"xhttpExtra,omitempty"`

	// TLS 配置
	Security      string `json:"security,omitempty"`
	SNI           string `json:"sni,omitempty"`
	ALPN          string `json:"alpn,omitempty"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	Insecure      *bool  `json:"insecure,omitempty"`
	Mldsa65Verify string `json:"mldsa65Verify,omitempty"`

	// Reality 配置
	PublicKey string `json:"publicKey,omitempty"`
	ShortID   string `json:"shortId,omitempty"`
	SpiderX   string `json:"spiderX,omitempty"`

	// WireGuard 配置
	SecretKey    string `json:"secretKey,omitempty"`
	PreSharedKey string `json:"preSharedKey,omitempty"`
	LocalAddress string `json:"localAddress,omitempty"`
	Reserved     string `json:"reserved,omitempty"`
	MTU          int    `json:"mtu,omitempty"`

	// Hysteria2 配置
	ObfsPassword        string `json:"obfsPassword,omitempty"`
	PortHopping         string `json:"portHopping,omitempty"`
	PortHoppingInterval string `json:"portHoppingInterval,omitempty"`
	PinSHA256           string `json:"pinSHA256,omitempty"`
	BandwidthDown       string `json:"bandwidthDown,omitempty"`
	BandwidthUp         string `json:"bandwidthUp,omitempty"`

	// Socks 配置
	RemoteDNS bool `json:"remoteDNS,omitempty"`

	// 链式代理配置
	ViaVpcID int `json:"viaVpcId,omitempty"`

	// SSTP 配置
	CACert string `json:"caCert,omitempty"`
}

// UpdateVpcConfig 更新VPC配置（编辑节点）。remarks 为空则不下发该字段；
// profile 按文档为必填对象，nil 视为参数错误。
func (c *Client) UpdateVpcConfig(vpcID int, remarks string, profile *VpcProfile) error {
	if profile == nil {
		return fmt.Errorf("profile 不能为空")
	}
	payload := map[string]any{
		"vpcID":   vpcID,
		"profile": profile,
	}
	if remarks != "" {
		payload["remarks"] = remarks
	}
	body, err := c.putJSON("/mytVpc", payload)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// DeleteVpc 删除VPC网络
func (c *Client) DeleteVpc(vpcID int) error {
	body, err := c.deleteWithQuery(fmt.Sprintf("/mytVpc?vpcID=%d", vpcID))
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}
