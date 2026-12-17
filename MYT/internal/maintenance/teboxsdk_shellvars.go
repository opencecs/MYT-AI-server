package maintenance

import "strings"

// teboxsdk_shellvars.go — compose 值的 ${VAR:-default} 变量展开。
//
// 发布站 compose 的 environment/volumes/ports 值可含 ${VAR:-def} / ${VAR} /
// $VAR 模板变量。设备端 shell 环境为空，未定义变量取 default（${VAR:-} 取
// 空）；展开在前、shell 字符校验在后——${VAR:-def} 里的 $ 是模板语法而非注入，
// 展开后残留的 $ 等元字符交由 shellSafeValue 拒绝（fail-closed）。
//
// 自 composeconvert 拆出：本组函数自包含（仅依赖 strings），与转换主流程
// 解耦，便于独立测试。
// expandListVars 对列表项做 ${VAR:-default} / ${VAR} / $VAR 变量展开。
func expandListVars(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = expandShellVars(v)
	}
	return out
}

// expandShellVars ${VAR:-default} 形态变量展开（设备端 shell 环境为空，未定义
// 变量取 default / 空串）。支持 ${VAR:-def} / ${VAR} / $VAR 三形态；不认识的
// 表达式原样保留，交给后续字符校验拒绝（fail-closed，不猜语义）。
func expandShellVars(s string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c != '$' {
			b.WriteByte(c)
			i++
			continue
		}
		if i+1 >= len(s) {
			// 尾部孤立 $：原样保留（会被字符校验拒绝）
			b.WriteByte(c)
			break
		}
		if s[i+1] == '{' {
			end := strings.IndexByte(s[i:], '}')
			if end < 0 {
				// 未闭合 ${：原样保留（会被字符校验拒绝）
				b.WriteByte(c)
				i++
				continue
			}
			expr := s[i+2 : i+end]
			if j := strings.Index(expr, ":-"); j >= 0 {
				// ${VAR:-def}：设备端 shell 环境为空 → 取 default 段。
				// default 段可再含 $VAR/`${VAR:-...}`（如 ${A:-$D}），递归展开；
				// 每层递归必然消费掉 "${…}" 外壳，字符串单调变短，不会死循环。
				b.WriteString(expandShellVars(expr[j+2:]))
			} else if isVarName(expr) {
				// ${VAR}：设备端 shell 环境为空 → 空串
			} else {
				b.WriteString(s[i : i+end+1]) // 不支持的表达式，原样保留
			}
			i += end + 1
			continue
		}
		// $VAR 形态：取最长的合法变量名
		j := i + 1
		for j < len(s) && isVarChar(s[j]) {
			j++
		}
		if j == i+1 {
			b.WriteByte(c) // $ 后非变量字符：原样保留（会被字符校验拒绝）
			i++
		}
		// $VAR：设备端 shell 环境为空 → 空串（无 default 形态）
		i = j
	}
	return b.String()
}

// isVarName 变量名合法性（字母/数字/下划线，首字符非数字——与 shell 约定一致）。
func isVarName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if i == 0 && s[i] >= '0' && s[i] <= '9' {
			return false
		}
		if !isVarChar(s[i]) {
			return false
		}
	}
	return true
}

// isVarChar 变量名字符集（[A-Za-z0-9_]）。
func isVarChar(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
