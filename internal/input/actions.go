package input

import "xiaomi-mic/internal/config"

// macOS CGEventFlags bitmasks matching <CoreGraphics/CGEventTypes.h> / <IOKit/hidsystem/IOLLEvent.h>.
const (
	ModShift   uint64 = 0x00020000 // kCGEventFlagMaskShift
	ModControl uint64 = 0x00040000 // kCGEventFlagMaskControl
	ModOption  uint64 = 0x00080000 // kCGEventFlagMaskAlternate
	ModCommand uint64 = 0x00100000 // kCGEventFlagMaskCommand
	ModFn      uint64 = 0x00800000 // kCGEventFlagMaskSecondaryFn
)

// macOS virtual keycodes (<HIToolbox/Events.h>).
const (
	KeyCodeA            uint16 = 0
	KeyCodeS            uint16 = 1
	KeyCodeF            uint16 = 3
	KeyCodeZ            uint16 = 6
	KeyCodeX            uint16 = 7
	KeyCodeC            uint16 = 8
	KeyCodeV            uint16 = 9
	KeyCodeQ            uint16 = 12
	KeyCodeW            uint16 = 13
	KeyCode3            uint16 = 20
	KeyCodeReturn       uint16 = 36
	KeyCodeTab          uint16 = 48
	KeyCodeDelete       uint16 = 51
	KeyCodeEscape       uint16 = 53
	KeyCodeRightCommand uint16 = 54
	KeyCodeLeftCommand  uint16 = 55
	KeyCodeLeftOption   uint16 = 58
	KeyCodeRightOption  uint16 = 61
	KeyCodeFn           uint16 = 63
	KeyCodeF11          uint16 = 103
	KeyCodeF10          uint16 = 109
	KeyCodePageUp       uint16 = 116
	KeyCodePageDown     uint16 = 121
	KeyCodeLeft         uint16 = 123
	KeyCodeRight        uint16 = 124
	KeyCodeDown         uint16 = 125
	KeyCodeUp           uint16 = 126
)

// macOS NX_KEYTYPE_* system-defined media key codes (<IOKit/hidsystem/ev_keymap.h>).
const (
	MediaVolumeUp   int = 0  // NX_KEYTYPE_SOUND_UP
	MediaVolumeDown int = 1  // NX_KEYTYPE_SOUND_DOWN
	MediaMute       int = 7  // NX_KEYTYPE_MUTE
	MediaPlayPause  int = 16 // NX_KEYTYPE_PLAY
	MediaNextTrack  int = 17 // NX_KEYTYPE_NEXT
	MediaPrevTrack  int = 18 // NX_KEYTYPE_PREVIOUS
)

// SyntheticUserData tags all synthetic CGEvents emitted by xiaomi-mic ("XMIC").
const SyntheticUserData int64 = 0x584D4943

// EventKind identifies how an action is executed.
type EventKind string

const (
	EventDisabled EventKind = "disabled"
	EventKeyCombo EventKind = "key_combo"
	EventMediaKey EventKind = "media_key"
	EventOpenApp  EventKind = "open_app"
)

// EventSpec describes the resolved macOS input event or app launch for a ButtonBinding.
type EventSpec struct {
	Kind      EventKind
	KeyCode   uint16
	Modifiers uint64
	MediaKey  int
	AppPath   string
}

