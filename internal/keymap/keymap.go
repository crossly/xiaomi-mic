package keymap

import (
	"encoding/binary"

	"xiaomi-mic/internal/config"
)

// RemoteButton identifies one of the 12 physical buttons on Xiaomi Bluetooth remotes.
type RemoteButton string

const (
	ButtonPower      RemoteButton = "power"
	ButtonUp         RemoteButton = "up"
	ButtonDown       RemoteButton = "down"
	ButtonLeft       RemoteButton = "left"
	ButtonRight      RemoteButton = "right"
	ButtonOK         RemoteButton = "ok"
	ButtonBack       RemoteButton = "back"
	ButtonHome       RemoteButton = "home"
	ButtonMenu       RemoteButton = "menu"
	ButtonTV         RemoteButton = "tv"
	ButtonVolumeUp   RemoteButton = "volume_up"
	ButtonVolumeDown RemoteButton = "volume_down"
)

const hidUsagePageKeyboard = 0x07

var buttonHIDUsages = map[RemoteButton]uint16{
	ButtonPower:      0x66,
	ButtonUp:         0x52,
	ButtonLeft:       0x50,
	ButtonOK:         0x28,
	ButtonRight:      0x4F,
	ButtonDown:       0x51,
	ButtonBack:       0xF1,
	ButtonVolumeUp:   0x80,
	ButtonHome:       0x4A,
	ButtonVolumeDown: 0x81,
	ButtonMenu:       0x65,
	ButtonTV:         0x35,
}

var hidUsageToButton = func() map[uint16]RemoteButton {
	m := make(map[uint16]RemoteButton, len(buttonHIDUsages))
	for btn, usage := range buttonHIDUsages {
		m[usage] = btn
	}
	return m
}()

var allButtonsOrder = [12]RemoteButton{
	ButtonPower,
	ButtonUp,
	ButtonDown,
	ButtonLeft,
	ButtonRight,
	ButtonOK,
	ButtonBack,
	ButtonHome,
	ButtonMenu,
	ButtonTV,
	ButtonVolumeUp,
	ButtonVolumeDown,
}

// usageToBtnIdx maps Usage Page 0x07 HID usages (< 256) directly to allButtonsOrder indices (-1 = unknown).
var usageToBtnIdx = func() [256]int8 {
	var tbl [256]int8
	for i := range tbl {
		tbl[i] = -1
	}
	for idx, btn := range allButtonsOrder {
		if u := buttonHIDUsages[btn]; u < 256 {
			tbl[u] = int8(idx)
		}
	}
	return tbl
}()

// ButtonCount is the fixed number of supported Xiaomi remote physical buttons.
const ButtonCount = len(allButtonsOrder)

// ButtonIndex returns the compact [0, ButtonCount) index for btn, or -1 if unknown.
func ButtonIndex(btn RemoteButton) int {
	for i, b := range allButtonsOrder {
		if b == btn {
			return i
		}
	}
	return -1
}

// ButtonByIndex returns the RemoteButton for compact index i in [0, ButtonCount).
func ButtonByIndex(i int) RemoteButton {
	return allButtonsOrder[i]
}

// AllButtons returns all 12 supported Xiaomi remote buttons in display order.
func AllButtons() []RemoteButton {
	out := make([]RemoteButton, len(allButtonsOrder))
	copy(out, allButtonsOrder[:])
	return out
}

// HIDUsage returns the USB HID Usage Page 0x07 usage code for the button.
func (b RemoteButton) HIDUsage() uint16 {
	return buttonHIDUsages[b]
}

// LabelKey returns the i18n translation key for the button name.
func (b RemoteButton) LabelKey() string {
	return "keys.button." + string(b)
}

// IsRepeatable reports whether holding the button repeats its single-press action
// when no long-press binding is configured.
func (b RemoteButton) IsRepeatable() bool {
	switch b {
	case ButtonUp, ButtonDown, ButtonLeft, ButtonRight, ButtonBack, ButtonVolumeUp, ButtonVolumeDown:
		return true
	default:
		return false
	}
}

