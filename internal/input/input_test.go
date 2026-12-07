package input

import (
	"errors"
	"testing"

	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/keymap"
)

func TestResolveActionAllCatalogActions(t *testing.T) {
	catalog := keymap.ActionCatalog()
	if len(catalog) != 36 {
		t.Fatalf("expected 36 actions in ActionCatalog, got %d", len(catalog))
	}

	for _, meta := range catalog {
		binding := config.ButtonBinding{Action: meta.ID}
		switch meta.ID {
		case config.ActionCustomShortcut:
			binding.Shortcut = &config.CustomShortcut{
				KeyCode:   KeyCodeC,
				Modifiers: ModCommand | ModShift,
				Label:     "Cmd+Shift+C",
			}
		case config.ActionOpenApp:
			binding.AppPath = "/System/Applications/Notes.app"
		}

		spec, ok := ResolveAction(binding)
		if !ok {
			t.Errorf("ResolveAction(%q) returned ok=false", meta.ID)
			continue
		}

		switch meta.ID {
		case config.ActionDisabled:
			if spec.Kind != EventDisabled {
				t.Errorf("%s: got kind %q, want %q", meta.ID, spec.Kind, EventDisabled)
			}
		case config.ActionOpenApp:
			if spec.Kind != EventOpenApp || spec.AppPath != binding.AppPath {
				t.Errorf("%s: got %+v", meta.ID, spec)
			}
		case config.ActionPlayPause, config.ActionVolumeUp, config.ActionVolumeDown,
			config.ActionVolumeMute, config.ActionPrevTrack, config.ActionNextTrack:
			if spec.Kind != EventMediaKey {
				t.Errorf("%s: got kind %q, want %q", meta.ID, spec.Kind, EventMediaKey)
			}
		default:
			if spec.Kind != EventKeyCombo {
				t.Errorf("%s: got kind %q, want %q", meta.ID, spec.Kind, EventKeyCombo)
			}
		}
	}
}

func TestResolveActionSpecificKeyCodes(t *testing.T) {
	cases := []struct {
		action config.ActionID
		want   EventSpec
	}{
		{config.ActionEscape, EventSpec{Kind: EventKeyCombo, KeyCode: 53}},
		{config.ActionReturn, EventSpec{Kind: EventKeyCombo, KeyCode: 36}},
		{config.ActionDelete, EventSpec{Kind: EventKeyCombo, KeyCode: 51}},
		{config.ActionShowDesktop, EventSpec{Kind: EventKeyCombo, KeyCode: 103, Modifiers: ModFn}},
		{config.ActionMissionControl, EventSpec{Kind: EventKeyCombo, KeyCode: 126, Modifiers: ModControl}},
		{config.ActionSpaceLeft, EventSpec{Kind: EventKeyCombo, KeyCode: 123, Modifiers: ModControl}},
		{config.ActionSpaceRight, EventSpec{Kind: EventKeyCombo, KeyCode: 124, Modifiers: ModControl}},
		{config.ActionLockScreen, EventSpec{Kind: EventKeyCombo, KeyCode: 12, Modifiers: ModControl | ModCommand}},
		{config.ActionScreenshot, EventSpec{Kind: EventKeyCombo, KeyCode: 20, Modifiers: ModShift | ModCommand}},
		{config.ActionAppSwitcher, EventSpec{Kind: EventKeyCombo, KeyCode: 48, Modifiers: ModCommand}},
		{config.ActionContextMenu, EventSpec{Kind: EventKeyCombo, KeyCode: 109, Modifiers: ModShift}},
		{config.ActionCmdShiftZ, EventSpec{Kind: EventKeyCombo, KeyCode: 6, Modifiers: ModCommand | ModShift}},
		{config.ActionVolumeUp, EventSpec{Kind: EventMediaKey, MediaKey: 0}},
		{config.ActionVolumeDown, EventSpec{Kind: EventMediaKey, MediaKey: 1}},
		{config.ActionVolumeMute, EventSpec{Kind: EventMediaKey, MediaKey: 7}},
		{config.ActionPlayPause, EventSpec{Kind: EventMediaKey, MediaKey: 16}},
		{config.ActionNextTrack, EventSpec{Kind: EventMediaKey, MediaKey: 17}},
		{config.ActionPrevTrack, EventSpec{Kind: EventMediaKey, MediaKey: 18}},
	}

	for _, tc := range cases {
		got, ok := ResolveAction(config.ButtonBinding{Action: tc.action})
		if !ok {
			t.Fatalf("ResolveAction(%q) failed", tc.action)
		}
		if got != tc.want {
			t.Errorf("ResolveAction(%q) = %+v, want %+v", tc.action, got, tc.want)
		}
	}
}

func TestResolveActionInvalidPayloads(t *testing.T) {
	if _, ok := ResolveAction(config.ButtonBinding{Action: config.ActionCustomShortcut}); ok {
		t.Fatal("expected custom_shortcut without Shortcut to return ok=false")
	}
	if _, ok := ResolveAction(config.ButtonBinding{Action: config.ActionOpenApp}); ok {
		t.Fatal("expected open_app without AppPath to return ok=false")
	}
	if _, ok := ResolveAction(config.ButtonBinding{Action: config.ActionID("nonexistent")}); ok {
		t.Fatal("expected unknown action to return ok=false")
	}
}

func TestVoiceModifierSpec(t *testing.T) {
	tests := []struct {
		mode     config.VoiceKeyMode
		wantCode uint16
		wantFlag uint64
		wantOK   bool
	}{
		{config.VoiceKeyFn, 63, ModFn, true},
		{config.VoiceKeyLeftCommand, 55, ModCommand, true},
		{config.VoiceKeyRightCommand, 54, ModCommand, true},
		{config.VoiceKeyLeftOption, 58, ModOption, true},
		{config.VoiceKeyRightOption, 61, ModOption, true},
		{config.VoiceKeyMode("unknown"), 0, 0, false},
	}

	for _, tc := range tests {
		code, flag, ok := VoiceModifierSpec(tc.mode)
		if ok != tc.wantOK || code != tc.wantCode || flag != tc.wantFlag {
			t.Errorf("VoiceModifierSpec(%q) = (%d, 0x%X, %v), want (%d, 0x%X, %v)",
				tc.mode, code, flag, ok, tc.wantCode, tc.wantFlag, tc.wantOK)
		}
	}
}

func TestInjectorExecuteGuards(t *testing.T) {
	untrusted := &Injector{trustCheck: func() bool { return false }}

	if err := untrusted.Execute(config.ButtonBinding{Action: config.ActionDisabled}); err != nil {
		t.Fatalf("ActionDisabled should succeed without accessibility: %v", err)
	}

	err := untrusted.Execute(config.ButtonBinding{Action: config.ActionReturn})
	if !errors.Is(err, ErrAccessibilityNotTrusted) {
		t.Fatalf("expected ErrAccessibilityNotTrusted for key combo, got %v", err)
	}

	err = untrusted.Execute(config.ButtonBinding{Action: config.ActionVolumeUp})
	if !errors.Is(err, ErrAccessibilityNotTrusted) {
		t.Fatalf("expected ErrAccessibilityNotTrusted for media key, got %v", err)
	}

	if err := untrusted.Execute(config.ButtonBinding{Action: config.ActionID("bogus")}); err == nil {
		t.Fatal("expected error for unknown action")
	}
}
