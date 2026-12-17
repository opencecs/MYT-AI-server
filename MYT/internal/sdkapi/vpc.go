package sdkapi

import (
	"encoding/json"
	"fmt"
	"net/url"
)

type VpcNode struct {
	ID       int    `json:"id"`
	Protocol string `json:"protocol"`
	Remarks  string `json:"remarks"`
	Profile  string `json:"profile"`
}

type VpcListWrapper struct {
	List []VpcNode `json:"list"`
}

type VpcGroup struct {
	ID    int            `json:"id"`
	Alias string         `json:"alias"`
	URL   string         `json:"url"`
	Type  int            `json:"type"`
	Vpcs  VpcListWrapper `json:"vpcs"`
}

type VpcNodeRule struct {
	ID             int      `json:"id"`
	ContainerID    string   `json:"containerID"`
	ContainerIP    string   `json:"containerIP"`
	ContainerName  string   `json:"containerName"`
	ContainerState string   `json:"containerState"`
	Status         int      `json:"status"`
	GroupName      string   `json:"groupName"`
	VpcRemarks     string   `json:"vpcRemarks"`
	WhiteListDns   []string `json:"whiteListDns"`
	// Enabled 绑定开关（新固件返回）：true-启用（流量走该节点），false-停用（绑定保留，流量直连）。
	// 指针类型：老固件不返回该字段时为 nil，调用方按启用（现状语义）处理。
	Enabled *bool `json:"enabled,omitempty"`
	// IndexNum 云机坑位号、ProxyMode 代理模式（设备端新字段，纯增量；老固件缺省为零值）。
	IndexNum   int    `json:"indexNum,omitempty"`
	ProxyMode  string `json:"proxyMode,omitempty"`
}

type DomainFilter struct {
	Domains []string `json:"domains"`
}

type DomainDirect struct {
	Domains []string `json:"domains"`
}

// ListVpcGroups 拉取设备 VPC 分组列表。
func (c *Client) ListVpcGroups() ([]VpcGroup, error) {
	body, err := c.get("/mytVpc/group")
	if err != nil {
		return nil, err
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return nil, err
	}
	var list []VpcGroup
	if err := parseListData(resp.Data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// CreateVpcGroupRequest 创建VPC分组请求
type CreateVpcGroupRequest struct {
	Alias        string   `json:"alias"`
	URL          string   `json:"url"`
	Source       int      `json:"source"`
	Addresses    []string `json:"addresses"`
	ViaVpcIds    []int    `json:"viaVpcIds,omitempty"`
	ViaAddresses []string `json:"viaAddresses,omitempty"`
}

// CreateVpcGroup 在设备上创建 VPC 分组。
func (c *Client) CreateVpcGroup(req CreateVpcGroupRequest) error {
	body, err := c.postJSON("/mytVpc/group", req)
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// DeleteVpcGroup 删除设备 VPC 分组。
func (c *Client) DeleteVpcGroup(id int) error {
	body, err := c.deleteWithQuery(fmt.Sprintf("/mytVpc/group?id=%d", id))
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// UpdateVpcGroup 更新 VPC 分组配置。
func (c *Client) UpdateVpcGroup(id int) error {
	body, err := c.postJSON("/mytVpc/group/update", map[string]int{"id": id})
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// UpdateVpcGroupAlias 更新 VPC 分组别名。
func (c *Client) UpdateVpcGroupAlias(id int, newAlias string) error {
	body, err := c.postJSON("/mytVpc/group/alias", map[string]any{
		"id":       id,
		"newAlias": newAlias,
	})
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// GetContainerRules 拉取容器网络规则。
func (c *Client) GetContainerRules() ([]VpcNodeRule, error) {
	body, err := c.get("/mytVpc/containerRule")
	if err != nil {
		return nil, err
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return nil, err
	}
	var list []VpcNodeRule
	if err := parseListData(resp.Data, &list); err != nil {
		return nil, err
	}
	return list, nil
}

// AddVpcRule 添加单条 VPC 规则。
func (c *Client) AddVpcRule(name string, vpcID int) error {
	body, err := c.postJSON("/mytVpc/addRule", map[string]any{
		"name":  name,
		"vpcID": vpcID,
	})
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// DeleteVpcRule 删除单条 VPC 规则。
func (c *Client) DeleteVpcRule(name string) error {
	body, err := c.postJSON("/mytVpc/delRule", map[string]string{"name": name})
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// GetDomainFilters 拉取容器域名过滤配置。
func (c *Client) GetDomainFilters(containerID string) (*DomainFilter, error) {
	path := "/mytVpc/domainFilter"
	if containerID != "" {
		path = fmt.Sprintf("/mytVpc/domainFilter?containerID=%s", url.QueryEscape(containerID))
	}
	body, err := c.get(path)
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
	var df DomainFilter
	if err := json.Unmarshal(resp.Data, &df); err != nil {
		return nil, nil
	}
	return &df, nil
}

// SetDomainFilter 设置容器域名过滤（白名单）。
func (c *Client) SetDomainFilter(containerID string, domains []string) error {
	body, err := c.postJSON("/mytVpc/domainFilter", map[string]any{
		"containerID": containerID,
		"domains":     domains,
	})
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// ClearDomainFilter 清空容器域名过滤。
func (c *Client) ClearDomainFilter(containerID string) error {
	body, err := c.deleteWithQuery(fmt.Sprintf("/mytVpc/domainFilter?containerID=%s", url.QueryEscape(containerID)))
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// GetDomainDirects 拉取容器域名直连配置。
func (c *Client) GetDomainDirects(containerID string) (*DomainDirect, error) {
	path := "/mytVpc/domainDirect"
	if containerID != "" {
		path = fmt.Sprintf("/mytVpc/domainDirect?containerID=%s", url.QueryEscape(containerID))
	}
	body, err := c.get(path)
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
	var dd DomainDirect
	if err := json.Unmarshal(resp.Data, &dd); err != nil {
		return nil, nil
	}
	return &dd, nil
}

// SetDomainDirect 设置容器域名直连。
func (c *Client) SetDomainDirect(containerID string, domains []string) error {
	body, err := c.postJSON("/mytVpc/domainDirect", map[string]any{
		"containerID": containerID,
		"domains":     domains,
	})
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// ClearDomainDirect 清空容器域名直连。
func (c *Client) ClearDomainDirect(containerID string) error {
	body, err := c.deleteWithQuery(fmt.Sprintf("/mytVpc/domainDirect?containerID=%s", url.QueryEscape(containerID)))
	if err != nil {
		return err
	}
	return c.parseMutationResponse(body)
}

// VpcTestResult 测速结果
type VpcTestResult struct {
	Latency string `json:"latency"`
	Msg     string `json:"msg"`
}

// TestVpcLatency 测试指定地址的 VPC 延迟。
func (c *Client) TestVpcLatency(address string) (*VpcTestResult, error) {
	body, err := c.get(fmt.Sprintf("/mytVpc/test?address=%s", url.QueryEscape(address)))
	if err != nil {
		return nil, err
	}
	resp, err := parseAPIResponse(body)
	if err != nil {
		return nil, err
	}
	var result VpcTestResult
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