// ButtonFromHIDUsage maps a Usage Page 0x07 HID usage code to a RemoteButton in O(1) without map hashing.
func ButtonFromHIDUsage(usage uint16) (RemoteButton, bool) {
	if usage < 256 {
		if idx := usageToBtnIdx[usage]; idx >= 0 {
			return allButtonsOrder[idx], true
		}
	}
	return "", false
}

// UsagesToMask converts parsed HID usages into a 12-bit RemoteButton bitmask with zero allocations.
func UsagesToMask(usages []uint16) uint16 {
	var mask uint16
	for _, u := range usages {
		if u < 256 {
			if idx := usageToBtnIdx[u]; idx >= 0 {
				mask |= uint16(1) << uint(idx)
			}
		}
	}
	return mask
}

// ParseHIDReportMask extracts active supported RemoteButtons as a 12-bit bitmask with zero allocations.
func ParseHIDReportMask(report []byte) uint16 {
	if len(report) < 2 {
		return 0
	}
	payload := report
	if len(payload)%2 == 1 && payload[0] == 0x01 {
		payload = payload[1:]
	}
	if len(payload) < 2 {
		return 0
	}
	var mask uint16
	for i := 0; i+1 < len(payload); i += 2 {
		u := binary.LittleEndian.Uint16(payload[i : i+2])
		if u != 0 && u < 256 {
			if idx := usageToBtnIdx[u]; idx >= 0 {
				mask |= uint16(1) << uint(idx)
			}
		}
	}
	return mask
}

// ParseHIDReport extracts non-zero little-endian uint16 HID usages from a raw HID input report.
// Reports prefixed with Report ID 0x01 (such as 7-byte reports starting with 0x01) have the
// leading Report ID byte stripped before parsing uint16 usage values.
func ParseHIDReport(report []byte) []uint16 {
	if len(report) < 2 {
		return nil
	}
	payload := report
	if len(payload)%2 == 1 && payload[0] == 0x01 {
		payload = payload[1:]
	}
	if len(payload) < 2 {
		return nil
	}

	usages := make([]uint16, 0, len(payload)/2)
	for i := 0; i+1 < len(payload); i += 2 {
		if u := binary.LittleEndian.Uint16(payload[i : i+2]); u != 0 {
			usages = append(usages, u)
		}
	}
	return usages
}

// ActionGroup categorizes actions in the key-mapping selector UI.
type ActionGroup string

const (
	GroupBasic  ActionGroup = "basic"
	GroupSystem ActionGroup = "system"
	GroupCustom ActionGroup = "custom"
)

// ActionMeta describes a mappable action for dropdowns and validation.
type ActionMeta struct {
	ID       config.ActionID
	LabelKey string
	Group    ActionGroup
}

