package maintenance

import (
	"strings"
	"testing"
)

// 现网 YAML 样例（release.opencecs.com /api/v1/hosts/qemu/compose?raw=1 原文
// 抓取，2026-11）：environment 为 map 形态（5 个 TEBOX_* 变量）、devices 7 项、
// volumes 为 list 形态且含 ${TEBOX_BIN:-...} 变量展开。此前样例是手写 list
// 形态 environment，strict 解析对现网 map 形态直接报
// "mapping was used where sequence is expected"——单测全绿、上设备即挂。
const sampleTeboxCompose = `
services:
  tebox:
    image: registry.cn-guangzhou.aliyuncs.com/mytos/dobox:tebox_v1.0.0
    container_name: tebox
    platform: linux/arm64
    restart: unless-stopped
    network_mode: host
    devices:
      - /dev/kvm
      - /dev/mali0
      - /dev/dri
      - /dev/dma_heap/system
      - /dev/dma_heap/system-uncached
      - /dev/video0
      - /dev/video1
    environment:
      TEBOX_MALI: "0"
      TEBOX_GRPC_ADDR: "0.0.0.0:50051"
      TEBOX_CAST_ADDR: "0.0.0.0:9901"
      TEBOX_AUDIO_ADDR: "0.0.0.0:9904"
      TEBOX_CONTROL_ADDR: "0.0.0.0:9905"
    volumes:
      - ${TEBOX_DATA:-/mmc/tebox/tebox}:/data
      - ${TEBOX_BIN:-/mmc/tebox/bin}:/opt/tebox/override:ro
      - ${TEBOX_USER_IMAGES:-/mmc/tebox/user-images}:/mmc/tebox/user-images:ro
      - ${TEBOX_INSTANCES:-/mmc/tebox/instances}:/mmc/tebox/instances
`

func TestConvertTeboxComposeToRun_Sample(t *testing.T) {
	args, composeImage, err := convertTeboxComposeToRun(sampleTeboxCompose)
	if err != nil {
		t.Fatalf("现网样例转换失败: %v", err)
	}
	wantImage := "registry.cn-guangzhou.aliyuncs.com/mytos/dobox:tebox_v1.0.0"
	if composeImage != wantImage {
		t.Errorf("composeImage = %q, want %q", composeImage, wantImage)
	}
	joined := strings.Join(args, " ")
	// 逐参数断言（顺序即生成顺序；map 形态 environment 保序产出 K=V，
	// 非词法原文 "0" 经 GetToken().Value 取值与 list 形态等价；参数顺序
	// 沿用转换器既有顺序：-e 先于 --device）。
	// --device 对仍在参数序列中；拆分到设备端存在性循环发生在
	// buildTeboxRunScript（下方脚本断言）。
	wantFull := strings.Join([]string{
		"--platform", "linux/arm64",
		"--restart", "unless-stopped",
		"--network", "host",
		"-e", "TEBOX_MALI=0",
		"-e", "TEBOX_GRPC_ADDR=0.0.0.0:50051",
		"-e", "TEBOX_CAST_ADDR=0.0.0.0:9901",
		"-e", "TEBOX_AUDIO_ADDR=0.0.0.0:9904",
		"-e", "TEBOX_CONTROL_ADDR=0.0.0.0:9905",
		"--device", "/dev/kvm",
		"--device", "/dev/mali0",
		"--device", "/dev/dri",
		"--device", "/dev/dma_heap/system",
		"--device", "/dev/dma_heap/system-uncached",
		"--device", "/dev/video0",
		"--device", "/dev/video1",
		"-v", "/mmc/tebox/tebox:/data",
		"-v", "/mmc/tebox/bin:/opt/tebox/override:ro",
		"-v", "/mmc/tebox/user-images:/mmc/tebox/user-images:ro",
		"-v", "/mmc/tebox/instances:/mmc/tebox/instances",
	}, " ")
	if joined != wantFull {
		t.Errorf("run 参数不符:\n got: %s\nwant: %s", joined, wantFull)
	}
	for _, d := range []string{"/dev/kvm", "/dev/mali0", "/dev/dri", "/dev/dma_heap/system", "/dev/dma_heap/system-uncached", "/dev/video0", "/dev/video1"} {
		if !containsPair(args, "--device", d) {
			t.Errorf("devices 应保留 --device %s 对", d)
		}
	}

	// 转换 run 脚本：设备项从参数序列拆出，出现在设备端存在性循环的 for 列表
	// 中（缺失项由设备端 [ -e ] 跳过并告警，而非 docker run 直接失败）。
	script := buildTeboxRunScript(args, wantImage)
	for _, d := range []string{"/dev/kvm", "/dev/mali0", "/dev/dri", "/dev/dma_heap/system", "/dev/dma_heap/system-uncached", "/dev/video0", "/dev/video1"} {
		if !strings.Contains(script, "'"+d+"'") {
			t.Errorf("脚本设备循环应包含 %s，脚本:\n%s", d, script)
		}
	}
	for _, frag := range []string{
		"DEV_ARGS=()",
		"for d in",
		"if [ -e \"${d%%:*}\" ]; then",
		"DEV_ARGS+=(--device \"$d\")",
		"WARN skip missing device $d",
		"docker run -d --name tebox",
		" \"${DEV_ARGS[@]}\" 'registry.cn-guangzhou.aliyuncs.com/mytos/dobox:tebox_v1.0.0'\n",
	} {
		if !strings.Contains(script, frag) {
			t.Errorf("脚本缺少片段 %q，脚本:\n%s", frag, script)
		}
	}
}

