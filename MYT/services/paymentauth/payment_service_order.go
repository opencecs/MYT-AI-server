package paymentauth

import "github.com/moyunteng/myt/internal/account/payment"

// --- 订单与积分 ---

// CreateOrder 创建套餐订单。
func (s *PaymentServiceWrapper) CreateOrder(rabbet, packageID, money, payType string) (*payment.OrderResult, error) {
	var result *payment.OrderResult
	err := s.withRetry(func(token string) error {
		r, e := s.service.CreateOrder(rabbet, packageID, money, payType, token)
		if e != nil {
			return e
		}
		result = r
		return nil
	})
	return result, err
}

// QueryOrderStatus 查询订单支付状态。
func (s *PaymentServiceWrapper) QueryOrderStatus(orderID string) (*payment.OrderStatus, error) {
	var result *payment.OrderStatus
	err := s.withRetry(func(token string) error {
		r, e := s.service.QueryOrderStatus(orderID, token)
		if e != nil {
			return e
		}
		result = r
		return nil
	})
	return result, err
}

// GetUserAtt 查询用户属性。
func (s *PaymentServiceWrapper) GetUserAtt() (float64, error) {
	token, err := s.ensureToken()
	if err != nil {
		return 0, err
	}
	att, err := s.service.GetUserAtt(token)
	if err != nil {
		return 0, err
	}
	return att.FloatScore(), nil
}

// ScoreExchangeTermTime 积分兑换套餐时长。
func (s *PaymentServiceWrapper) ScoreExchangeTermTime(rabbet, packageID, money string) error {
	token, err := s.ensureToken()
	if err != nil {
		return err
	}
	return s.service.ScoreExchangeTermTime(payment.ScoreExchangeRequest{
		Rabbet:  rabbet,
		Package: packageID,
		Money:   money,
		PayType: "score",
		Token:   token,
	})
}

// ListOrders 订单列表（get_order_list 分页）。
func (s *PaymentServiceWrapper) ListOrders(page, pageSize int) (*payment.OrderPage, error) {
	var result *payment.OrderPage
	err := s.withRetry(func(token string) error {
		r, e := s.service.ListOrders(page, pageSize, token)
		if e != nil {
			return e
		}
		result = r
		return nil
	})
	return result, err
}

// GetOrderDetail 订单详情（get_order_detail）。
func (s *PaymentServiceWrapper) GetOrderDetail(oid string) (*payment.OrderDetail, error) {
	var result *payment.OrderDetail
	err := s.withRetry(func(token string) error {
		r, e := s.service.GetOrderDetail(oid, token)
		if e != nil {
			return e
		}
		result = r
		return nil
	})
	return result, err
}