var actionCatalog = []ActionMeta{
	// Basic & Editing
	{ID: config.ActionDisabled, LabelKey: "keys.action.disabled", Group: GroupBasic},
	{ID: config.ActionEscape, LabelKey: "keys.action.escape", Group: GroupBasic},
	{ID: config.ActionReturn, LabelKey: "keys.action.return", Group: GroupBasic},
	{ID: config.ActionDelete, LabelKey: "keys.action.delete", Group: GroupBasic},
	{ID: config.ActionUp, LabelKey: "keys.action.up", Group: GroupBasic},
	{ID: config.ActionDown, LabelKey: "keys.action.down", Group: GroupBasic},
	{ID: config.ActionLeft, LabelKey: "keys.action.left", Group: GroupBasic},
	{ID: config.ActionRight, LabelKey: "keys.action.right", Group: GroupBasic},
	{ID: config.ActionPageUp, LabelKey: "keys.action.page_up", Group: GroupBasic},
	{ID: config.ActionPageDown, LabelKey: "keys.action.page_down", Group: GroupBasic},
	{ID: config.ActionCmdC, LabelKey: "keys.action.cmd_c", Group: GroupBasic},
	{ID: config.ActionCmdV, LabelKey: "keys.action.cmd_v", Group: GroupBasic},
	{ID: config.ActionCmdX, LabelKey: "keys.action.cmd_x", Group: GroupBasic},
	{ID: config.ActionCmdZ, LabelKey: "keys.action.cmd_z", Group: GroupBasic},
	{ID: config.ActionCmdShiftZ, LabelKey: "keys.action.cmd_shift_z", Group: GroupBasic},
	{ID: config.ActionCmdA, LabelKey: "keys.action.cmd_a", Group: GroupBasic},
	{ID: config.ActionCmdW, LabelKey: "keys.action.cmd_w", Group: GroupBasic},
	{ID: config.ActionCmdQ, LabelKey: "keys.action.cmd_q", Group: GroupBasic},
	{ID: config.ActionCmdS, LabelKey: "keys.action.cmd_s", Group: GroupBasic},
	{ID: config.ActionCmdF, LabelKey: "keys.action.cmd_f", Group: GroupBasic},

	// System & Media
	{ID: config.ActionShowDesktop, LabelKey: "keys.action.show_desktop", Group: GroupSystem},
	{ID: config.ActionMissionControl, LabelKey: "keys.action.mission_ctrl", Group: GroupSystem},
	{ID: config.ActionSpaceLeft, LabelKey: "keys.action.space_left", Group: GroupSystem},
	{ID: config.ActionSpaceRight, LabelKey: "keys.action.space_right", Group: GroupSystem},
	{ID: config.ActionLockScreen, LabelKey: "keys.action.lock_screen", Group: GroupSystem},
	{ID: config.ActionScreenshot, LabelKey: "keys.action.screenshot", Group: GroupSystem},
	{ID: config.ActionAppSwitcher, LabelKey: "keys.action.app_switcher", Group: GroupSystem},
	{ID: config.ActionContextMenu, LabelKey: "keys.action.context_menu", Group: GroupSystem},
	{ID: config.ActionPlayPause, LabelKey: "keys.action.play_pause", Group: GroupSystem},
	{ID: config.ActionVolumeUp, LabelKey: "keys.action.volume_up", Group: GroupSystem},
	{ID: config.ActionVolumeDown, LabelKey: "keys.action.volume_down", Group: GroupSystem},
	{ID: config.ActionVolumeMute, LabelKey: "keys.action.volume_mute", Group: GroupSystem},
	{ID: config.ActionPrevTrack, LabelKey: "keys.action.prev_track", Group: GroupSystem},
	{ID: config.ActionNextTrack, LabelKey: "keys.action.next_track", Group: GroupSystem},

	// Custom
	{ID: config.ActionCustomShortcut, LabelKey: "keys.action.custom_hotkey", Group: GroupCustom},
	{ID: config.ActionOpenApp, LabelKey: "keys.action.open_app", Group: GroupCustom},
}

// ActionCatalog returns all available actions ordered by group.
func ActionCatalog() []ActionMeta {
	out := make([]ActionMeta, len(actionCatalog))
	copy(out, actionCatalog)
	return out
}

// ActionsByGroup returns actions belonging to the specified ActionGroup.
func ActionsByGroup(group ActionGroup) []ActionMeta {
	var out []ActionMeta
	for _, item := range actionCatalog {
		if item.Group == group {
			out = append(out, item)
		}
	}
	return out
}

var actionIndexByID = func() map[config.ActionID]int {
	m := make(map[config.ActionID]int, len(actionCatalog))
	for i, item := range actionCatalog {
		m[item.ID] = i
	}
	return m
}()

// FindAction looks up metadata for a specific ActionID in O(1).
func FindAction(id config.ActionID) (ActionMeta, bool) {
	if idx, ok := actionIndexByID[id]; ok {
		return actionCatalog[idx], true
	}
	return ActionMeta{}, false
}