var staticActionSpecs = map[config.ActionID]EventSpec{
	config.ActionDisabled:       {Kind: EventDisabled},
	config.ActionEscape:         {Kind: EventKeyCombo, KeyCode: KeyCodeEscape},
	config.ActionReturn:         {Kind: EventKeyCombo, KeyCode: KeyCodeReturn},
	config.ActionDelete:         {Kind: EventKeyCombo, KeyCode: KeyCodeDelete},
	config.ActionUp:             {Kind: EventKeyCombo, KeyCode: KeyCodeUp},
	config.ActionDown:           {Kind: EventKeyCombo, KeyCode: KeyCodeDown},
	config.ActionLeft:           {Kind: EventKeyCombo, KeyCode: KeyCodeLeft},
	config.ActionRight:          {Kind: EventKeyCombo, KeyCode: KeyCodeRight},
	config.ActionPageUp:         {Kind: EventKeyCombo, KeyCode: KeyCodePageUp},
	config.ActionPageDown:       {Kind: EventKeyCombo, KeyCode: KeyCodePageDown},
	config.ActionCmdC:           {Kind: EventKeyCombo, KeyCode: KeyCodeC, Modifiers: ModCommand},
	config.ActionCmdV:           {Kind: EventKeyCombo, KeyCode: KeyCodeV, Modifiers: ModCommand},
	config.ActionCmdX:           {Kind: EventKeyCombo, KeyCode: KeyCodeX, Modifiers: ModCommand},
	config.ActionCmdZ:           {Kind: EventKeyCombo, KeyCode: KeyCodeZ, Modifiers: ModCommand},
	config.ActionCmdShiftZ:      {Kind: EventKeyCombo, KeyCode: KeyCodeZ, Modifiers: ModCommand | ModShift},
	config.ActionCmdA:           {Kind: EventKeyCombo, KeyCode: KeyCodeA, Modifiers: ModCommand},
	config.ActionCmdW:           {Kind: EventKeyCombo, KeyCode: KeyCodeW, Modifiers: ModCommand},
	config.ActionCmdQ:           {Kind: EventKeyCombo, KeyCode: KeyCodeQ, Modifiers: ModCommand},
	config.ActionCmdS:           {Kind: EventKeyCombo, KeyCode: KeyCodeS, Modifiers: ModCommand},
	config.ActionCmdF:           {Kind: EventKeyCombo, KeyCode: KeyCodeF, Modifiers: ModCommand},
	config.ActionShowDesktop:    {Kind: EventKeyCombo, KeyCode: KeyCodeF11, Modifiers: ModFn},
	config.ActionMissionControl: {Kind: EventKeyCombo, KeyCode: KeyCodeUp, Modifiers: ModControl},
	config.ActionSpaceLeft:      {Kind: EventKeyCombo, KeyCode: KeyCodeLeft, Modifiers: ModControl},
	config.ActionSpaceRight:     {Kind: EventKeyCombo, KeyCode: KeyCodeRight, Modifiers: ModControl},
	config.ActionLockScreen:     {Kind: EventKeyCombo, KeyCode: KeyCodeQ, Modifiers: ModControl | ModCommand},
	config.ActionScreenshot:     {Kind: EventKeyCombo, KeyCode: KeyCode3, Modifiers: ModShift | ModCommand},
	config.ActionAppSwitcher:    {Kind: EventKeyCombo, KeyCode: KeyCodeTab, Modifiers: ModCommand},
	config.ActionContextMenu:    {Kind: EventKeyCombo, KeyCode: KeyCodeF10, Modifiers: ModShift},
	config.ActionPlayPause:      {Kind: EventMediaKey, MediaKey: MediaPlayPause},
	config.ActionVolumeUp:       {Kind: EventMediaKey, MediaKey: MediaVolumeUp},
	config.ActionVolumeDown:     {Kind: EventMediaKey, MediaKey: MediaVolumeDown},
	config.ActionVolumeMute:     {Kind: EventMediaKey, MediaKey: MediaMute},
	config.ActionPrevTrack:      {Kind: EventMediaKey, MediaKey: MediaPrevTrack},
	config.ActionNextTrack:      {Kind: EventMediaKey, MediaKey: MediaNextTrack},
}

// ResolveAction maps a ButtonBinding into an executable EventSpec.
// Returns (spec, true) for valid actions (including ActionDisabled) and (_, false)
// for unknown actions or custom actions missing required payloads.
func ResolveAction(binding config.ButtonBinding) (EventSpec, bool) {
	switch binding.Action {
	case config.ActionCustomShortcut:
		if binding.Shortcut == nil {
			return EventSpec{}, false
		}
		return EventSpec{
			Kind:      EventKeyCombo,
			KeyCode:   binding.Shortcut.KeyCode,
			Modifiers: binding.Shortcut.Modifiers,
		}, true
	case config.ActionOpenApp:
		if binding.AppPath == "" {
			return EventSpec{}, false
		}
		return EventSpec{
			Kind:    EventOpenApp,
			AppPath: binding.AppPath,
		}, true
	default:
		spec, ok := staticActionSpecs[binding.Action]
		return spec, ok
	}
}

// VoiceModifierSpec returns the macOS virtual keycode and CGEventFlag mask
// corresponding to a VoiceKeyMode.
func VoiceModifierSpec(mode config.VoiceKeyMode) (keyCode uint16, flag uint64, ok bool) {
	switch mode {
	case config.VoiceKeyFn:
		return KeyCodeFn, ModFn, true
	case config.VoiceKeyLeftCommand:
		return KeyCodeLeftCommand, ModCommand, true
	case config.VoiceKeyRightCommand:
		return KeyCodeRightCommand, ModCommand, true
	case config.VoiceKeyLeftOption:
		return KeyCodeLeftOption, ModOption, true
	case config.VoiceKeyRightOption:
		return KeyCodeRightOption, ModOption, true
	default:
		return 0, 0, false
	}
}
