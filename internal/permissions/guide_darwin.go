//go:build darwin && cgo

package permissions

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	mygoi18n "github.com/egoist/mygo/i18n"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/plugins/permissionflow"

	"xiaomi-mic/internal/i18n"
)

var (
	syncedLocale  atomic.Pointer[string]
	mygoLangsOnce sync.Once
)

func toPermissionFlowKind(kind Kind) (permissionflow.Permission, bool) {
	switch kind {
	case KindBluetooth:
		return permissionflow.Bluetooth, true
	case KindInputMonitoring:
		return permissionflow.InputMonitoring, true
	case KindAccessibility:
		return permissionflow.Accessibility, true
	case KindMicrophone:
		return permissionflow.Microphone, true
	default:
		return "", false
	}
}

// resolveAppBundlePath locates the enclosing *.app bundle by walking up from exePath,
// or returns the cleaned exePath if the executable is not inside a .app bundle.
func resolveAppBundlePath(exePath string) string {
	clean := filepath.Clean(exePath)
	if clean == "." || clean == "" {
		return ""
	}
	dir := clean
	for {
		if strings.HasSuffix(strings.ToLower(dir), ".app") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return clean
}

func currentAppPath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("permissions: locate executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	return resolveAppBundlePath(exe), nil
}

// SyncMygoLocale synchronizes mygo's locale (used by permissionflow's floating
// drag-helper panel and native controls) with XiaomiMic's resolved language.
func SyncMygoLocale(lang i18n.Lang) {
	tag := "en"
	if i18n.Resolve(lang) == i18n.LangZhHans {
		tag = "zh-Hans"
	}
	syncedLocale.Store(&tag)
	mygoi18n.SetLocaleFunc(func() string {
		if p := syncedLocale.Load(); p != nil && *p != "" {
			return *p
		}
		if mygo.App.IsReady() {
			return mygo.App.Locale()
		}
		return "en"
	})
	if mygo.App.IsReady() {
		mygoLangsOnce.Do(func() {
			mygo.App.SetLanguages("en", "zh-Hans")
		})
		mygo.App.SetLocale(tag)
	}
}

// RevealAppInFinder locates the current .app bundle (or executable when unbundled)
// and selects it in macOS Finder.
func RevealAppInFinder() error {
	appPath, err := currentAppPath()
	if err != nil {
		return err
	}
	if err := exec.Command("open", "-R", appPath).Run(); err != nil {
		return fmt.Errorf("permissions: reveal app in Finder: %w", err)
	}
	return nil
}

// Guide runs an interactive macOS authorization flow for kind.
//
// When a permission is not yet determined (Microphone, Input Monitoring, or
// Accessibility), it first triggers the native system prompt/registration so
// the app appears in System Settings. If still not granted, it invokes
// permissionflow.Guide to open System Settings and float the draggable app
// card beneath it until granted, dismissed, or cancelled.
//
// Guide blocks while waiting and must NOT be called from the main thread.
func Guide(ctx context.Context, kind Kind, appName string) (Status, error) {
	pfPerm, ok := toPermissionFlowKind(kind)
	if !ok {
		return StatusUnavailable, fmt.Errorf("permissions: unknown permission kind %q", kind)
	}

	if st := Probe().StatusFor(kind); st == StatusGranted {
		return StatusGranted, nil
	} else if st == StatusNotDetermined && (kind == KindMicrophone || kind == KindInputMonitoring || kind == KindAccessibility) {
		_ = Request(kind)
		if after := Probe().StatusFor(kind); after == StatusGranted {
			return StatusGranted, nil
		}
	}

	if err := ctx.Err(); err != nil {
		return Probe().StatusFor(kind), err
	}

	if strings.TrimSpace(appName) == "" {
		appName = "XiaomiMic"
	}
	opts := permissionflow.GuideOptions{
		Name: appName,
	}
	if appPath, err := currentAppPath(); err == nil && appPath != "" {
		opts.App = appPath
	}

	_, guideErr := permissionflow.Guide(ctx, pfPerm, opts)
	verified := Probe().StatusFor(kind)
	if verified == StatusGranted {
		return StatusGranted, nil
	}
	return verified, guideErr
}