// containsPair 判断 args 中是否存在相邻的 (key, value) 参数对。
func containsPair(args []string, key, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == key && args[i+1] == value {
			return true
		}
	}
	return false
}

// environment 三形态逐项对比：list（原基线行为）与 map 归一结果必须一致。
func TestConvertTeboxComposeToRun_EnvListAndMapForms(t *testing.T) {
	listForm := `
services:
  tebox:
    image: tebox:1.0.0
    environment:
      - TEBOX_MALI=0
      - TEBOX_DATA=${TEBOX_DATA:-/mmc/tebox/data}
      - TEBOX_HOME=${TEBOX_HOME}
`
	mapForm := `
services:
  tebox:
    image: tebox:1.0.0
    environment:
      TEBOX_MALI: "0"
      TEBOX_DATA: ${TEBOX_DATA:-/mmc/tebox/data}
      TEBOX_HOME: ${TEBOX_HOME}
`
	argsList, _, err := convertTeboxComposeToRun(listForm)
	if err != nil {
		t.Fatalf("list 形态转换失败: %v", err)
	}
	argsMap, _, err := convertTeboxComposeToRun(mapForm)
	if err != nil {
		t.Fatalf("map 形态转换失败: %v", err)
	}
	want := strings.Join([]string{
		"-e", "TEBOX_MALI=0",
		"-e", "TEBOX_DATA=/mmc/tebox/data",
		"-e", "TEBOX_HOME=",
	}, " ")
	if got := strings.Join(argsList, " "); got != want {
		t.Errorf("list 形态结果不符:\n got: %s\nwant: %s", got, want)
	}
	if got := strings.Join(argsMap, " "); got != want {
		t.Errorf("map 形态与 list 归一结果不一致:\n got: %s\nwant: %s", got, want)
	}
}

