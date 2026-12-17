package maintenance

// teboxsdk_composeflex.go — compose 列表字段的形态兼容层。
//
// 发布站 compose 的 environment/devices/volumes 存在 YAML 规范允许的两种形态：
//   - list 形态（- KEY=VALUE / - /dev/kvm）
//   - map 形态（KEY: VALUE，environment 最常见；volumes 还可以是
//     compose 长语法 key: {source, destination, read_only, bind: {...}}）
//
// 现网（release.opencecs.com qemu 基座）environment 就是 map 形态。此前
// composeService 定义为 []string，strict 解析对 map 形态直接报
// "mapping was used where sequence is expected"——单测样例是手写 list 所以
// 全绿、上设备即挂。
//
// 本文件提供 flexStringList：goccy/go-yaml 的 NodeUnmarshaler（接口签名
// UnmarshalYAML(ast.Node) error，vendor v1.19.2 实际接口，非 yaml.v3 的
// *yaml.Node），三种 YAML 形态统一归一为 []string，供现有
// expandListVars/shellSafeValue/-e/-v 管线零改动复用。
//
// 标量取值策略（fail-closed 前提下尽量保真）：一律取 GetToken().Value
// （词法原文，非 nodeToValue 的 Go 类型化值）——quoted（"0"）、非 string
// 标量（0/yes/3.5）都原样保留文本，避免 int/bool 断言失败或 strconv 再转
// 带来的语义偏差；shellSafeValue 在管线后段兜底拒绝危险字符。
// TagNode/AnchorNode 透传到内层节点取值（!!str 0 → "0"，&a x 后 *a 别名
// 由 goccy 解析阶段 resolve 为内联节点，无需额外处理）。

import (
	"fmt"

	"github.com/goccy/go-yaml/ast"
)

// flexStringList 兼容 list / map / null 三种 YAML 形态的字符串列表。
//
//   - SequenceNode：每项取词法原文（list 形态）
//   - MappingNode：每项归一为 "key=value"（environment map 形态；volumes
//     长语法由 flexVolumeList 单独处理，不落此处）
//   - NullNode（environment: / environment: null）：空列表
//   - 其余节点类型：报错（fail-closed，不猜语义）
type flexStringList []string

// UnmarshalYAML goccy/go-yaml NodeUnmarshaler 接口实现。
func (f *flexStringList) UnmarshalYAML(node ast.Node) error {
	switch n := node.(type) {
	case *ast.NullNode:
		*f = nil
		return nil
	case *ast.SequenceNode:
		out := make([]string, 0, len(n.Values))
		for iter := n.ArrayRange(); iter.Next(); {
			out = append(out, flexScalarValue(iter.Value()))
		}
		*f = out
		return nil
	case *ast.MappingNode:
		out := make([]string, 0, len(n.Values))
		for iter := n.MapRange(); iter.Next(); {
			kv := iter.KeyValue()
			out = append(out, flexScalarValue(kv.Key)+"="+flexScalarValue(kv.Value))
		}
		*f = out
		return nil
	}
	return fmt.Errorf("发布站 compose 列表字段形态不支持（仅支持 list/map/空）: %s", node.Type())
}

// flexVolumeList volumes 字段形态兼容：在 flexStringList 基础上额外支持
// compose 长语法 map（key 为挂载点路径，value 为 {source, destination,
// read_only, bind: {create_host_path}} 等），按规范归一为 docker -v 短语法
// "source:container_path[:ro]"：
//
//   - value 含 source → source 取该值（长语法 source 可以是宿主路径或
//     具名 volume，与 -v 首段同义）
//   - value 无 source → 具名/匿名 volume 长语法，按 docker compose 语义
//     以 key 作为 volume 名（-v name:container_path）
//   - read_only: true → 追加 ":ro"
//   - bind.create_host_path 仅控制宿主目录自动创建，短语法无对应项，
//     行为由 docker 自身决定，不转换、不报错
//   - 其余未知键（如 tmpfs 的 size、device 的模式）短语法无法表达 →
//     报错（fail-closed：静默丢配置会改变容器行为）
type flexVolumeList []string

