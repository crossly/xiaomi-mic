//go:build darwin && cgo

package startup

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework ServiceManagement -framework Foundation
#include "startup_darwin.h"
*/
import "C"

import "errors"

func mapNativeState(code C.int) State {
	switch int(code) {
	case C.STARTUP_STATE_ENABLED:
		return StateEnabled
	case C.STARTUP_STATE_REQUIRES_APPROVAL:
		return StateRequiresApproval
	case C.STARTUP_STATE_NOT_REGISTERED:
		return StateNotRegistered
	case C.STARTUP_STATE_NOT_FOUND:
		return StateNotFound
	default:
		return StateUnsupported
	}
}

// Status returns the current macOS Login Item registration state for this app.
func Status() State {
	return mapNativeState(C.startup_status())
}

// SetEnabled registers or unregisters the main application as a macOS Login Item
// via SMAppService.mainAppService and returns the resulting State.
func SetEnabled(enabled bool) (State, error) {
	var cState C.int
	var errBuf [256]C.char
	rc := C.startup_set_enabled(C.bool(enabled), &cState, &errBuf[0], C.size_t(len(errBuf)))
	st := mapNativeState(cState)
	if rc != 0 {
		msg := C.GoString(&errBuf[0])
		if msg == "" {
			msg = "startup: SMAppService operation failed"
		}
		return st, errors.New(msg)
	}
	return st, nil
}

// OpenLoginItemsSettings opens System Settings to the Login Items pane.
func OpenLoginItemsSettings() error {
	var errBuf [256]C.char
	rc := C.startup_open_login_items_settings(&errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		msg := C.GoString(&errBuf[0])
		if msg == "" {
			msg = "startup: failed to open Login Items settings"
		}
		return errors.New(msg)
	}
	return nil
}