// 非 string 标量值：FOO: 0 / BAR: yes / PI: 3.5 —— 取词法原文不断言 Go 类型。
func TestConvertTeboxComposeToRun_NonStringScalarValues(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    environment:
      FOO: 0
      BAR: yes
      PI: 3.5
      NEG: -1
`
	args, _, err := convertTeboxComposeToRun(yamlText)
	if err != nil {
		t.Fatalf("非 string 标量值转换失败: %v", err)
	}
	want := strings.Join([]string{
		"-e", "FOO=0",
		"-e", "BAR=yes",
		"-e", "PI=3.5",
		"-e", "NEG=-1",
	}, " ")
	if got := strings.Join(args, " "); got != want {
		t.Errorf("非 string 标量结果不符:\n got: %s\nwant: %s", got, want)
	}
}

// 空 environment：冒号后无值（ImplicitNull）与显式 null 均为空列表。
func TestConvertTeboxComposeToRun_EmptyEnvironment(t *testing.T) {
	for name, env := range map[string]string{
		"implicit null": "environment:\n",
		"explicit null": "environment: null\n",
	} {
		yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    ` + env
		args, _, err := convertTeboxComposeToRun(yamlText)
		if err != nil {
			t.Fatalf("%s 转换失败: %v", name, err)
		}
		if got := strings.Join(args, " "); got != "" {
			t.Errorf("%s 应产出空参数列表，got: %s", name, got)
		}
	}
}

// flow 形态（{} / []）：YAML 规范同义写法。
func TestConvertTeboxComposeToRun_FlowForms(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    environment: {FOO: 0, BAR: "x y"}
    devices: [/dev/kvm]
`
	args, _, err := convertTeboxComposeToRun(yamlText)
	if err != nil {
		t.Fatalf("flow 形态转换失败: %v", err)
	}
	want := strings.Join([]string{
		"-e", "FOO=0",
		"-e", "BAR=x y",
		"--device", "/dev/kvm",
	}, " ")
	if got := strings.Join(args, " "); got != want {
		t.Errorf("flow 形态结果不符:\n got: %s\nwant: %s", got, want)
	}
}

// volumes map 形态：compose 长语法归一为 docker -v 短语法。
func TestConvertTeboxComposeToRun_VolumeMapLongSyntax(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    volumes:
      /data/app:
        source: /mmc/tebox/data
        read_only: true
      /data/bind:
        bind:
          create_host_path: true
      /data/short: /mmc/y
`
	args, _, err := convertTeboxComposeToRun(yamlText)
	if err != nil {
		t.Fatalf("volumes 长语法转换失败: %v", err)
	}
	want := strings.Join([]string{
		"-v", "/mmc/tebox/data:/data/app:ro",
		"-v", "/data/bind:/data/bind", // 无 source：按 compose 语义以 key 为 volume 名
		"-v", "/mmc/y:/data/short", // value 为标量：source:挂载点
	}, " ")
	if got := strings.Join(args, " "); got != want {
		t.Errorf("volumes 长语法结果不符:\n got: %s\nwant: %s", got, want)
	}
}

// volumes 长语法含短语法无法表达的字段（tmpfs 等）→ fail-closed 拒绝。
func TestConvertTeboxComposeToRun_VolumeMapUnsupportedField(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    volumes:
      /data/tmp:
        type: tmpfs
        size: 100m
`
	if _, _, err := convertTeboxComposeToRun(yamlText); err == nil {
		t.Fatal("volumes 长语法 tmpfs 应被拒绝（fail-closed）")
	}
}

func TestConvertTeboxComposeToRun_UnsupportedField(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    entrypoint: ["/sbin/init"]
`
	_, _, err := convertTeboxComposeToRun(yamlText)
	if err == nil {
		t.Fatal("未知字段 entrypoint 应被拒绝（fail-closed）")
	}
	if !strings.Contains(err.Error(), "不支持的字段") && !strings.Contains(err.Error(), "解析发布站 compose 失败") {
		t.Errorf("错误信息应指向不支持的字段，got: %v", err)
	}
}

