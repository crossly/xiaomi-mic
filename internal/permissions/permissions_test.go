package permissions

import (
	"slices"
	"testing"
	"time"

	mygoi18n "github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/plugins/permissionflow"

	"xiaomi-mic/internal/i18n"
)

func TestSnapshotHelpers(t *testing.T) {
	allCore := Snapshot{
		Bluetooth:       StatusGranted,
		InputMonitoring: StatusGranted,
		Accessibility:   StatusGranted,
		Microphone:      StatusNotDetermined,
		CheckedAt:       time.Now(),
	}
	if !allCore.AllCoreGranted() {
		t.Fatal("expected AllCoreGranted() to be true")
	}
	if !allCore.CanMapButtons() {
		t.Fatal("expected CanMapButtons() to be true")
	}
	if got := allCore.MissingCount(); got != 1 {
		t.Fatalf("MissingCount() = %d, want 1", got)
	}

	allFour := allCore
	allFour.Microphone = StatusGranted
	if got := allFour.MissingCount(); got != 0 {
		t.Fatalf("MissingCount() = %d, want 0", got)
	}

	noBT := Snapshot{
		Bluetooth:       StatusDenied,
		InputMonitoring: StatusGranted,
		Accessibility:   StatusGranted,
		Microphone:      StatusRestricted,
	}
	if noBT.AllCoreGranted() {
		t.Fatal("expected AllCoreGranted() false when Bluetooth is denied")
	}
	if !noBT.CanMapButtons() {
		t.Fatal("expected CanMapButtons() true when InputMonitoring and Accessibility are granted")
	}
	if got := noBT.MissingCount(); got != 2 {
		t.Fatalf("MissingCount() = %d, want 2", got)
	}

	if got := noBT.StatusFor(KindBluetooth); got != StatusDenied {
		t.Fatalf("StatusFor(Bluetooth) = %q, want %q", got, StatusDenied)
	}
	if got := noBT.StatusFor(KindInputMonitoring); got != StatusGranted {
		t.Fatalf("StatusFor(InputMonitoring) = %q, want %q", got, StatusGranted)
	}
	if got := noBT.StatusFor(KindAccessibility); got != StatusGranted {
		t.Fatalf("StatusFor(Accessibility) = %q, want %q", got, StatusGranted)
	}
	if got := noBT.StatusFor(KindMicrophone); got != StatusRestricted {
		t.Fatalf("StatusFor(Microphone) = %q, want %q", got, StatusRestricted)
	}
	if got := noBT.StatusFor(Kind("other")); got != StatusUnavailable {
		t.Fatalf("StatusFor(other) = %q, want %q", got, StatusUnavailable)
	}
}

func TestSettingsURL(t *testing.T) {
	want := map[Kind]string{
		KindBluetooth:       "x-apple.systempreferences:com.apple.preference.security?Privacy_Bluetooth",
		KindInputMonitoring: "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent",
		KindAccessibility:   "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
		KindMicrophone:      "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone",
	}
	for kind, wantURL := range want {
		if got := SettingsURL(kind); got != wantURL {
			t.Errorf("SettingsURL(%q) = %q, want %q", kind, got, wantURL)
		}
	}
	if got := SettingsURL(Kind("unknown")); got != "" {
		t.Errorf("SettingsURL(unknown) = %q, want empty", got)
	}
	if BluetoothSettingsURL != "x-apple.systempreferences:com.apple.BluetoothSettings" {
		t.Errorf("BluetoothSettingsURL = %q, unexpected", BluetoothSettingsURL)
	}
	if BluetoothSettingsURL == SettingsURL(KindBluetooth) {
		t.Errorf("BluetoothSettingsURL must be distinct from Privacy_Bluetooth URL")
	}
}

func TestProbeReadOnly(t *testing.T) {
	validStatuses := []Status{
		StatusGranted,
		StatusDenied,
		StatusNotDetermined,
		StatusRestricted,
		StatusUnavailable,
	}

	snap := Probe()
	if snap.CheckedAt.IsZero() {
		t.Fatal("expected CheckedAt to be populated")
	}
	for _, kind := range []Kind{KindBluetooth, KindInputMonitoring, KindAccessibility, KindMicrophone} {
		st := snap.StatusFor(kind)
		if !slices.Contains(validStatuses, st) {
			t.Fatalf("Probe() returned invalid status %q for %q", st, kind)
		}
	}
}

func TestResolveAppBundlePathAndPermissionMapping(t *testing.T) {
	if got := resolveAppBundlePath("/Applications/XiaomiMic.app/Contents/MacOS/XiaomiMic"); got != "/Applications/XiaomiMic.app" {
		t.Fatalf("resolveAppBundlePath(bundled) = %q, want /Applications/XiaomiMic.app", got)
	}
	if got := resolveAppBundlePath("/usr/local/bin/xiaomi-mic"); got != "/usr/local/bin/xiaomi-mic" {
		t.Fatalf("resolveAppBundlePath(unbundled) = %q, want /usr/local/bin/xiaomi-mic", got)
	}

	cases := map[Kind]permissionflow.Permission{
		KindBluetooth:       permissionflow.Bluetooth,
		KindInputMonitoring: permissionflow.InputMonitoring,
		KindAccessibility:   permissionflow.Accessibility,
		KindMicrophone:      permissionflow.Microphone,
	}
	for k, want := range cases {
		got, ok := toPermissionFlowKind(k)
		if !ok || got != want {
			t.Fatalf("toPermissionFlowKind(%q) = (%q, %v), want (%q, true)", k, got, ok, want)
		}
	}
	if _, ok := toPermissionFlowKind(Kind("invalid")); ok {
		t.Fatal("expected unknown kind to return ok=false")
	}
}

func TestSyncMygoLocale(t *testing.T) {
	SyncMygoLocale(i18n.LangZhHans)
	if got := mygoi18n.Locale(); got != "zh-Hans" {
		t.Fatalf("mygoi18n.Locale() = %q, want zh-Hans", got)
	}
	SyncMygoLocale(i18n.LangEn)
	if got := mygoi18n.Locale(); got != "en" {
		t.Fatalf("mygoi18n.Locale() = %q, want en", got)
	}
}
