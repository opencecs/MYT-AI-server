package consts

// PublicGatewayURL 公网网关（B 端设备列表/SDK 透传/mobile 端口，不走 CDN）。
//
// 对齐 myt-cloud 网关地址（http://119.96.73.226:8892）：
// 实测 https://ivi.opencecs.com (119.96.73.226:443 nginx) 会返回 302 /admin 及
// Basic realm="Please Login" + {"code":61,"message":"Authentication Failed"}，
// 待 443 侧转发确认恢复后再切回域名。
//
// 兼容引用：internal/cloudapi.GatewayURL 为同名别名（对外符号保持不变）。
const PublicGatewayURL = "http://119.96.73.226:8892"
