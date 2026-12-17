package util

import "log"

// 运行时日志级别门槛（设置页 LogLevel 驱动，见 AppService.SetLogLevel）。
//
// 与编译期 DebugEnabled（loglevel_debug.go/loglevel_prod.go）叠加生效：
// Debugf 需要 DebugEnabled（编译期，production 恒 false）且运行时级别未设为
// error 才输出。
//
// 局限（如实说明）：production 构建编译期已静默 Debugf，因此运行时级别实际只
// 影响 dev 构建的 Debugf 输出；log.Printf 的 Info 层不过滤（改全部服务包的
// Info 日志不现实，且 Info 是默认行为）。设置语义：默认 info = 现行为不变；
// debug = dev 构建显式开启（与默认等效）；error = 静默 Debugf。
var runtimeLevel = "info"

// SetRuntimeLevel 设置运行时日志级别（info/debug/error，设置页保存时调用）。
func SetRuntimeLevel(level string) {
	switch level {
	case "info", "debug", "error":
		runtimeLevel = level
	default:
		runtimeLevel = "info"
	}
}

// Debugf 仅在开发模式下输出日志，生产构建中静默；运行时级别为 error 时静默
//（设置页 LogLevel=error，见 SetRuntimeLevel）。
func Debugf(format string, args ...any) {
	if DebugEnabled && runtimeLevel != "error" {
		log.Printf(format, args...)
	}
}
