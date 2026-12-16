package i18n

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

// Lang represents a UI language preference or resolved language code.
type Lang string

const (
	LangSystem Lang = "system"
	LangZhHans Lang = "zh-Hans"
	LangEn     Lang = "en"
)

var (
	localeMu     sync.Mutex
	cachedSysRaw atomic.Int32 // 0=unset, 1=en, 2=zh-Hans
	localeCached bool
	cachedSys    Lang
)

// Resolve resolves a language preference into a concrete supported language (LangZhHans or LangEn).
func Resolve(pref Lang) Lang {
	switch pref {
	case LangZhHans:
		return LangZhHans
	case LangEn:
		return LangEn
	default:
		switch cachedSysRaw.Load() {
		case 1:
			return LangEn
		case 2:
			return LangZhHans
		default:
			return detectSystemLang()
		}
	}
}

// T returns the localized string for key in the resolved language.
// If key is missing in the target language, it falls back to English, then to key itself.
func T(lang Lang, key string) string {
	if Resolve(lang) == LangZhHans {
		if v, ok := zhHansTranslations[key]; ok {
			return v
		}
	}
	if v, ok := enTranslations[key]; ok {
		return v
	}
	return key
}

// Tf formats a localized string template with fmt.Sprintf.
func Tf(lang Lang, key string, args ...any) string {
	return fmt.Sprintf(T(lang, key), args...)
}

// AllKeys returns all translation keys defined in the English catalog.
func AllKeys() []string {
	keys := make([]string, 0, len(translations[LangEn]))
	for k := range translations[LangEn] {
		keys = append(keys, k)
	}
	return keys
}

func detectSystemLang() Lang {
	localeMu.Lock()
	defer localeMu.Unlock()
	if localeCached {
		return cachedSys
	}
	cachedSys = computeSystemLang()
	localeCached = true
	if cachedSys == LangZhHans {
		cachedSysRaw.Store(2)
	} else {
		cachedSysRaw.Store(1)
	}
	return cachedSys
}

func computeSystemLang() Lang {
	for _, envKey := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			upper := strings.ToUpper(v)
			if upper == "C" || upper == "POSIX" || strings.HasPrefix(upper, "C.") {
				continue
			}
			return classifyLocaleTag(v)
		}
	}

	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("defaults", "read", "-g", "AppleLanguages").Output(); err == nil {
			if lang, ok := parseAppleLanguages(string(out)); ok {
				return lang
			}
		}
	}

	return LangEn
}

func parseAppleLanguages(raw string) (Lang, bool) {
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		trimmed = strings.Trim(trimmed, `()," `)
		if trimmed == "" {
			continue
		}
		return classifyLocaleTag(trimmed), true
	}
	return LangEn, false
}

func classifyLocaleTag(tag string) Lang {
	lower := strings.ToLower(strings.TrimSpace(tag))
	if strings.HasPrefix(lower, "zh") {
		return LangZhHans
	}
	return LangEn
}

func resetLocaleCacheForTest() {
	localeMu.Lock()
	defer localeMu.Unlock()
	localeCached = false
	cachedSys = ""
	cachedSysRaw.Store(0)
}

var (
	enTranslations     = translations[LangEn]
	zhHansTranslations = translations[LangZhHans]
)

