package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"xiaomi-mic/internal/i18n"
)

const CurrentSchemaVersion = 1

// VoiceKeyMode controls which key triggers voice input on macOS.
type VoiceKeyMode string

const (
	VoiceKeyFn           VoiceKeyMode = "fn"
	VoiceKeyLeftCommand  VoiceKeyMode = "left_command"
	VoiceKeyRightCommand VoiceKeyMode = "right_command"
	VoiceKeyLeftOption   VoiceKeyMode = "left_option"
	VoiceKeyRightOption  VoiceKeyMode = "right_option"
)

// ButtonTrigger defines a gesture trigger for a remote button.
type ButtonTrigger string

const (
	TriggerSingle ButtonTrigger = "single"
	TriggerDouble ButtonTrigger = "double"
	TriggerLong   ButtonTrigger = "long"
)

// ActionID identifies an action executed when a mapped remote button triggers.
type ActionID string

const (
	ActionDisabled       ActionID = "disabled"
	ActionEscape         ActionID = "escape"
	ActionReturn         ActionID = "return"
	ActionDelete         ActionID = "delete"
	ActionUp             ActionID = "up"
	ActionDown           ActionID = "down"
	ActionLeft           ActionID = "left"
	ActionRight          ActionID = "right"
	ActionPageUp         ActionID = "page_up"
	ActionPageDown       ActionID = "page_down"
	ActionCmdC           ActionID = "cmd_c"
	ActionCmdV           ActionID = "cmd_v"
	ActionCmdX           ActionID = "cmd_x"
	ActionCmdZ           ActionID = "cmd_z"
	ActionCmdShiftZ      ActionID = "cmd_shift_z"
	ActionCmdA           ActionID = "cmd_a"
	ActionCmdW           ActionID = "cmd_w"
	ActionCmdQ           ActionID = "cmd_q"
	ActionCmdS           ActionID = "cmd_s"
	ActionCmdF           ActionID = "cmd_f"
	ActionShowDesktop    ActionID = "show_desktop"
	ActionMissionControl ActionID = "mission_control"
	ActionSpaceLeft      ActionID = "space_left"
	ActionSpaceRight     ActionID = "space_right"
	ActionLockScreen     ActionID = "lock_screen"
	ActionScreenshot     ActionID = "screenshot"
	ActionAppSwitcher    ActionID = "app_switcher"
	ActionContextMenu    ActionID = "context_menu"
	ActionPlayPause      ActionID = "play_pause"
	ActionVolumeUp       ActionID = "volume_up"
	ActionVolumeDown     ActionID = "volume_down"
	ActionVolumeMute     ActionID = "volume_mute"
	ActionPrevTrack      ActionID = "prev_track"
	ActionNextTrack      ActionID = "next_track"
	ActionCustomShortcut ActionID = "custom_shortcut"
	ActionOpenApp        ActionID = "open_app"
)

// CustomShortcut holds a user-recorded macOS keyboard shortcut.
type CustomShortcut struct {
	KeyCode   uint16 `json:"keyCode"`
	Modifiers uint64 `json:"modifiers"`
	Label     string `json:"label"`
}

// ButtonBinding maps a remote button trigger to an action and optional payload.
type ButtonBinding struct {
	Action   ActionID        `json:"action"`
	Shortcut *CustomShortcut `json:"shortcut,omitempty"`
	AppPath  string          `json:"appPath,omitempty"`
}

// SavedRemote persists the user's paired/preferred Xiaomi remote.
// PeripheralID must never be logged; log IdentifierHash instead.
type SavedRemote struct {
	Model          string `json:"model"`
	Name           string `json:"name"`
	IdentifierHash string `json:"identifierHash"`
	PeripheralID   string `json:"peripheralId,omitempty"`
}

// String redacts PeripheralID so logs never expose raw device identifiers.
func (r SavedRemote) String() string {
	return fmt.Sprintf("SavedRemote{Model:%q, Name:%q, IdentifierHash:%q}", r.Model, r.Name, r.IdentifierHash)
}

// Config holds all persistent application settings.
type Config struct {
	SchemaVersion          int                                        `json:"schemaVersion"`
	Language               i18n.Lang                                  `json:"language"`
	LaunchAtLogin          bool                                       `json:"launchAtLogin"`
	ShowDockIcon           bool                                       `json:"showDockIcon"`
	OpenPanelAtLaunch      bool                                       `json:"openPanelAtLaunch"`
	AutoReconnect          bool                                       `json:"autoReconnect"`
	SelectedAudioDeviceUID            string                                     `json:"selectedAudioDeviceUid,omitempty"`
	VirtualDriverAutoInstallDismissed bool                                       `json:"virtualDriverAutoInstallDismissed,omitempty"`
	OutputVolumePercent               int                                        `json:"outputVolumePercent"`
	LocalMonitorEnabled    bool                                       `json:"localMonitorEnabled"`
	VoiceKeyMode           VoiceKeyMode                               `json:"voiceKeyMode"`
	VoiceFnTapMode         bool                                       `json:"voiceFnTapMode"`
	CustomMappingEnabled   bool                                       `json:"customMappingEnabled"`
	ButtonBindings         map[string]map[ButtonTrigger]ButtonBinding `json:"buttonBindings"`
	SavedRemote            *SavedRemote                               `json:"savedRemote,omitempty"`
}

