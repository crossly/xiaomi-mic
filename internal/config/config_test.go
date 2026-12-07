package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"xiaomi-mic/internal/i18n"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()

	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("SchemaVersion = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
	}
	if cfg.Language != i18n.LangSystem {
		t.Fatalf("Language = %q, want %q", cfg.Language, i18n.LangSystem)
	}
	if cfg.ShowDockIcon {
		t.Fatal("ShowDockIcon should default to false")
	}
	if cfg.LaunchAtLogin {
		t.Fatal("LaunchAtLogin should default to false")
	}
	if cfg.OpenPanelAtLaunch {
		t.Fatal("OpenPanelAtLaunch should default to false")
	}
	if !cfg.AutoReconnect {
		t.Fatal("AutoReconnect should default to true")
	}
	if cfg.OutputVolumePercent != 100 {
		t.Fatalf("OutputVolumePercent = %d, want 100", cfg.OutputVolumePercent)
	}
	if cfg.VoiceKeyMode != VoiceKeyFn {
		t.Fatalf("VoiceKeyMode = %q, want %q", cfg.VoiceKeyMode, VoiceKeyFn)
	}

	expectedDefaults := map[string]ActionID{
		"up":          ActionUp,
		"down":        ActionDown,
		"left":        ActionLeft,
		"right":       ActionRight,
		"ok":          ActionReturn,
		"back":        ActionDelete,
		"home":        ActionShowDesktop,
		"menu":        ActionContextMenu,
		"tv":          ActionAppSwitcher,
		"power":       ActionEscape,
		"volume_up":   ActionVolumeUp,
		"volume_down": ActionVolumeDown,
	}
	for btn, want := range expectedDefaults {
		got, ok := cfg.ButtonBindings[btn][TriggerSingle]
		if !ok || got.Action != want {
			t.Errorf("default binding for %q = (%v, %v), want %q", btn, got, ok, want)
		}
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.json")

	want := DefaultConfig()
	want.Language = i18n.LangZhHans
	want.LaunchAtLogin = true
	want.ShowDockIcon = true
	want.OpenPanelAtLaunch = true
	want.AutoReconnect = false
	want.SelectedAudioDeviceUID = "BlackHole2ch_UID"
	want.OutputVolumePercent = 250
	want.LocalMonitorEnabled = true
	want.VoiceKeyMode = VoiceKeyLeftCommand
	want.VoiceFnTapMode = true
	want.CustomMappingEnabled = true
	want.ButtonBindings["ok"][TriggerDouble] = ButtonBinding{
		Action: ActionCustomShortcut,
		Shortcut: &CustomShortcut{
			KeyCode:   8,
			Modifiers: 0x100000,
			Label:     "⌘C",
		},
	}
	want.ButtonBindings["tv"][TriggerLong] = ButtonBinding{
		Action:  ActionOpenApp,
		AppPath: "/Applications/Safari.app",
	}
	want.SavedRemote = &SavedRemote{
		Model:        "RC003",
		Name:         "Xiaomi Bluetooth Remote 2 Pro",
		PeripheralID: "secret-uuid-1234",
	}

	if err := SaveTo(path, want); err != nil {
		t.Fatalf("SaveTo failed: %v", err)
	}

	// Ensure no leftover temp files remain.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir failed: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "config.json" {
		t.Fatalf("unexpected files in config dir: %v", entries)
	}

	got, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom failed: %v", err)
	}

	if got.Language != want.Language ||
		got.OutputVolumePercent != want.OutputVolumePercent ||
		got.VoiceKeyMode != want.VoiceKeyMode ||
		!got.VoiceFnTapMode ||
		!got.CustomMappingEnabled ||
		got.SelectedAudioDeviceUID != want.SelectedAudioDeviceUID {
		t.Fatalf("round-trip mismatch: got %+v, want %+v", got, want)
	}

	if got.ButtonBindings["ok"][TriggerDouble].Shortcut == nil ||
		got.ButtonBindings["ok"][TriggerDouble].Shortcut.Label != "⌘C" {
		t.Fatalf("custom shortcut lost in round-trip: %+v", got.ButtonBindings["ok"][TriggerDouble])
	}
	if got.ButtonBindings["tv"][TriggerLong].AppPath != "/Applications/Safari.app" {
		t.Fatalf("open_app binding lost in round-trip: %+v", got.ButtonBindings["tv"][TriggerLong])
	}

	if got.SavedRemote == nil {
		t.Fatal("SavedRemote lost in round-trip")
	}
	wantHash := HashIdentity("secret-uuid-1234")
	if got.SavedRemote.IdentifierHash != wantHash {
		t.Fatalf("IdentifierHash = %q, want %q", got.SavedRemote.IdentifierHash, wantHash)
	}
	if strings.Contains(got.SavedRemote.String(), "secret-uuid-1234") {
		t.Fatal("SavedRemote.String() leaked PeripheralID")
	}
}

