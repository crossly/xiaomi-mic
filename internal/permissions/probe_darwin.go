//go:build darwin && cgo

package permissions

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework CoreBluetooth -framework IOKit -framework ApplicationServices -framework AVFoundation -framework Cocoa
#include "probe_darwin.h"
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"time"
	"unsafe"
)

func mapNativeStatus(code C.int) Status {
	switch int(code) {
	case C.PERM_STATUS_GRANTED:
		return StatusGranted
	case C.PERM_STATUS_DENIED:
		return StatusDenied
	case C.PERM_STATUS_NOT_DETERMINED:
		return StatusNotDetermined
	case C.PERM_STATUS_RESTRICTED:
		return StatusRestricted
	default:
		return StatusUnavailable
	}
}

// Probe performs a read-only check of all relevant macOS privacy permissions
// without triggering interactive authorization prompts.
func Probe() Snapshot {
	res := C.perm_probe_all()
	return Snapshot{
		Bluetooth:       mapNativeStatus(res.bluetooth),
		InputMonitoring: mapNativeStatus(res.inputMonitoring),
		Accessibility:   mapNativeStatus(res.accessibility),
		Microphone:      mapNativeStatus(res.microphone),
		CheckedAt:       time.Now(),
	}
}

// Request triggers the macOS authorization prompt (or opens System Settings
// for Bluetooth) for the requested permission kind.
func Request(kind Kind) bool {
	var cKind C.int
	switch kind {
	case KindBluetooth:
		cKind = C.PERM_KIND_BLUETOOTH
	case KindInputMonitoring:
		cKind = C.PERM_KIND_INPUT_MONITORING
	case KindAccessibility:
		cKind = C.PERM_KIND_ACCESSIBILITY
	case KindMicrophone:
		cKind = C.PERM_KIND_MICROPHONE
	default:
		return false
	}
	return bool(C.perm_request(cKind))
}

// OpenSettings opens the macOS System Settings privacy pane for kind.
func OpenSettings(kind Kind) error {
	url := SettingsURL(kind)
	if url == "" {
		return fmt.Errorf("permissions: unknown permission kind %q", kind)
	}
	return openSettingsURL(url)
}

// OpenBluetoothSettings opens macOS System Settings -> Bluetooth for pairing remotes.
func OpenBluetoothSettings() error {
	return openSettingsURL(BluetoothSettingsURL)
}

func openSettingsURL(url string) error {
	cURL := C.CString(url)
	defer C.free(unsafe.Pointer(cURL))

	var errBuf [256]C.char
	rc := C.perm_open_url(cURL, &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		msg := C.GoString(&errBuf[0])
		if msg == "" {
			msg = "failed to open System Settings"
		}
		return errors.New(msg)
	}
	return nil
}