// UnmarshalYAML goccy/go-yaml NodeUnmarshaler 接口实现。
func (f *flexVolumeList) UnmarshalYAML(node ast.Node) error {
	switch n := node.(type) {
	case *ast.NullNode:
		*f = nil
		return nil
	case *ast.SequenceNode:
		out := make([]string, 0, len(n.Values))
		for iter := n.ArrayRange(); iter.Next(); {
			out = append(out, flexScalarValue(iter.Value()))
		}
		*f = out
		return nil
	case *ast.MappingNode:
		out := make([]string, 0, len(n.Values))
		for iter := n.MapRange(); iter.Next(); {
			kv := iter.KeyValue()
			item, err := flexVolumeLongSyntax(flexScalarValue(kv.Key), kv.Value)
			if err != nil {
				return err
			}
			out = append(out, item)
		}
		*f = out
		return nil
	}
	return fmt.Errorf("发布站 compose 的 volumes 字段形态不支持（仅支持 list/map/空）: %s", node.Type())
}

// flexVolumeLongSyntax compose 长语法单个 volume 项 → docker -v 短语法串。
// path 为 key（容器内挂载点），spec 为 value 节点。
func flexVolumeLongSyntax(path string, spec ast.Node) (string, error) {
	// value 是标量：按 "key: value" 即 挂载点:source 处理——docker -v 顺序
	// 是 source:container_path，key 是容器内挂载点、value 是宿主路径，
	// 归一时把两者对调（docker compose 对 map value 为标量的行为未定义，
	// 这里按 docker -v 语义归一，后续 shellSafeValue 兜底）。
	if m, ok := spec.(*ast.MappingNode); ok {
		return flexVolumeFromSpecMap(path, m)
	}
	return flexScalarValue(spec) + ":" + path, nil
}

// flexVolumeFromSpecMap 从长语法 spec map 提取短语法三段。
func flexVolumeFromSpecMap(path string, m *ast.MappingNode) (string, error) {
	var (
		source   string
		readOnly bool
		unknown  []string
	)
	for iter := m.MapRange(); iter.Next(); {
		kv := iter.KeyValue()
		switch flexScalarValue(kv.Key) {
		case "source":
			source = flexScalarValue(kv.Value)
		case "read_only":
			readOnly = flexScalarValue(kv.Value) == "true"
		case "destination", "target":
			// 短语法第二段固定取 key（挂载点），spec 内声明同值冗余，忽略
		case "bind":
			// bind.create_host_path 仅控制宿主目录自动创建，短语法无对应项
		case "type":
			// volume/bind/tmpfs 类型标记：bind/volume 均由 -v 表达；tmpfs 见下
			if t := flexScalarValue(kv.Value); t == "tmpfs" {
				unknown = append(unknown, "tmpfs")
			}
		default:
			unknown = append(unknown, flexScalarValue(kv.Key))
		}
	}
	if len(unknown) > 0 {
		return "", fmt.Errorf("发布站 compose 的 volumes 长语法包含短语法无法表达的字段: %v（挂载点 %s）", unknown, path)
	}
	volumeName := source
	if volumeName == "" {
		// 无 source 的具名/匿名 volume：按 compose 语义以 key 为 volume 名
		volumeName = path
	}
	item := volumeName + ":" + path
	if readOnly {
		item += ":ro"
	}
	return item, nil
}

// flexScalarValue 标量节点的词法原文。Tag/Anchor/Literal 透传到内层取值：
//   - TagNode（!!str 0）→ 内层标量 "0"
//   - AnchorNode（&a x）→ 内层标量 x
//   - LiteralNode（| 块标量）→ 内层 StringNode（token.Value 已按 YAML 规范
//     去掉缩进前缀与首换行）
//   - ImplicitNull（FOO: 空值）→ ""（与 list 管线 "TEBOX_HOME=" 同型）
//   - 显式 null → "null"（词法原文，不猜语义，交由后段管线处理）
func flexScalarValue(node ast.Node) string {
	switch n := node.(type) {
	case *ast.TagNode:
		return flexScalarValue(n.Value)
	case *ast.AnchorNode:
		return flexScalarValue(n.Value)
	case *ast.LiteralNode:
		return n.Value.GetToken().Value
	}
	return node.GetToken().Value
}