func TestClamp(t *testing.T) {
	cfg := Config{
		SchemaVersion:       0,
		Language:            i18n.Lang("fr"),
		OutputVolumePercent: -50,
		VoiceKeyMode:        VoiceKeyMode("invalid"),
		ButtonBindings:      nil,
	}
	cfg.Clamp()

	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Errorf("SchemaVersion = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
	}
	if cfg.Language != i18n.LangSystem {
		t.Errorf("Language = %q, want %q", cfg.Language, i18n.LangSystem)
	}
	if cfg.OutputVolumePercent != 0 {
		t.Errorf("OutputVolumePercent = %d, want 0", cfg.OutputVolumePercent)
	}
	if cfg.VoiceKeyMode != VoiceKeyFn {
		t.Errorf("VoiceKeyMode = %q, want %q", cfg.VoiceKeyMode, VoiceKeyFn)
	}
	if len(cfg.ButtonBindings) == 0 {
		t.Error("Clamp should restore nil ButtonBindings to defaults")
	}

	cfg.OutputVolumePercent = 2500
	cfg.Clamp()
	if cfg.OutputVolumePercent != 1000 {
		t.Errorf("OutputVolumePercent = %d, want 1000", cfg.OutputVolumePercent)
	}
}

func TestLoadFromMissingAndCorrupt(t *testing.T) {
	dir := t.TempDir()

	// Missing file returns DefaultConfig and nil error.
	missing := filepath.Join(dir, "does-not-exist.json")
	cfg, err := LoadFrom(missing)
	if err != nil {
		t.Fatalf("LoadFrom missing returned error: %v", err)
	}
	if cfg.OutputVolumePercent != 100 || !cfg.AutoReconnect {
		t.Fatalf("expected DefaultConfig on missing file, got %+v", cfg)
	}

	// Corrupt JSON falls back to DefaultConfig and returns error.
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte(`{"outputVolumePercent": `), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	cfg, err = LoadFrom(corrupt)
	if err == nil {
		t.Fatal("expected error for corrupt JSON, got nil")
	}
	if cfg.OutputVolumePercent != 100 || len(cfg.ButtonBindings) == 0 {
		t.Fatalf("expected DefaultConfig fallback on corrupt JSON, got %+v", cfg)
	}

	// Migration from schemaVersion 0 preserves user fields and upgrades schemaVersion.
	legacy := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"schemaVersion":0,"outputVolumePercent":180,"language":"zh-Hans"}`), 0o600); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	cfg, err = LoadFrom(legacy)
	if err != nil {
		t.Fatalf("LoadFrom legacy failed: %v", err)
	}
	if cfg.SchemaVersion != CurrentSchemaVersion {
		t.Errorf("migrated SchemaVersion = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
	}
	if cfg.OutputVolumePercent != 180 || cfg.Language != i18n.LangZhHans {
		t.Errorf("migrated fields lost: %+v", cfg)
	}
}
