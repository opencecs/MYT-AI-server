# go_legacy

轻量级 RTSP 投屏控制客户端，纯 Go 实现，无 cgo 依赖。

## 功能

- RTSP 视频流播放（H264 解码 + GDI 渲染）
- 远程桌面控制（键盘/鼠标/触摸板）
- 批量控制（多设备同时投屏）
- WebView2 侧边面板（清晰度/旋转/置顶/批量控制/IP定位/短信/上传）
- 音频播放（AAC via ffdecode.dll）
- 截图保存 + Toast 通知
- 自动重连 + 连接超时提示

## 依赖

### 单文件分发

所有运行时 DLL 已通过 `go:embed` 内嵌到可执行文件中，运行时自动解压到临时目录。**分发只需一个 exe 文件。**

| 内嵌 DLL | 说明 |
|----------|------|
| `ffdecode.dll` | FFmpeg H264 解码器封装（静态链接 FFmpeg，含 AAC 解码） |

### FFmpeg 开发文件

`third_party/ffmpeg/` 包含编译 ffdecode.dll 所需的头文件和导入库：

| 路径 | 说明 |
|------|------|
| `third_party/ffmpeg/include/` | FFmpeg 头文件（libavcodec, libavformat 等） |
| `third_party/ffmpeg/lib/x64/` | FFmpeg x64 导入库（.lib） |

### WebView2

Windows 10/11 已内置 WebView2 Runtime。Windows 7/8 需单独安装。

### 构建

- Go 1.24+
- MSVC BuildTools（编译 ffdecode.dll）

## 编译

```bash
# 编译 Go 主程序
go build -o bin/go_legacy.exe .

# 或使用构建脚本（自动复制 DLL）
powershell build.ps1
```

### 编译 C DLL

```bash
# ffdecode.dll (FFmpeg H264 解码器)
cd ffdecode && build_msvc.bat
```

## 运行

```bash
.\bin\go_legacy.exe -ip <设备IP> -vport <视频端口> -cport <控制端口> [选项]
```

### 命令行参数

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `-ip` | | 设备 IP 地址 |
| `-vport` | | RTSP 视频端口 |
| `-url` | | 完整 RTSP URL（覆盖 -ip/-vport） |
| `-cport` | 30004 | 控制端口 |
| `-list` | | 批量控制列表（ip:port#ip:port） |
| `-title` | LgPlayer | 窗口标题 |
| `-tcp` | false | 控制通道使用 TCP |
| `-rtsp_tcp` | true | RTSP 使用 TCP 传输 |
| `-landscape` | false | 横屏模式（默认竖屏） |
| `-noaudio` | false | 禁用音频 |
| `-stall` | 30 | 卡顿超时秒数（0=禁用） |
| `-playarg` | | 额外 SETUP 参数 |
| `-heartbeat` | 0 | 心跳间隔秒数 |
| `-apiport` | 0 | MYTOS API 端口（短信等，0=禁用） |

### 示例

```bash
# 单设备投屏
.\bin\go_legacy.exe -ip 192.0.2.22 -vport 30303 -cport 30304

# 批量控制
.\bin\go_legacy.exe -ip 192.0.2.22 -vport 30303 -cport 30304 --list 192.0.2.23:30304

# 横屏 + 自定义标题
.\bin\go_legacy.exe -ip 192.0.2.22 -vport 30303 -cport 30304 -landscape -title "My Device"
```

## 架构

```
main.go          入口，命令行解析
app.go           核心应用状态，连接管理，重连逻辑
rtsp.go          RTSP 客户端（gortsplib）
control.go       控制通道（UDP/TCP），批量控制广播
decode_ffdll.go  H264 解码器（purego 调用 ffdecode.dll）
render.go        GDI 渲染器，letterbox，鼠标坐标映射
audio.go         AAC 音频播放（oto + purego）
event.go         SDL 键盘/鼠标事件构建
keyboard.go      键盘映射，控制命令，批量控制列表
screenshot.go    截图保存（BGRA→PNG）
win32.go         Win32 API 声明，常量
win32_kb.go      剪贴板操作
ui_windows.go    Win32 窗口管理，导航栏，侧边面板，Toast
ui_darwin.go     macOS 占位
ui/              WebView2 前端 HTML
embed.go         DLL/HTML 嵌入
ffdecode/        ffdecode.dll 源码 + 构建脚本
third_party/     开发依赖（FFmpeg 头文件/导入库）+ 许可证
```

## 技术要点

- **无 cgo**：通过 `purego` 动态加载 C DLL，编译无需 C 工具链
- **零拷贝渲染**：H264 解码输出直接写入 DIB section，StretchBlt 显示
- **帧缓冲池**：`sync.Pool` 复用 BGRA 缓冲区，避免每帧 8MB 堆分配
- **原子状态**：连接状态、清晰度、旋转等均用 `atomic` 操作，无锁热路径
- **双缓冲导航栏**：offscreen DC + BitBlt，hover/press 无闪烁
- **批量控制**：单个 unconnected UDP socket，WriteTo 广播到所有目标
