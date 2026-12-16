package audio

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createFakeDriverBundle(t *testing.T, root string) string {
	t.Helper()
	drv := filepath.Join(root, XiaomiMicDriverBundleName)
	if err := os.MkdirAll(filepath.Join(drv, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatalf("mkdir driver: %v", err)
	}
	if err := os.WriteFile(filepath.Join(drv, "Contents", "Info.plist"), []byte("<plist/>"), 0o644); err != nil {
		t.Fatalf("write plist: %v", err)
	}
	if err := os.WriteFile(filepath.Join(drv, "Contents", "MacOS", "XiaomiMicAudio"), []byte("bin"), 0o755); err != nil {
		t.Fatalf("write bin: %v", err)
	}
	return drv
}

func TestClassifyXiaomiMic2chPriority(t *testing.T) {
	kind, isVirt, isRec := ClassifyVirtualChannel(XiaomiMicDriverUID, XiaomiMicDriverName, TransportTypeUSB, 2, 2)
	if kind != ChannelXiaomiMic2ch || !isVirt || !isRec {
		t.Fatalf("expected ChannelXiaomiMic2ch virtual recommended, got (%q, %v, %v)", kind, isVirt, isRec)
	}

	devices := []DeviceInfo{
		{UID: "BlackHole2ch_UID", Name: "BlackHole 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelBlackHole2ch},
		{UID: "MiRemoteV2ch_UID", Name: "MiRemoteV 2ch", OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelMiRemoteV2ch},
		{UID: XiaomiMicDriverUID, Name: XiaomiMicDriverName, OutputChannels: 2, InputChannels: 2, IsVirtual: true, IsRecommended: true, ChannelKind: ChannelXiaomiMic2ch},
	}
	SortOutputDevices(devices)
	if devices[0].UID != XiaomiMicDriverUID {
		t.Fatalf("expected XiaomiMic2ch_UID sorted first, got %s", devices[0].UID)
	}
	pref := FindPreferredVirtualDevice(devices)
	if pref == nil || pref.UID != XiaomiMicDriverUID {
		t.Fatalf("expected FindPreferredVirtualDevice to pick XiaomiMic2ch_UID, got %+v", pref)
	}
}

func TestDetectBundledDriverAndScripts(t *testing.T) {
	tmp := t.TempDir()
	appMacOS := filepath.Join(tmp, "XiaomiMic.app", "Contents", "MacOS")
	appRes := filepath.Join(tmp, "XiaomiMic.app", "Contents", "Resources")
	halDir := filepath.Join(tmp, "HAL")
	if err := os.MkdirAll(appMacOS, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(halDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bundled := createFakeDriverBundle(t, appRes)
	execPath := filepath.Join(appMacOS, "XiaomiMic")

	info := DetectBundledDriver(execPath, halDir)
	if !info.BundledAvailable || info.BundledPath != bundled {
		t.Fatalf("expected bundled driver at %s, got %+v", bundled, info)
	}
	if info.InstalledOnDisk {
		t.Fatalf("expected InstalledOnDisk=false before install")
	}

	installScript, err := BuildInstallDriverScript(bundled, halDir)
	if err != nil {
		t.Fatalf("BuildInstallDriverScript failed: %v", err)
	}
	for _, want := range []string{"/usr/bin/ditto", "chown -R root:wheel", "restart_coreaudiod", "XiaomiMicAudio.driver"} {
		if !strings.Contains(installScript, want) {
			t.Fatalf("install script missing %q:\n%s", want, installScript)
		}
	}

	uninstallScript := BuildUninstallDriverScript(halDir)
	for _, want := range []string{"rm -rf", "restart_coreaudiod", "XiaomiMicAudio.driver"} {
		if !strings.Contains(uninstallScript, want) {
			t.Fatalf("uninstall script missing %q:\n%s", want, uninstallScript)
		}
	}

	// Simulate installed on disk.
	createFakeDriverBundle(t, halDir)
	info2 := DetectBundledDriver(execPath, halDir)
	if !info2.InstalledOnDisk {
		t.Fatalf("expected InstalledOnDisk=true after install")
	}
}

func TestDriverInstallerInstallAndCancel(t *testing.T) {
	tmp := t.TempDir()
	bundled := createFakeDriverBundle(t, tmp)
	halDir := filepath.Join(tmp, "HAL")

	var ranScript, ranPrompt string
	inst := &DriverInstaller{
		HALDir: halDir,
		Run: func(_ context.Context, script, prompt string) error {
			ranScript = script
			ranPrompt = prompt
			return nil
		},
	}
	if err := inst.Install(context.Background(), bundled, "Authorize install"); err != nil {
		t.Fatalf("Install failed: %v", err)
	}
	if !strings.Contains(ranScript, bundled) || ranPrompt != "Authorize install" {
		t.Fatalf("unexpected script/prompt: prompt=%q", ranPrompt)
	}

	inst.Run = func(context.Context, string, string) error {
		return ErrDriverInstallCanceled
	}
	if err := inst.Install(context.Background(), bundled, "p"); !errors.Is(err, ErrDriverInstallCanceled) {
		t.Fatalf("expected ErrDriverInstallCanceled, got %v", err)
	}
	if err := inst.Install(context.Background(), filepath.Join(tmp, "missing.driver"), "p"); !errors.Is(err, ErrBundledDriverMissing) {
		t.Fatalf("expected ErrBundledDriverMissing, got %v", err)
	}
}
