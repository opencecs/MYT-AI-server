package consts

// Agent 网关（MYT Agent 云端，鉴权/WS/REST，前端双 WS 直连）。
//
// 2026-12-09 域名化 + https 化：裸 IP 改为 agent.opencecs.com（即原 119.96.73.226）。
// 用 443 默认端口的 https——80 端口被 nginx 301 到 https，Go http.Client 跟随 301
// 会把 POST 改写成 GET 丢失 body；443 直连无此问题（证书合法已实测）。WS 推导点
// （mytagent_service.go buildConnInfo / mytagent_service_proxy.go AsrRecognize）
// 按基址 scheme 推导 ws/wss。
const AgentGatewayURL = "https://agent.opencecs.com"

// CloudMytosAPI 云端 MYTOS API（public 模式 B 端直连，容器/模拟器透传）。
//
// 对齐 PublicGatewayURL 与 myt-cloud 网关地址（http://119.96.73.226:8892）：
// 原 :8081 直连已不可达；https://ivi.opencecs.com (443 nginx) 实测返回
// Basic realm="Please Login" + code:61，暂统一走 :8892 直连。
const CloudMytosAPI = "http://119.96.73.226:8892"