// network_mode: bridge + ports：现网发布站形态（2026-12 抓取），断言 -p
// 映射与 --network 并存，单引号包裹，不进设备端存在性循环。
func TestConvertTeboxComposeToRun_BridgeWithPorts(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    network_mode: bridge
    ports:
      - "9000:9000"
      - "8088:8088"
`
	args, _, err := convertTeboxComposeToRun(yamlText)
	if err != nil {
		t.Fatalf("bridge+ports 转换失败: %v", err)
	}
	want := strings.Join([]string{
		"--network", "bridge",
		"-p", "9000:9000",
		"-p", "8088:8088",
	}, " ")
	if got := strings.Join(args, " "); got != want {
		t.Errorf("bridge+ports 结果不符:\n got: %s\nwant: %s", got, want)
	}
	// 脚本：-p 对在 rest 部分（quoteShellArg 包裹），不进 DEV_ARGS 存在性循环
	script := buildTeboxRunScript(args, "tebox:1.0.0")
	for _, frag := range []string{"'-p' '9000:9000'", "'-p' '8088:8088'", "'--network' 'bridge'"} {
		if !strings.Contains(script, frag) {
			t.Errorf("脚本应包含 %q，脚本:\n%s", frag, script)
		}
	}
	if strings.Contains(script, "DEV_ARGS") {
		t.Errorf("bridge 无 devices 不应有存在性循环:\n%s", script)
	}
}

// ports 非法值 fail-closed 拒绝：裸端口/空串/含空格/缺 container 端。
func TestConvertTeboxComposeToRun_InvalidPortMapping(t *testing.T) {
	cases := []string{
		`"9000"`,         // 裸端口：docker 随机分配宿主端口，基座需固定映射
		`""`,             // 空串
		`"9000: 9000"`,   // 含空格
		`":9000"`,        // 缺 host 端
		`"9000:/tcp"`,    // 缺 container 端
		`"9000:9000/icmp"`, // 非法协议
	}
	for _, p := range cases {
		yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    ports:
      - ` + p + "\n"
		_, _, err := convertTeboxComposeToRun(yamlText)
		if err == nil {
			t.Errorf("ports 非法值 %s 应被拒绝（fail-closed）", p)
			continue
		}
		if !strings.Contains(err.Error(), "ports 值不支持") {
			t.Errorf("ports %s 错误信息应指向 ports 值不支持，got: %v", p, err)
		}
	}
}

func TestConvertTeboxComposeToRun_MultipleServices(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
  sidecar:
    image: busybox
`
	_, _, err := convertTeboxComposeToRun(yamlText)
	if err == nil {
		t.Fatal("多 service 应被拒绝")
	}
	if !strings.Contains(err.Error(), "只支持单 service") {
		t.Errorf("错误信息应说明单 service 限制，got: %v", err)
	}
}

func TestConvertTeboxComposeToRun_TopLevelUnknownField(t *testing.T) {
	yamlText := `
version: "3"
services:
  tebox:
    image: tebox:1.0.0
`
	_, _, err := convertTeboxComposeToRun(yamlText)
	if err == nil {
		t.Fatal("顶层未知字段 version 应被拒绝（fail-closed）")
	}
}

func TestConvertTeboxComposeToRun_InvalidRestart(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    restart: "on-failure:abc"
`
	_, _, err := convertTeboxComposeToRun(yamlText)
	if err == nil {
		t.Fatal("非法 restart 值应被拒绝")
	}
	if !strings.Contains(err.Error(), "restart") {
		t.Errorf("错误信息应指向 restart，got: %v", err)
	}
}

