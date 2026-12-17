package mytagent

// 跨域消费口（接口注入，避免 mytagent 反向依赖 payment 域）。
// SetPaymentService 字段预留未使用（账号密码来源走 config.Manager），
// 接口留空以便未来扩展。
type PaymentSource interface{}