// DefaultConfig returns a fresh Config initialized with sensible defaults.
func DefaultConfig() Config {
	cfg := Config{
		SchemaVersion:        CurrentSchemaVersion,
		Language:             i18n.LangSystem,
		LaunchAtLogin:        false,
		ShowDockIcon:         false,
		OpenPanelAtLaunch:    false,
		AutoReconnect:        true,
		OutputVolumePercent:  100,
		LocalMonitorEnabled:  false,
		VoiceKeyMode:         VoiceKeyFn,
		VoiceFnTapMode:       false,
		CustomMappingEnabled: false,
	}
	cfg.ResetBindings()
	return cfg
}

// DefaultButtonBindings returns the default single-press mapping for all 12 remote buttons.
func DefaultButtonBindings() map[string]map[ButtonTrigger]ButtonBinding {
	defaults := map[string]ActionID{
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
	out := make(map[string]map[ButtonTrigger]ButtonBinding, len(defaults))
	for btn, act := range defaults {
		out[btn] = map[ButtonTrigger]ButtonBinding{
			TriggerSingle: {Action: act},
		}
	}
	return out
}

// ResetBindings restores ButtonBindings to the factory default mapping.
func (c *Config) ResetBindings() {
	c.ButtonBindings = DefaultButtonBindings()
}

// Clamp validates and normalizes all config fields into valid bounds.
func (c *Config) Clamp() {
	if c.SchemaVersion < CurrentSchemaVersion {
		c.SchemaVersion = CurrentSchemaVersion
	}

	switch c.Language {
	case i18n.LangSystem, i18n.LangZhHans, i18n.LangEn:
	default:
		c.Language = i18n.LangSystem
	}

	if c.OutputVolumePercent < 0 {
		c.OutputVolumePercent = 0
	} else if c.OutputVolumePercent > 1000 {
		c.OutputVolumePercent = 1000
	}

	switch c.VoiceKeyMode {
	case VoiceKeyFn, VoiceKeyLeftCommand, VoiceKeyRightCommand, VoiceKeyLeftOption, VoiceKeyRightOption:
	default:
		c.VoiceKeyMode = VoiceKeyFn
	}

	if c.ButtonBindings == nil {
		c.ResetBindings()
	}

	if c.SavedRemote != nil && c.SavedRemote.PeripheralID != "" && c.SavedRemote.IdentifierHash == "" {
		c.SavedRemote.IdentifierHash = HashIdentity(c.SavedRemote.PeripheralID)
	}
}

// HashIdentity returns the lowercase SHA-256 hex digest of a raw identifier string.
func HashIdentity(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// DefaultPath returns the canonical macOS config file path:
// ~/Library/Application Support/XiaomiMic/config.json.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, "Library", "Application Support", "XiaomiMic", "config.json"), nil
}

// Load reads config from the default macOS Application Support path.
func Load() (Config, error) {
	path, err := DefaultPath()
	if err != nil {
		return DefaultConfig(), err
	}
	return LoadFrom(path)
}

// Save writes config atomically to the default macOS Application Support path.
func Save(cfg Config) error {
	path, err := DefaultPath()
	if err != nil {
		return err
	}
	return SaveTo(path, cfg)
}

// LoadFrom reads config from path. If the file does not exist, it returns DefaultConfig() and nil.
// If the file contains invalid JSON, it falls back to DefaultConfig() and returns the decode error.
func LoadFrom(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return DefaultConfig(), fmt.Errorf("read config %q: %w", path, err)
	}

	cfg := DefaultConfig()
	if len(data) == 0 {
		return cfg, fmt.Errorf("parse config %q: empty file", path)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), fmt.Errorf("parse config %q: %w", path, err)
	}

	migrate(&cfg)
	cfg.Clamp()
	return cfg, nil
}

// SaveTo writes cfg atomically to path using a temporary file in the same directory and rename.
func SaveTo(path string, cfg Config) error {
	cfg.Clamp()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir %q: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmpFile, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp config file: %w", err)
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("chmod temp config file: %w", err)
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("sync temp config file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp config file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace config file %q: %w", path, err)
	}
	cleanup = false
	return nil
}

func migrate(cfg *Config) {
	if cfg.SchemaVersion < CurrentSchemaVersion {
		cfg.SchemaVersion = CurrentSchemaVersion
	}
}