func TestValidRestartPolicy(t *testing.T) {
	cases := map[string]bool{
		"no":             true,
		"always":         true,
		"on-failure":     true,
		"unless-stopped": true,
		"on-failure:5":   true,
		"":               false,
		"yes":            false,
		"on-failure:x":   false,
		"always:2":       true, // docker 接受 always:N，语义等价 on-failure:N
	}
	for v, want := range cases {
		if got := validRestartPolicy(v); got != want {
			t.Errorf("validRestartPolicy(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestConvertTeboxComposeToRun_InjectCharsRejected(t *testing.T) {
	// 注入防护对 map 形态同样生效（归一后进同一管线）
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    environment:
      TEBOX_CMD: "$(rm -rf /mmc)"
`
	if _, _, err := convertTeboxComposeToRun(yamlText); err == nil {
		t.Fatal("environment map 形态含 $(...) 注入应被拒绝")
	}

	yamlText = `
services:
  tebox:
    image: tebox:1.0.0
    volumes:
      - "/mmc/tebox/data:/data\n/mmc/x:/y"
`
	if _, _, err := convertTeboxComposeToRun(yamlText); err == nil {
		t.Fatal("volumes 含换行注入应被拒绝")
	}
}

func TestConvertTeboxComposeToRun_ContainerNameMismatch(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    container_name: evil
`
	_, _, err := convertTeboxComposeToRun(yamlText)
	if err == nil {
		t.Fatal("非 tebox 的 container_name 应被拒绝")
	}
}

func TestConvertTeboxComposeToRun_VarExpansionForms(t *testing.T) {
	yamlText := `
services:
  tebox:
    image: tebox:1.0.0
    environment:
      - "A=${A:-fallback}"
      - "B=${B}"
      - "C=$C"
      - "D=plain"
      - "E=${A:-$D}"
`
	args, _, err := convertTeboxComposeToRun(yamlText)
	if err != nil {
		t.Fatalf("变量展开样例失败: %v", err)
	}
	want := strings.Join([]string{
		"-e", "A=fallback", // ${A:-fallback} → default
		"-e", "B=", // ${B} → 空串（形态 "B="）
		"-e", "C=", // $C → 空串（形态 "C="）
		"-e", "D=plain",
		"-e", "E=", // ${A:-$D} → default 段 $D 递归展开（设备端环境空）→ 空串
	}, " ")
	if got := strings.Join(args, " "); got != want {
		t.Errorf("展开结果不符:\n got: %s\nwant: %s", got, want)
	}
}

func TestConvertTeboxComposeToRun_MissingImage(t *testing.T) {
	yamlText := `
services:
  tebox:
    restart: always
`
	if _, _, err := convertTeboxComposeToRun(yamlText); err == nil {
		t.Fatal("缺 image 字段应被拒绝")
	}
}

// 无 devices 的 compose：脚本不产生存在性循环，docker run 不引用 DEV_ARGS。
func TestBuildTeboxRunScript_NoDevices(t *testing.T) {
	script := buildTeboxRunScript([]string{"--network", "host"}, "tebox:1.0.0")
	if strings.Contains(script, "DEV_ARGS") || strings.Contains(script, "for d in") {
		t.Errorf("无 devices 不应有存在性循环:\n%s", script)
	}
	want := "#!/usr/bin/env bash\n" +
		"# 由客户端从发布站 docker-compose.yml 自动转换生成（compose → docker run）。\n" +
		"set -euo pipefail\n" +
		"docker rm -f tebox 2>/dev/null || true\n" +
		"mkdir -p /mmc/tebox/{data,user-images,instances}\n" +
		"docker run -d --name tebox '--network' 'host' 'tebox:1.0.0'\n"
	if script != want {
		t.Errorf("脚本不符:\n got: %s\nwant: %s", script, want)
	}
}

// host:container 短语法设备项：存在性检测落在宿主机侧首段（${d%%:*}）。
func TestBuildTeboxRunScript_HostColonDevice(t *testing.T) {
	script := buildTeboxRunScript([]string{"--device", "/dev/kvm:/dev/kvm"}, "tebox:1.0.0")
	if !strings.Contains(script, "'/dev/kvm:/dev/kvm'") {
		t.Errorf("循环列表应含完整条目:\n%s", script)
	}
	if !strings.Contains(script, "if [ -e \"${d%%:*}\" ]; then") {
		t.Errorf("应按 ${d%%:*} 检测宿主机侧路径:\n%s", script)
	}
	if !strings.Contains(script, "WARN 设备缺 KVM") {
		t.Errorf("kvm 条目应携带缺 KVM 提示:\n%s", script)
	}
}

func TestQuoteShellArg(t *testing.T) {
	cases := map[string]string{
		"plain":        "'plain'",
		"has'quote":    `'has'\''quote'`,
		"/dev/kvm":     "'/dev/kvm'",
		"TEBOX_MALI=0": "'TEBOX_MALI=0'",
		"a:b:c":        "'a:b:c'",
	}
	for in, want := range cases {
		if got := quoteShellArg(in); got != want {
			t.Errorf("quoteShellArg(%q) = %q, want %q", in, got, want)
		}
	}
}