var translations = map[Lang]map[string]string{
	LangEn: {
		// App chrome & common controls
		"app.name":           "XiaomiMic",
		"app.subtitle":       "Xiaomi Remote Audio & Key Bridge",
		"common.confirm":     "Confirm",
		"common.cancel":      "Cancel",
		"common.close":       "Close",
		"common.hide":        "Hide",
		"common.save":        "Save",
		"common.done":        "Done",
		"common.refresh":     "Refresh",
		"common.clear":       "Clear",
		"common.reset":       "Reset",
		"common.enabled":     "Enabled",
		"common.disabled":    "Disabled",
		"common.recommended": "Recommended",
		"common.not_set":     "Not Set",
		"common.unknown":     "Unknown",

		// Connection & stream status badges
		"status.disconnected":     "Disconnected",
		"status.scanning":         "Scanning",
		"status.connecting":       "Connecting",
		"status.initializing":     "Initializing",
		"status.connected":        "Connected",
		"status.streaming":        "Streaming",
		"status.bluetooth_off":    "Bluetooth Off",
		"status.bluetooth_denied": "Bluetooth Denied",
		"status.reconnecting":     "Reconnecting",

		// Tray menu items
		"tray.open_panel":         "Open Panel",
		"tray.close_panel":        "Close Panel",
		"tray.reconnect":          "Reconnect",
		"tray.disconnect":         "Disconnect",
		"tray.play_test_tone":     "Play Test Tone",
		"tray.stop_test_tone":     "Stop Test Tone",
		"tray.custom_key_mapping": "Custom Key Mapping",
		"tray.output_device":      "Output Audio Device",
		"tray.language":           "Language",
		"tray.language.system":    "Follow System",
		"tray.language.zh_hans":   "简体中文",
		"tray.language.en":        "English",
		"tray.launch_at_login":    "Launch at Login",
		"tray.check_permissions":  "Check Permissions",
		"tray.check_updates":      "Check for Updates…",
		"tray.install_driver":     "Install Built-in Virtual Mic (XiaomiMic 2ch)",
		"tray.update_available":   "Update Available (v%s)…",
		"tray.quit":               "Quit XiaomiMic",

		// Navigation tabs
		"tab.overview":    "Overview",
		"tab.keys":        "Keys",
		"tab.permissions": "Permissions",
		"tab.settings":    "Settings",

		// Remote models & overview section
		"remote.model.rc001":             "Xiaomi Bluetooth Remote 2",
		"remote.model.rc003":             "Xiaomi Bluetooth Remote 2 Pro",
		"remote.model.unknown":           "Xiaomi Remote",
		"overview.remote_section":        "Remote Control",
		"overview.scan":                  "Scan Remotes",
		"overview.stop_scan":             "Stop Scanning",
		"overview.connect":               "Connect",
		"overview.disconnect":            "Disconnect",
		"overview.reconnect":             "Reconnect",
		"overview.battery":               "Battery",
		"overview.battery_level":         "%d%%",
		"overview.power_state.unknown":   "Unknown",
		"overview.power_state.on_battery": "On Battery",
		"overview.power_state.external":  "External Power",
		"overview.power_state.charging":  "Charging",
		"overview.no_remote":             "No remote connected",
		"overview.no_remote_hint":        "Press any button on your Xiaomi remote or start scanning nearby devices.",
		"overview.nearby_remotes":        "Nearby Remotes",
		"overview.saved_remote":          "Saved Remote",
		"overview.voice_active":          "Receiving voice audio",
		"overview.voice_idle":            "Hold the voice key on your remote to speak",
		"overview.bluetooth_perm_title":     "Bluetooth Permission Needed",
		"overview.bluetooth_perm_desc":      "Allow Bluetooth access to discover and connect your Xiaomi voice remote.",
		"overview.bluetooth_perm_cta":       "Grant Bluetooth Access",
		"overview.pairing_guide_title":      "How to Pair Xiaomi Remote",
		"overview.pairing_step_wake":        "1. Wake: Hold TV for ~2s (2 Pro bottom white light flashes; Remote 2 has no light)",
		"overview.pairing_step_pair":        "2. Pair: Hold Home + Menu together to enter Bluetooth pairing mode",
		"overview.pairing_step_macos":       "3. Connect: Pair in macOS System Settings → Bluetooth (MI RC / Xiaomi Bluetooth Remote), then click Scan or Reconnect above",
		"overview.open_bluetooth_settings":  "Open Bluetooth Settings",

		// Audio section
		"audio.section":                "Audio Bridge",
		"audio.output_device":          "Output Audio Device",
		"audio.recommended_virtual":    "Recommended Virtual Device",
		"audio.refresh_devices":        "Refresh Devices",
		"audio.no_devices":             "No output devices available",
		"audio.output_gain":            "Output Gain",
		"audio.gain_percent_db":        "%d%% (%+.1f dB)",
		"audio.gain_percent_neg_inf":   "%d%% (-∞ dB)",
		"audio.level_meter":            "Audio Level",
		"audio.play_test_tone":         "Play Test Tone (440 Hz)",
		"audio.stop_test_tone":         "Stop Test Tone",
		"audio.local_monitor":          "Local Monitor",
		"audio.local_monitor_hint":     "Play remote audio through your default speakers while bridging.",
		"audio.voice_key_mode":         "Voice Key Mode",
		"audio.voice_key.fn":           "Fn (Hardware)",
		"audio.voice_key.left_cmd":     "Left ⌘",
		"audio.voice_key.right_cmd":    "Right ⌘",
		"audio.voice_key.left_option":  "Left ⌥",
		"audio.voice_key.right_option": "Right ⌥",
		"audio.fn_tap_mode":              "Fn Tap Mode (Typeless)",
		"audio.fn_tap_mode_hint":         "Tap Fn to toggle voice input instead of holding.",
		"audio.channel.ready_xiaomimic":    "Built-in virtual mic XiaomiMic 2ch ready — recognized as a USB mic by dictation apps",
		"audio.channel.ready_miremote":     "Virtual channel MiRemoteV 2ch ready — select it as microphone in dictation apps",
		"audio.channel.ready_blackhole":    "Virtual channel BlackHole 2ch ready — select it as microphone in dictation apps",
		"audio.channel.ready_other":        "Virtual audio channel ready — select this device as microphone in dictation apps",
		"audio.channel.missing_title":      "No Virtual Microphone Channel Found",
		"audio.channel.missing_desc":       "Install a virtual loopback driver (XiaomiMic 2ch or BlackHole 2ch) so other apps can use the remote as a microphone.",
		"audio.channel.missing_builtin":    "XiaomiMic includes a built-in 2ch USB virtual microphone driver. Click below to authorize and install it automatically.",
		"audio.channel.copy_brew":          "Copy Install Command (BlackHole 2ch)",
		"audio.channel.copied_notice":      "Copied: brew install blackhole-2ch — run it in Terminal, then click Refresh.",
		"audio.channel.download_blackhole": "Download BlackHole 2ch",
		"audio.channel.download_miremote":  "Download MiRemoteV 2ch",
		"audio.clipping_warn":              "Clipping",
		"audio.driver.section":             "Built-in Virtual Mic (XiaomiMic 2ch)",
		"audio.driver.status_active":       "Installed and active in macOS audio (USB mic compatible)",
		"audio.driver.status_installed":    "Installed — click Use to route remote voice through XiaomiMic 2ch",
		"audio.driver.status_not_installed": "Not installed — built-in 2ch virtual microphone with USB compatibility (works with Doubao & dictation apps)",
		"audio.driver.status_unavailable":  "Bundled driver unavailable in current dev build (run make bundle)",
		"audio.driver.install_cta":         "Install Built-in Virtual Mic",
		"audio.driver.use_now":             "Use XiaomiMic 2ch",
		"audio.driver.installing":          "Installing XiaomiMic 2ch and reloading macOS audio…",
		"audio.driver.uninstalling":        "Removing XiaomiMic 2ch and reloading macOS audio…",
		"audio.driver.uninstall_cta":       "Uninstall",
		"audio.driver.uninstall_confirm_title": "Uninstall Built-in Virtual Mic?",
		"audio.driver.uninstall_confirm_body":  "This removes XiaomiMicAudio.driver from /Library/Audio/Plug-Ins/HAL and reloads macOS audio. Administrator authorization is required.",
		"audio.driver.install_prompt":      "XiaomiMic needs administrator authorization to install its built-in virtual microphone driver (XiaomiMic 2ch) and reload macOS audio.",
		"audio.driver.uninstall_prompt":    "XiaomiMic needs administrator authorization to uninstall XiaomiMicAudio.driver and reload macOS audio.",
		"audio.driver.install_done_active": "Built-in virtual mic XiaomiMic 2ch installed and activated.",
		"audio.driver.install_done_reload": "Built-in virtual mic XiaomiMic 2ch installed. Click Refresh if it does not appear immediately.",
		"audio.driver.install_failed":      "Virtual mic install failed: %s",
		"audio.driver.uninstall_done":      "Built-in virtual mic XiaomiMic 2ch uninstalled.",
		"audio.driver.uninstall_failed":    "Virtual mic uninstall failed: %s",

		// Key mapping section
		"keys.enable_custom":        "Enable Custom Key Mapping",
		"keys.native_hint":          "When disabled, remote buttons use native macOS system handling.",
		"keys.trigger.single":       "Single Press",
		"keys.trigger.double":       "Double Press",
		"keys.trigger.long":         "Long Press",
		"keys.button.power":         "Power",
		"keys.button.up":            "Up",
		"keys.button.down":          "Down",
		"keys.button.left":          "Left",
		"keys.button.right":         "Right",
		"keys.button.ok":            "OK",
		"keys.button.back":          "Back",
		"keys.button.home":          "Home",
		"keys.button.menu":          "Menu",
		"keys.button.tv":            "TV",
		"keys.button.volume_up":     "Volume +",
		"keys.button.volume_down":   "Volume -",
		"keys.group.basic":          "Basic & Editing",
		"keys.group.system":         "System & Media",
		"keys.group.custom":         "Custom",
		"keys.action.disabled":      "Disabled",
		"keys.action.escape":        "Escape",
		"keys.action.return":        "Return",
		"keys.action.delete":        "Delete",
		"keys.action.up":            "Arrow Up",
		"keys.action.down":          "Arrow Down",
		"keys.action.left":          "Arrow Left",
		"keys.action.right":         "Arrow Right",
		"keys.action.page_up":       "Page Up",
		"keys.action.page_down":     "Page Down",
		"keys.action.cmd_c":         "Copy (⌘C)",
		"keys.action.cmd_v":         "Paste (⌘V)",
		"keys.action.cmd_x":         "Cut (⌘X)",
		"keys.action.cmd_z":         "Undo (⌘Z)",
		"keys.action.cmd_shift_z":   "Redo (⇧⌘Z)",
		"keys.action.cmd_a":         "Select All (⌘A)",
		"keys.action.cmd_w":         "Close Tab/Window (⌘W)",
		"keys.action.cmd_q":         "Quit App (⌘Q)",
		"keys.action.cmd_s":         "Save (⌘S)",
		"keys.action.cmd_f":         "Find (⌘F)",
		"keys.action.show_desktop":  "Show Desktop",
		"keys.action.mission_ctrl":  "Mission Control",
		"keys.action.space_left":    "Space Left",
		"keys.action.space_right":   "Space Right",
		"keys.action.lock_screen":   "Lock Screen",
		"keys.action.screenshot":    "Screenshot",
		"keys.action.app_switcher":  "App Switcher (⌘Tab)",
		"keys.action.context_menu":  "Context Menu",
		"keys.action.play_pause":    "Play / Pause",
		"keys.action.volume_up":     "Volume Up",
		"keys.action.volume_down":   "Volume Down",
		"keys.action.volume_mute":   "Mute",
		"keys.action.prev_track":    "Previous Track",
		"keys.action.next_track":    "Next Track",
		"keys.action.custom_hotkey": "Custom Shortcut",
		"keys.action.open_app":      "Open Application",
		"keys.record_shortcut":      "Press Shortcut…",
		"keys.choose_app":           "Choose App…",
		"keys.choose_app_btn":       "Choose…",
		"keys.app_selected_notice":  "Bound to %s",
		"keys.live_pressed":         "Pressed",
		"keys.live_single":          "Single",
		"keys.live_double":          "Double",
		"keys.live_long":            "Long",
		"keys.restore_defaults":     "Restore Defaults",
		"keys.restore_confirm_title": "Restore Default Key Mappings?",
		"keys.restore_confirm_body":  "All custom button triggers, shortcuts, and app bindings will be replaced with the default layout.",

		// Permissions section
		"perm.bluetooth":                 "Bluetooth",
		"perm.bluetooth_desc":            "Required to discover, connect to, and receive voice packets from your Xiaomi remote.",
		"perm.input_monitoring":          "Input Monitoring",
		"perm.input_monitoring_desc":     "Reads remote button presses and voice key gestures when custom key mapping is active.",
		"perm.accessibility":             "Accessibility (Device Control & Data Access)",
		"perm.accessibility_desc":        "Allows XiaomiMic to send mapped keyboard shortcuts and system controls on your behalf.",
		"perm.microphone":                "Microphone",
		"perm.microphone_desc":           "Used to verify audio routing and run microphone stream level tests.",
		"perm.status.granted":            "Granted",
		"perm.status.not_granted":        "Not Granted",
		"perm.status.restricted":         "Restricted",
		"perm.status.unavailable":        "Unavailable",
		"perm.request_access":            "Request Access",
		"perm.open_settings":             "Open System Settings",
		"perm.refresh_status":            "Refresh Status",
		"perm.tag.required":              "Required",
		"perm.tag.keymap":                "Key Mapping",
		"perm.tag.optional":              "Audio Test",
		"perm.guide_action":              "Guide & Grant",
		"perm.guiding_status":            "Waiting for authorization… Drag the floating card under System Settings into the list; updates automatically.",
		"perm.cancel_guide":              "Cancel",
		"perm.reveal_app":                "Reveal App",
		"perm.auto_detect_hint":          "Permissions auto-detect once enabled in System Settings, or click Refresh.",
		"perm.reauthorize_tip":           "Tip: If a permission doesn't take effect after rebuilding or updating, select the old XiaomiMic entry, click '−' to remove it, and drag XiaomiMic in again.",

		// Settings section
		"settings.launch_at_login":         "Launch at Login",
		"settings.launch_status.enabled":   "Enabled",
		"settings.launch_status.approval":  "Needs Approval",
		"settings.launch_status.off":       "Off",
		"settings.open_login_items":        "Open Login Items",
		"settings.show_dock_icon":          "Show Dock Icon",
		"settings.open_panel_at_launch":    "Open Panel at Launch",
		"settings.auto_reconnect":          "Auto Reconnect",
		"settings.forget_saved_remote":     "Forget Saved Remote",
		"settings.forget_confirm_title":    "Forget Saved Remote?",
		"settings.forget_confirm_body":     "This only clears the remote record saved in XiaomiMic and disconnects; macOS System Bluetooth pairing is kept. Click Scan anytime to re-adopt an already-paired remote.",
		"settings.forget_remote_done":      "Saved remote removed.",
		"settings.language":                "Language",
		"settings.updates":                 "Software Update",
		"settings.current_version":         "Current version v%s",
		"settings.check_updates":           "Check for Updates",
		"settings.checking_updates":        "Checking for updates…",
		"settings.up_to_date":              "You're up to date (v%s)",
		"settings.update_available":        "New version v%s available",
		"settings.update_now":              "Update & Relaunch",
		"settings.download_release":        "Download Release",
		"settings.release_page":            "Release Notes",
		"settings.downloading_update":      "Downloading update… %d%%",
		"settings.download_progress_mb":    "%.1f / %.1f MB",
		"settings.installing_update":       "Installing update and restarting…",
		"settings.update_failed":           "Update failed: %s",
		"settings.update_adhoc_note":       "Ad-hoc signed release: macOS privacy permissions may need to be re-enabled after updating.",
		"settings.reset_all":               "Reset All Settings",
		"settings.reset_confirm_title":     "Reset All Settings?",
		"settings.reset_confirm_body":      "This resets audio preferences, custom key mappings, language, and saved remote data back to factory defaults.",
	},

	LangZhHans: {
		// App chrome & common controls
		"app.name":           "XiaomiMic",
		"app.subtitle":       "小米遥控器语音与按键桥接",
		"common.confirm":     "确认",
		"common.cancel":      "取消",
		"common.close":       "关闭",
		"common.hide":        "隐藏",
		"common.save":        "保存",
		"common.done":        "完成",
		"common.refresh":     "刷新",
		"common.clear":       "清除",
		"common.reset":       "重置",
		"common.enabled":     "已启用",
		"common.disabled":    "已停用",
		"common.recommended": "推荐",
		"common.not_set":     "未设置",
		"common.unknown":     "未知",

		// Connection & stream status badges
		"status.disconnected":     "未连接",
		"status.scanning":         "正在扫描",
		"status.connecting":       "正在连接",
		"status.initializing":     "正在初始化",
		"status.connected":        "已连接",
		"status.streaming":        "语音传输中",
		"status.bluetooth_off":    "蓝牙已关闭",
		"status.bluetooth_denied": "蓝牙未授权",
		"status.reconnecting":     "正在重连",

		// Tray menu items
		"tray.open_panel":         "打开控制面板",
		"tray.close_panel":        "关闭控制面板",
		"tray.reconnect":          "重新连接",
		"tray.disconnect":         "断开连接",
		"tray.play_test_tone":     "播放测试音",
		"tray.stop_test_tone":     "停止测试音",
		"tray.custom_key_mapping": "自定义按键映射",
		"tray.output_device":      "输出音频设备",
		"tray.language":           "语言",
		"tray.language.system":    "跟随系统",
		"tray.language.zh_hans":   "简体中文",
		"tray.language.en":        "English",
		"tray.launch_at_login":    "开机自动启动",
		"tray.check_permissions":  "检查系统权限",
		"tray.check_updates":      "检查更新…",
		"tray.install_driver":     "一键安装内置虚拟声卡 (XiaomiMic 2ch)",
		"tray.update_available":   "发现新版本 (v%s)…",
		"tray.quit":               "退出 XiaomiMic",

		// Navigation tabs
		"tab.overview":    "设备",
		"tab.keys":        "按键",
		"tab.permissions": "权限",
		"tab.settings":    "设置",

		// Remote models & overview section
		"remote.model.rc001":             "小米蓝牙遥控器 2",
		"remote.model.rc003":             "小米蓝牙遥控器 2 Pro",
		"remote.model.unknown":           "小米遥控器",
		"overview.remote_section":        "遥控器设备",
		"overview.scan":                  "扫描遥控器",
		"overview.stop_scan":             "停止扫描",
		"overview.connect":               "连接",
		"overview.disconnect":            "断开连接",
		"overview.reconnect":             "重新连接",
		"overview.battery":               "电量",
		"overview.battery_level":         "%d%%",
		"overview.power_state.unknown":   "未知",
		"overview.power_state.on_battery": "电池供电",
		"overview.power_state.external":  "外接电源",
		"overview.power_state.charging":  "充电中",
		"overview.no_remote":             "暂未连接遥控器",
		"overview.no_remote_hint":        "按一下小米遥控器任意按键，或点击扫描附近设备。",
		"overview.nearby_remotes":        "附近设备",
		"overview.saved_remote":          "已保存的遥控器",
		"overview.voice_active":          "正在接收遥控器语音",
		"overview.voice_idle":            "按住遥控器语音键即可说话",
		"overview.bluetooth_perm_title":     "需要蓝牙权限",
		"overview.bluetooth_perm_desc":      "授予蓝牙权限后即可自动发现并连接小米语音遥控器。",
		"overview.bluetooth_perm_cta":       "引导开启蓝牙权限",
		"overview.pairing_guide_title":      "如何配对小米遥控器",
		"overview.pairing_step_wake":        "1. 唤醒：长按 TV 键约 2 秒（2 Pro 底部白灯闪烁，2 代无指示灯）",
		"overview.pairing_step_pair":        "2. 配对：同时长按 Home（主页）+ Menu（菜单）键进入蓝牙配对模式",
		"overview.pairing_step_macos":       "3. 连接：先在 macOS「系统设置 → 蓝牙」中配对（MI RC / 小米蓝牙语音遥控器），再点击上方「扫描」或「重连」即可自动接管",
		"overview.open_bluetooth_settings":  "打开系统蓝牙设置",

		// Audio section
		"audio.section":                "音频桥接",
		"audio.output_device":          "输出音频设备",
		"audio.recommended_virtual":    "推荐虚拟设备",
		"audio.refresh_devices":        "刷新设备",
		"audio.no_devices":             "未检测到可用输出设备",
		"audio.output_gain":            "输出增益",
		"audio.gain_percent_db":        "%d%% (%+.1f dB)",
		"audio.gain_percent_neg_inf":   "%d%% (-∞ dB)",
		"audio.level_meter":            "实时电平",
		"audio.play_test_tone":         "播放测试音 (440 Hz)",
		"audio.stop_test_tone":         "停止测试音",
		"audio.local_monitor":          "本地监听",
		"audio.local_monitor_hint":     "在桥接音频的同时，通过默认扬声器试听遥控器声音。",
		"audio.voice_key_mode":         "语音触发键模式",
		"audio.voice_key.fn":           "Fn（硬件默认）",
		"audio.voice_key.left_cmd":     "左 ⌘",
		"audio.voice_key.right_cmd":    "右 ⌘",
		"audio.voice_key.left_option":  "左 ⌥",
		"audio.voice_key.right_option": "右 ⌥",
		"audio.fn_tap_mode":              "Fn 点按模式（Typeless）",
		"audio.fn_tap_mode_hint":         "点按一次 Fn 切换语音输入，无需持续按住。",
		"audio.channel.ready_xiaomimic":    "内置虚拟声卡 XiaomiMic 2ch 已就绪（已伪装 USB 麦克风，支持豆包等语音输入法）",
		"audio.channel.ready_miremote":     "虚拟通道 MiRemoteV 2ch 已就绪，在语音输入软件中选择它作为麦克风即可",
		"audio.channel.ready_blackhole":    "虚拟通道 BlackHole 2ch 已就绪，在语音输入软件中选择它作为麦克风即可",
		"audio.channel.ready_other":        "虚拟音频通道已就绪，在语音输入软件中选择该设备作为麦克风即可",
		"audio.channel.missing_title":      "未检测到虚拟麦克风通道",
		"audio.channel.missing_desc":       "需安装虚拟回环声卡（XiaomiMic 2ch 或 BlackHole 2ch），其他软件才能把遥控器当作麦克风使用。",
		"audio.channel.missing_builtin":    "XiaomiMic 已内置 2ch USB 兼容虚拟声卡驱动，点击下方按钮通过系统授权即可自动安装并立即启用。",
		"audio.channel.copy_brew":          "复制安装命令 (BlackHole 2ch)",
		"audio.channel.copied_notice":      "已复制安装命令：brew install blackhole-2ch，在终端运行后点击刷新设备即可。",
		"audio.channel.download_blackhole": "下载 BlackHole 2ch",
		"audio.channel.download_miremote":  "下载 MiRemoteV 2ch",
		"audio.clipping_warn":              "削波",
		"audio.driver.section":             "内置虚拟声卡 (XiaomiMic 2ch)",
		"audio.driver.status_active":       "已安装并正在使用（USB 麦克风兼容，支持豆包等输入法）",
		"audio.driver.status_installed":    "已安装 — 点击「切换使用」将遥控器语音路由到 XiaomiMic 2ch",
		"audio.driver.status_not_installed": "未安装 — 内置离线 2ch 虚拟麦克风，原生兼容豆包与系统听写",
		"audio.driver.status_unavailable":  "当前开发构建未打包内置驱动（请通过 make bundle 构建）",
		"audio.driver.install_cta":         "一键安装内置虚拟声卡",
		"audio.driver.use_now":             "切换使用",
		"audio.driver.installing":          "正在安装 XiaomiMic 2ch 并重载系统音频…",
		"audio.driver.uninstalling":        "正在卸载 XiaomiMic 2ch 并重载系统音频…",
		"audio.driver.uninstall_cta":       "卸载驱动",
		"audio.driver.uninstall_confirm_title": "确认卸载内置虚拟声卡？",
		"audio.driver.uninstall_confirm_body":  "将从 /Library/Audio/Plug-Ins/HAL 移除 XiaomiMicAudio.driver 并重载系统音频服务，需要管理员授权。",
		"audio.driver.install_prompt":      "XiaomiMic 需要管理员授权以安装内置虚拟麦克风驱动（XiaomiMic 2ch）并重载系统音频服务。",
		"audio.driver.uninstall_prompt":    "XiaomiMic 需要管理员授权以卸载 XiaomiMicAudio.driver 并重载系统音频服务。",
		"audio.driver.install_done_active": "内置虚拟声卡 XiaomiMic 2ch 已安装并自动启用。",
		"audio.driver.install_done_reload": "内置虚拟声卡 XiaomiMic 2ch 已安装，如未立即显示请点击刷新。",
		"audio.driver.install_failed":      "内置虚拟声卡安装失败：%s",
		"audio.driver.uninstall_done":      "内置虚拟声卡 XiaomiMic 2ch 已卸载。",
		"audio.driver.uninstall_failed":    "内置虚拟声卡卸载失败：%s",

		// Key mapping section
		"keys.enable_custom":        "启用自定义按键映射",
		"keys.native_hint":          "关闭时，遥控器按键将交由 macOS 原生系统逻辑处理。",
		"keys.trigger.single":       "单击",
		"keys.trigger.double":       "双击",
		"keys.trigger.long":         "长按",
		"keys.button.power":         "电源",
		"keys.button.up":            "上",
		"keys.button.down":          "下",
		"keys.button.left":          "左",
		"keys.button.right":         "右",
		"keys.button.ok":            "确定",
		"keys.button.back":          "返回",
		"keys.button.home":          "主页",
		"keys.button.menu":          "菜单",
		"keys.button.tv":            "TV",
		"keys.button.volume_up":     "音量 +",
		"keys.button.volume_down":   "音量 -",
		"keys.group.basic":          "基础与编辑",
		"keys.group.system":         "系统与媒体",
		"keys.group.custom":         "自定义",
		"keys.action.disabled":      "禁用",
		"keys.action.escape":        "Escape",
		"keys.action.return":        "回车 (Return)",
		"keys.action.delete":        "删除 (Delete)",
		"keys.action.up":            "方向上",
		"keys.action.down":          "方向下",
		"keys.action.left":          "方向左",
		"keys.action.right":         "方向右",
		"keys.action.page_up":       "上一页",
		"keys.action.page_down":     "下一页",
		"keys.action.cmd_c":         "拷贝 (⌘C)",
		"keys.action.cmd_v":         "粘贴 (⌘V)",
		"keys.action.cmd_x":         "剪切 (⌘X)",
		"keys.action.cmd_z":         "撤销 (⌘Z)",
		"keys.action.cmd_shift_z":   "重做 (⇧⌘Z)",
		"keys.action.cmd_a":         "全选 (⌘A)",
		"keys.action.cmd_w":         "关闭标签页/窗口 (⌘W)",
		"keys.action.cmd_q":         "退出应用 (⌘Q)",
		"keys.action.cmd_s":         "保存 (⌘S)",
		"keys.action.cmd_f":         "查找 (⌘F)",
		"keys.action.show_desktop":  "显示桌面",
		"keys.action.mission_ctrl":  "调度中心",
		"keys.action.space_left":    "向左切换桌面",
		"keys.action.space_right":   "向右切换桌面",
		"keys.action.lock_screen":   "锁定屏幕",
		"keys.action.screenshot":    "屏幕截图",
		"keys.action.app_switcher":  "切换应用 (⌘Tab)",
		"keys.action.context_menu":  "右键菜单",
		"keys.action.play_pause":    "播放 / 暂停",
		"keys.action.volume_up":     "调高音量",
		"keys.action.volume_down":   "调低音量",
		"keys.action.volume_mute":   "静音",
		"keys.action.prev_track":    "上一曲",
		"keys.action.next_track":    "下一曲",
		"keys.action.custom_hotkey": "自定义快捷键",
		"keys.action.open_app":      "打开应用程序",
		"keys.record_shortcut":      "请按下快捷键…",
		"keys.choose_app":           "选择应用…",
		"keys.choose_app_btn":       "选择应用…",
		"keys.app_selected_notice":  "已绑定应用：%s",
		"keys.live_pressed":         "按下",
		"keys.live_single":          "单击",
		"keys.live_double":          "双击",
		"keys.live_long":            "长按",
		"keys.restore_defaults":     "恢复默认映射",
		"keys.restore_confirm_title": "确认恢复默认按键映射？",
		"keys.restore_confirm_body":  "所有自定义触发方式、快捷键与打开应用配置将被恢复为默认方案。",

		// Permissions section
		"perm.bluetooth":                 "蓝牙",
		"perm.bluetooth_desc":            "用于扫描、连接小米蓝牙遥控器并接收语音音频数据。",
		"perm.input_monitoring":          "输入监控",
		"perm.input_monitoring_desc":     "在开启自定义按键映射时读取遥控器按键与语音键手势。",
		"perm.accessibility":             "辅助功能（设备控制和数据访问）",
		"perm.accessibility_desc":        "用于代表您向系统发送映射后的快捷键与控制指令。",
		"perm.microphone":                "麦克风",
		"perm.microphone_desc":           "用于检测音频路由并执行音频流电平测试。",
		"perm.status.granted":            "已授权",
		"perm.status.not_granted":        "未授权",
		"perm.status.restricted":         "受限制",
		"perm.status.unavailable":        "不可用",
		"perm.request_access":            "请求授权",
		"perm.open_settings":             "打开系统设置",
		"perm.refresh_status":            "刷新状态",
		"perm.tag.required":              "核心必需",
		"perm.tag.keymap":                "按键映射",
		"perm.tag.optional":              "音频测试",
		"perm.guide_action":              "引导授权",
		"perm.guiding_status":            "等待授权中… 可将系统设置下方的悬浮卡片拖入列表，开启后自动生效。",
		"perm.cancel_guide":              "取消引导",
		"perm.reveal_app":                "在访达中显示",
		"perm.auto_detect_hint":          "系统设置中开启权限后会自动检测生效，也可随时手动刷新。",
		"perm.reauthorize_tip":           "提示：如果更新或重新打包应用后权限仍未生效，请先在系统设置列表中选中旧的 XiaomiMic 点「−」移除，再重新拖入或勾选。",

		// Settings section
		"settings.launch_at_login":         "开机自动启动",
		"settings.launch_status.enabled":   "已开启",
		"settings.launch_status.approval":  "需在系统中确认",
		"settings.launch_status.off":       "已关闭",
		"settings.open_login_items":        "打开登录项设置",
		"settings.show_dock_icon":          "在程序坞显示图标",
		"settings.open_panel_at_launch":    "启动时自动打开面板",
		"settings.auto_reconnect":          "自动重连",
		"settings.forget_saved_remote":     "遗忘已保存的遥控器",
		"settings.forget_confirm_title":    "确认遗忘已保存的遥控器？",
		"settings.forget_confirm_body":     "这只会清除本应用保存的遥控器记录并断开连接，不会删除 macOS 系统蓝牙配对；之后点击「扫描」可直接重新接管已配对设备。",
		"settings.forget_remote_done":      "已移除保存的遥控器记录。",
		"settings.language":                "界面语言",
		"settings.updates":                 "软件更新",
		"settings.current_version":         "当前版本 v%s",
		"settings.check_updates":           "检查更新",
		"settings.checking_updates":        "正在检查更新…",
		"settings.up_to_date":              "已是最新版本 (v%s)",
		"settings.update_available":        "发现新版本 v%s",
		"settings.update_now":              "立即更新并重启",
		"settings.download_release":        "前往下载",
		"settings.release_page":            "查看更新说明",
		"settings.downloading_update":      "正在下载更新… %d%%",
		"settings.download_progress_mb":    "%.1f / %.1f MB",
		"settings.installing_update":       "正在安装更新并重启…",
		"settings.update_failed":           "更新失败：%s",
		"settings.update_adhoc_note":       "当前版本使用临时签名，更新覆盖后可能需要在系统设置中重新勾选隐私权限。",
		"settings.reset_all":               "重置所有设置",
		"settings.reset_confirm_title":     "确认重置所有设置？",
		"settings.reset_confirm_body":      "此操作会将音频配置、自定义按键映射、语言及已保存遥控器全部恢复为初始默认状态。",
	},
}
