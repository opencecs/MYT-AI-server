package payment

import (
	"encoding/json"
	"fmt"
	"log"
)

// 订单状态（get_order_list state 字段，云端为字符串数字如 "0"）：
// 0=待支付(10min超时→4) 1=失败 2=成功 3=取消支付 4=支付超时
const (
	OrderStatePending  = 0
	OrderStateFailed   = 1
	OrderStateSuccess  = 2
	OrderStateCanceled = 3
	OrderStateTimeout  = 4
)

// OrderItem 订单列表条目（get_order_list 成功响应 data.data[] 元素）。
// 云端字段实测全部为字符串（state="0"、ctime="2026-11-20 09:50:17"、paytype="105"），
// 这里统一 string 透传，格式化交给前端。
type OrderItem struct {
	ID      string `json:"id"`      // 主单号（YKDJ...）
	Oid     string `json:"oid"`     // 子单号
	State   string `json:"state"`   // 状态码字符串："0"待支付 "1"失败 "2"成功 "3"取消 "4"超时
	Ctime   string `json:"ctime"`   // 下单时间，云端日期字符串 "YYYY-MM-DD HH:mm:ss"
	Price   string `json:"price"`   // 金额（元）
	Rabbet  string `json:"rabbet"`  // 槽位标识原始 JSON 字符串，用 ParseRabbetJSON 解析
	PayType string `json:"paytype"` // 支付渠道码（如 "105"），前端映射显示
}

// OrderPage 订单列表分页结果
type OrderPage struct {
	Items   []OrderItem `json:"items"`
	AllNums int         `json:"all_nums"` // 云端总条数
}

// OrderDetail 订单详情（get_order_detail data 成功时为对象）
type OrderDetail struct {
	ID      string `json:"id"`
	Oid     string `json:"oid"`
	Pinfo   string `json:"pinfo"`   // 支付信息
	PayType string `json:"paytype"` // 支付渠道码（如 "105"）
	Rabbet  string `json:"rabbet"`  // 槽位标识原始 JSON 字符串，用 ParseRabbetJSON 解析
	Price   string `json:"price"`
	State   string `json:"state"`
	Ctime   string `json:"ctime"` // 下单时间，云端日期字符串
}

// ParseRabbetJSON 解析 rabbet 字段：云端为 JSON 字符串，可能是数组或对象。
// 数组直接用；对象（{"设备ID":["坑位1",...]}）展平为各值拼接的槽位列表。
// 解析失败返回空数组，不报错。
func ParseRabbetJSON(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var arr []string
	if json.Unmarshal([]byte(raw), &arr) == nil {
		return arr
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &obj) == nil {
		var out []string
		for _, v := range obj {
			var slots []string
			if json.Unmarshal(v, &slots) == nil {
				out = append(out, slots...)
			}
		}
		return out
	}
	// 非 JSON：按原样返回单元素
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil && s != "" {
		return []string{s}
	}
	return []string{}
}

// isJSONArray 判断原始 JSON 是否为数组
func isJSONArray(raw json.RawMessage) bool {
	return len(raw) > 0 && raw[0] == '['
}

// ListOrders 查询订单列表（get_order_list，分页）。
// 实测契约：成功时 data 为对象 {all_nums, data:[...]}；失败/无数据时 data 为 []。
func (s *Service) ListOrders(page, pageSize int, token string) (*OrderPage, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	data := map[string]string{
		"page":      fmt.Sprintf("%d", page),
		"page_size": fmt.Sprintf("%d", pageSize),
		"token":     token,
	}

	body, err := s.postAPI("get_order_list", data)
	if err != nil {
		log.Printf("[payment] ListOrders 请求失败: err=%v", err)
		return nil, err
	}

	var apiResp struct {
		Code any             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("解析订单列表响应失败: %w", err)
	}

	// 先做业务码校验：失败响应 data 为 []，业务错误优先于解析
	if err := checkResponse(apiResp.Code, body); err != nil {
		return nil, err
	}

	// data 为数组：失败/无数据的兜底形态，业务码已通过则视为无订单
	if isJSONArray(apiResp.Data) {
		log.Printf("[payment] ListOrders: page=%d data为空数组，视为无订单", page)
		return &OrderPage{Items: []OrderItem{}, AllNums: 0}, nil
	}

	var payload struct {
		AllNums int         `json:"all_nums"`
		List    []OrderItem `json:"data"`
	}
	if err := json.Unmarshal(apiResp.Data, &payload); err != nil {
		return nil, fmt.Errorf("解析订单列表数据失败: %w", err)
	}

	log.Printf("[payment] ListOrders: page=%d pageSize=%d got=%d all_nums=%d", page, pageSize, len(payload.List), payload.AllNums)
	return &OrderPage{Items: payload.List, AllNums: payload.AllNums}, nil
}

// GetOrderDetail 查询订单详情（get_order_detail，type=1）。
// 实测契约：成功时 data 为对象；失败时 data 为 []（订单不存在或已过期）。
func (s *Service) GetOrderDetail(oid string, token string) (*OrderDetail, error) {
	if oid == "" {
		return nil, fmt.Errorf("订单号不能为空")
	}
	data := map[string]string{
		"oid":   oid,
		"type":  "1",
		"token": token,
	}

	body, err := s.postAPI("get_order_detail", data)
	if err != nil {
		log.Printf("[payment] GetOrderDetail 请求失败: oid=%s err=%v", oid, err)
		return nil, err
	}

	var apiResp struct {
		Code any             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &apiResp); err != nil {
		return nil, fmt.Errorf("解析订单详情响应失败: %w", err)
	}

	// 先做业务码校验：失败响应 data 为 []，业务错误优先于解析
	if err := checkResponse(apiResp.Code, body); err != nil {
		return nil, err
	}

	// data 为数组：订单不存在或已过期
	if isJSONArray(apiResp.Data) {
		log.Printf("[payment] GetOrderDetail: oid=%s data为空数组（订单不存在或已过期）", oid)
		return nil, fmt.Errorf("订单不存在或已过期")
	}

	var d OrderDetail
	if err := json.Unmarshal(apiResp.Data, &d); err != nil {
		return nil, fmt.Errorf("解析订单详情数据失败: %w", err)
	}

	log.Printf("[payment] GetOrderDetail: oid=%s state=%s paytype=%s", d.ID, d.State, d.PayType)
	return &d, nil
}
