//go:build darwin && cgo

package input

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework ApplicationServices -framework Cocoa
#include "injector_darwin.h"
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"unsafe"

	"xiaomi-mic/internal/config"
)

// ErrAccessibilityNotTrusted is returned when synthetic input injection is
// attempted without macOS Accessibility permission.
var ErrAccessibilityNotTrusted = errors.New("input: accessibility permission not granted")

// IsAccessibilityTrusted reports whether this process is trusted to post
// synthetic keyboard and media events via CGEvent.
func IsAccessibilityTrusted() bool {
	return bool(C.input_is_accessibility_trusted())
}

// SendKeyCombo posts a synthetic keyDown and keyUp pair with the given modifiers
// to kCGHIDEventTap.
func SendKeyCombo(keyCode uint16, modifiers uint64) error {
	var errBuf [256]C.char
	rc := C.input_send_key_combo(C.uint16_t(keyCode), C.uint64_t(modifiers), &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		return errors.New(cErrOrDefault(&errBuf[0], "send key combo failed"))
	}
	return nil
}

// SendModifierState posts a kCGEventFlagsChanged event to press or release a
// modifier key (Command, Option, or Fn).
func SendModifierState(keyCode uint16, flag uint64, down bool) error {
	var errBuf [256]C.char
	rc := C.input_send_modifier_state(C.uint16_t(keyCode), C.uint64_t(flag), C.bool(down), &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		return errors.New(cErrOrDefault(&errBuf[0], "send modifier state failed"))
	}
	return nil
}

// SendModifierTap presses and releases a modifier key with a brief 25ms pause,
// suitable for tap-activated voice dictation tools such as Typeless.
func SendModifierTap(keyCode uint16, flag uint64) error {
	var errBuf [256]C.char
	rc := C.input_send_modifier_tap(C.uint16_t(keyCode), C.uint64_t(flag), &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		return errors.New(cErrOrDefault(&errBuf[0], "send modifier tap failed"))
	}
	return nil
}

// SendMediaKey posts a synthetic NSEventTypeSystemDefined media key press and release.
func SendMediaKey(mediaKey int) error {
	var errBuf [256]C.char
	rc := C.input_send_media_key(C.int(mediaKey), &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		return errors.New(cErrOrDefault(&errBuf[0], "send media key failed"))
	}
	return nil
}

// OpenApplication launches or activates an application by filesystem .app path
// or macOS bundle identifier.
func OpenApplication(bundleOrPath string) error {
	cStr := C.CString(bundleOrPath)
	defer C.free(unsafe.Pointer(cStr))

	var errBuf [256]C.char
	rc := C.input_open_application(cStr, &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		return errors.New(cErrOrDefault(&errBuf[0], "open application failed"))
	}
	return nil
}

// Injector dispatches ButtonBinding actions on macOS after verifying
// Accessibility trust when synthetic events are required.
type Injector struct {
	trustCheck func() bool
}

// NewInjector creates a new macOS Injector.
func NewInjector() *Injector {
	return &Injector{
		trustCheck: IsAccessibilityTrusted,
	}
}

// Execute resolves binding and emits the corresponding keyboard event, media key,
// or application launch. Synthetic keyboard/media events require Accessibility
// permission; ActionOpenApp and ActionDisabled do not.
func (inj *Injector) Execute(binding config.ButtonBinding) error {
	spec, ok := ResolveAction(binding)
	if !ok {
		return fmt.Errorf("input: invalid or incomplete action %q", binding.Action)
	}

	switch spec.Kind {
	case EventDisabled:
		return nil
	case EventOpenApp:
		return OpenApplication(spec.AppPath)
	case EventKeyCombo:
		if !inj.isTrusted() {
			return ErrAccessibilityNotTrusted
		}
		return SendKeyCombo(spec.KeyCode, spec.Modifiers)
	case EventMediaKey:
		if !inj.isTrusted() {
			return ErrAccessibilityNotTrusted
		}
		return SendMediaKey(spec.MediaKey)
	default:
		return fmt.Errorf("input: unsupported event kind %q", spec.Kind)
	}
}

func (inj *Injector) isTrusted() bool {
	if inj != nil && inj.trustCheck != nil {
		return inj.trustCheck()
	}
	return IsAccessibilityTrusted()
}

func cErrOrDefault(buf *C.char, fallback string) string {
	if buf == nil {
		return fallback
	}
	msg := C.GoString(buf)
	if msg == "" {
		return fallback
	}
	return msg
}
