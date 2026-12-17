package consts

// 错误码约定（前后端联动）：
//
// 对「前端需要机器识别」的错误，错误消息以稳定码 token 前缀开头，格式
// `[CODE] 中文描述`——中英文环境下 [CODE] 部分不变，前端按 includes('[CODE]') 匹配
// （见前端 useAuth.ts 的 isLoginRequiredError）。码是消息前缀而非结构化字段，
// 因为 Wails 服务错误经 error.Error() 字符串透传。
//
// 现有码清单：
//   - [NOT_LOGGED_IN]  登录态相关（未登录/token 失效/凭证缺失）。sentinel：
//     internal/auth.ErrNotLoggedIn、services/paymentauth.ErrNotLoggedIn。

// ErrCodeNotLoggedIn 登录态错误码 token。
const ErrCodeNotLoggedIn = "[NOT_LOGGED_IN]"
