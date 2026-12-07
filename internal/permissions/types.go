package permissions

import "time"

// Kind identifies a macOS TCC / privacy permission checked by xiaomi-mic.
type Kind string

const (
	KindBluetooth       Kind = "bluetooth"
	KindInputMonitoring Kind = "input_monitoring"
	KindAccessibility   Kind = "accessibility"
	KindMicrophone      Kind = "microphone"
)

// Status represents the current authorization state of a permission.
type Status string

const (
	StatusGranted       Status = "granted"
	StatusDenied        Status = "denied"
	StatusNotDetermined Status = "not_determined"
	StatusRestricted    Status = "restricted"
	StatusUnavailable   Status = "unavailable"
)

// Snapshot captures a point-in-time read of all relevant macOS permissions.
type Snapshot struct {
	Bluetooth       Status
	InputMonitoring Status
	Accessibility   Status
	Microphone      Status
	CheckedAt       time.Time
}

// AllCoreGranted reports whether Bluetooth, Input Monitoring, and Accessibility
// permissions are all granted.
func (s Snapshot) AllCoreGranted() bool {
	return s.Bluetooth == StatusGranted &&
		s.InputMonitoring == StatusGranted &&
		s.Accessibility == StatusGranted
}

// CanMapButtons reports whether Input Monitoring and Accessibility permissions
// are both granted so hardware HID capture and synthetic event injection can run.
func (s Snapshot) CanMapButtons() bool {
	return s.InputMonitoring == StatusGranted &&
		s.Accessibility == StatusGranted
}

// MissingCount returns the number of permissions in the snapshot that are not granted.
func (s Snapshot) MissingCount() int {
	missing := 0
	for _, st := range []Status{s.Bluetooth, s.InputMonitoring, s.Accessibility, s.Microphone} {
		if st != StatusGranted {
			missing++
		}
	}
	return missing
}

// StatusFor returns the Status for the specified permission Kind.
func (s Snapshot) StatusFor(kind Kind) Status {
	switch kind {
	case KindBluetooth:
		return s.Bluetooth
	case KindInputMonitoring:
		return s.InputMonitoring
	case KindAccessibility:
		return s.Accessibility
	case KindMicrophone:
		return s.Microphone
	default:
		return StatusUnavailable
	}
}

// BluetoothSettingsURL opens macOS System Settings -> Bluetooth for pairing remotes.
const BluetoothSettingsURL = "x-apple.systempreferences:com.apple.BluetoothSettings"

// SettingsURL returns the macOS System Settings deep-link URL for kind.
func SettingsURL(kind Kind) string {
	switch kind {
	case KindBluetooth:
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_Bluetooth"
	case KindInputMonitoring:
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
	case KindAccessibility:
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	case KindMicrophone:
		return "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone"
	default:
		return ""
	}
}
