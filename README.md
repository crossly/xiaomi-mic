<img src="assets/icon.svg" width="64" height="64" alt="XiaomiMic">

# XiaomiMic

基于 [egoist/mygo](https://github.com/egoist/mygo) 构建的原生 macOS 菜单栏应用，将小米蓝牙语音遥控器桥接为 macOS 语音麦克风与可自定义按键控制器。

A native macOS menu bar app built with [egoist/mygo](https://github.com/egoist/mygo) that bridges Xiaomi Bluetooth remotes as a macOS voice microphone and customizable key controller.

---

## 核心功能 / Features

- **小米遥控器连接与管理 / Xiaomi Remote Management**：通过 CoreBluetooth 发现、连接与断线重连小米遥控器（支持 ATVV 协议、电量与充电状态读取）。
- **实时音频桥接与测试 / Audio Bridge & Test**：将遥控器 16kHz IMA-ADPCM 语音解码为 PCM 并输出至所选 CoreAudio 虚拟/输出设备（支持 0–1000% 增益调节、实时 dBFS 电平表、440Hz 测试音、本地监听）。
- **语音触发键模式 / Voice Trigger Modes**：支持硬件 `Fn`、点按切换 `Fn Tap Mode (Typeless)`，以及 `Left/Right ⌘`、`Left/Right ⌥` 修饰键触发。
- **自定义按键映射 / Custom Key Mapping**：基于 IOKit HID 与手势识别引擎（单击 / 双击 / 长按 / 连发），支持全部 12 个按键映射至系统动作、媒体键、自定义快捷键与打开应用。
- **系统权限引导 / macOS Permissions**：内置蓝牙、输入监控、辅助功能（设备控制和数据访问）与麦克风权限检测，接入 `mygo/plugins/permissionflow` 原生悬浮拖拽引导面板与一键打开系统设置。
- **启动与外观管理 / Startup & Preferences**：支持开机自动启动（`SMAppService`）、程序坞图标显隐切换、启动时自动打开控制面板、自动重连、一键恢复默认。
- **双语切换 / Bilingual UI**：内置简体中文与 English（含跟随系统），控制面板与托盘右键菜单实时切换。

---

## 项目结构 / Architecture

```text
cmd/xiaomi-mic/          # 应用入口 (main.go)
scripts/                 # 图标生成 (gen-icon.go) 与虚拟声卡检测/安装脚本 (install-virtual-audio.sh)
internal/
  appicon/               # 嵌入式应用图标 PNG 资源
  atvv/                  # ATVV 协议编解码、IMA-ADPCM 解码器与设备识别
  audio/                 # CoreAudio 设备枚举、AVAudioEngine 输出桥接、环形缓冲与电平检测
  ble/                   # CoreBluetooth CGO 传输层与 BLE 状态机管理
  config/                # JSON 配置持久化、迁移与默认值
  core/                  # 中央协调器 Controller 与不可变状态快照
  hid/                   # IOKit HID 报告监听与硬件 UserKeyMapping 覆写/恢复
  i18n/                  # 简体中文与英文词库及系统语言解析
  input/                 # CGEvent 快捷键/媒体键注入与应用启动
  keymap/                # 12 键位映射目录与单击/双击/长按手势引擎
  permissions/           # macOS TCC 权限探测、请求与系统设置跳转
  startup/               # macOS SMAppService 开机启动管理
  ui/                    # mygo 原生托盘图标、右键菜单与菜单栏弹出控制面板
```

---

## 构建与运行 / Build & Run

环境要求 / Requirements: macOS 13.0+、Xcode Command Line Tools、Go (CGO enabled)。

```sh
# 运行全部单元测试（含竞态检测） / Run all unit tests with race detector
GOTOOLCHAIN=auto CGO_ENABLED=1 go test -count=1 -v -race ./...

# 静态检查 / Run go vet
GOTOOLCHAIN=auto CGO_ENABLED=1 go vet ./...

# 构建二进制到 dist/xiaomi-mic / Build binary
make build

# 直接运行 / Run directly
make run

# 打包为 macOS 应用包 dist/XiaomiMic.app 并签名 / Build & codesign .app bundle
make bundle

# 重新生成 macOS 应用图标 (.png / .icns) / Regenerate app icons
make icon

# 检测或安装虚拟音频通道 (BlackHole 2ch) / Check or install virtual audio loopback driver
make install-driver
```

---

## 开源协议与声明 / License & Notices

- 本项目遵循 **[GNU General Public License v3.0 only (`GPL-3.0-only`)](LICENSE)** 开源协议发布。
- 本项目基于 [HD838A/remote-mic-app](https://github.com/HD838A/remote-mic-app)（`GPL-3.0-only`）的核心协议与功能设计，使用 Go 与 [egoist/mygo](https://github.com/egoist/mygo)（`MIT`）精简重写为原生 macOS 菜单栏应用，并移除了非核心模块。完整上游致谢、修改说明及第三方依赖声明请查阅 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
- **虚拟声卡说明**：本仓库不包含也不分发 `BlackHole` 或 `MiRemoteV2ch.driver` 的源码与二进制，仅在运行时桥接用户本机已安装的 CoreAudio 虚拟回环设备。
- **非官方与商标声明**：本项目为独立的社区开源项目，与小米公司（Xiaomi Inc.）、Apple Inc. 及原项目 `SayAll` 均无官方隶属或赞助关系。文中提及的商标与产品名称归其各自所有者所有。

---

- This project is licensed under the **[GNU General Public License v3.0 only (`GPL-3.0-only`)](LICENSE)**.
- XiaomiMic is a streamlined Go / [egoist/mygo](https://github.com/egoist/mygo) (`MIT`) rewrite referencing the Xiaomi remote protocol and core design of [HD838A/remote-mic-app](https://github.com/HD838A/remote-mic-app) (`GPL-3.0-only`). See [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) for full upstream attributions, summary of modifications, and third-party license notices.
- **Virtual Audio Driver Notice**: This repository does not bundle or redistribute `BlackHole` or `MiRemoteV2ch.driver`; it only routes audio at runtime to user-installed macOS CoreAudio loopback devices.
- **Unofficial Disclaimer**: XiaomiMic is an independent, unofficial community open-source project and is not affiliated with or endorsed by Xiaomi Inc., Apple Inc., or SayAll.
