//go:build darwin && cgo

package hid

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation
#include "hid_darwin.h"
#include <stdlib.h>
*/
import "C"

import (
	"errors"
	"fmt"
	"runtime/cgo"
	"sync"
	"time"
	"unsafe"

	"xiaomi-mic/internal/config"
	"xiaomi-mic/internal/keymap"
)

// Monitor watches IOKit HID reports for Xiaomi Bluetooth remotes and manages
// hardware UserKeyMapping overrides for the voice and power buttons.
type Monitor struct {
	OnReport       func(usages []uint16)
	OnStatusChange func(Status)

	opMu        sync.Mutex // serializes Start, Stop, Close
	keymapMu    sync.RWMutex
	closed      bool
	keymapState *C.HIDKeyMapState

	mu        sync.Mutex
	running   bool
	ctx       *C.HIDMonitorContext
	handle    cgo.Handle
	hasHandle bool
	dedup     *reportDeduplicator
	status    Status
}

// NewMonitor creates a new macOS IOKit HID Monitor.
func NewMonitor() *Monitor {
	return &Monitor{
		keymapState: C.hid_keymap_create(),
		dedup:       newReportDeduplicator(reportDedupWindow),
		status: Status{
			Mode: CaptureInactive,
		},
	}
}

// Start launches the background IOHIDManager CFRunLoop thread.
func (m *Monitor) Start() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.keymapMu.RLock()
	closed := m.closed
	hasKM := m.keymapState != nil
	m.keymapMu.RUnlock()
	if closed {
		return errors.New("hid: monitor closed")
	}
	if !hasKM {
		m.keymapMu.Lock()
		if m.closed {
			m.keymapMu.Unlock()
			return errors.New("hid: monitor closed")
		}
		if m.keymapState == nil {
			m.keymapState = C.hid_keymap_create()
		}
		m.keymapMu.Unlock()
	}

	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return nil
	}
	handle := cgo.NewHandle(m)
	m.handle = handle
	m.hasHandle = true
	m.mu.Unlock()

	var cErr C.int
	var errBuf [256]C.char
	cCtx := C.hid_monitor_start(C.uintptr_t(handle), &cErr, &errBuf[0], C.size_t(len(errBuf)))
	if cCtx == nil {
		msg := C.GoString(&errBuf[0])
		if msg == "" {
			msg = fmt.Sprintf("hid monitor start failed (%d)", int(cErr))
		}
		handle.Delete()
		m.mu.Lock()
		m.hasHandle = false
		m.status.LastError = msg
		m.mu.Unlock()
		return errors.New(msg)
	}

	m.mu.Lock()
	m.ctx = cCtx
	m.running = true
	m.status.LastError = ""
	m.mu.Unlock()
	return nil
}

// Stop halts the background CFRunLoop thread, closes open HID devices, and
// restores any snapshotted hardware UserKeyMapping overrides.
func (m *Monitor) Stop() {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.stopLocked()
}

func (m *Monitor) stopLocked() {
	m.mu.Lock()
	cCtx := m.ctx
	running := m.running
	hasHandle := m.hasHandle
	handle := m.handle
	m.ctx = nil
	m.running = false
	m.hasHandle = false
	m.mu.Unlock()

	if running && cCtx != nil {
		C.hid_monitor_stop(cCtx)
	}
	if hasHandle {
		handle.Delete()
	}

	_ = m.RestoreVoiceKeyMapping()

	m.mu.Lock()
	m.status.Connected = false
	m.status.Mode = CaptureInactive
	m.status.DeviceCount = 0
	m.status.VoiceRemapActive = false
	m.status.PowerSuppressed = false
	st := m.status
	cb := m.OnStatusChange
	m.mu.Unlock()

	if cb != nil {
		cb(st)
	}
}

// Close stops the monitor and frees its native keymap snapshot state.
func (m *Monitor) Close() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.stopLocked()

	m.keymapMu.Lock()
	m.closed = true
	km := m.keymapState
	m.keymapState = nil
	if km != nil {
		C.hid_keymap_destroy(km)
	}
	m.keymapMu.Unlock()
	return nil
}

// Status returns a snapshot of the monitor's current state.
func (m *Monitor) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status
}

// ApplyVoiceKeyMapping snapshots the existing UserKeyMapping for attached
// Xiaomi remotes and applies the configured voice key and power suppression map.
func (m *Monitor) ApplyVoiceKeyMapping(mode config.VoiceKeyMode, fnTapMode bool, suppressPower bool) error {
	entries := BuildVoiceKeyMappings(mode, fnTapMode, suppressPower)
	if len(entries) == 0 {
		return errors.New("hid: no keymap entries built")
	}

	cPairs := make([]C.HIDKeyMapPair, len(entries))
	for i, e := range entries {
		cPairs[i] = C.HIDKeyMapPair{
			src: C.uint64_t(e.Src),
			dst: C.uint64_t(e.Dst),
		}
	}

	m.keymapMu.RLock()
	if m.closed || m.keymapState == nil {
		m.keymapMu.RUnlock()
		return errors.New("hid: monitor closed")
	}

	var errBuf [256]C.char
	rc := C.hid_keymap_apply(m.keymapState, &cPairs[0], C.size_t(len(cPairs)), &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		msg := C.GoString(&errBuf[0])
		if msg == "" {
			msg = fmt.Sprintf("hid keymap apply failed (%d)", int(rc))
		}
		m.mu.Lock()
		m.status.LastError = msg
		m.mu.Unlock()
		m.keymapMu.RUnlock()
		return errors.New(msg)
	}

	m.mu.Lock()
	m.status.VoiceRemapActive = true
	m.status.PowerSuppressed = suppressPower
	m.status.LastError = ""
	st := m.status
	cb := m.OnStatusChange
	m.mu.Unlock()
	m.keymapMu.RUnlock()

	if cb != nil {
		cb(st)
	}
	return nil
}

// RestoreVoiceKeyMapping restores the original UserKeyMapping snapshot taken
// before ApplyVoiceKeyMapping modified any attached Xiaomi remote services.
func (m *Monitor) RestoreVoiceKeyMapping() error {
	m.keymapMu.RLock()
	defer m.keymapMu.RUnlock()
	if m.closed || m.keymapState == nil {
		return nil
	}

	var errBuf [256]C.char
	rc := C.hid_keymap_restore(m.keymapState, &errBuf[0], C.size_t(len(errBuf)))
	if rc != 0 {
		msg := C.GoString(&errBuf[0])
		if msg == "" {
			msg = fmt.Sprintf("hid keymap restore failed (%d)", int(rc))
		}
		return errors.New(msg)
	}

	m.mu.Lock()
	m.status.VoiceRemapActive = false
	m.status.PowerSuppressed = false
	m.mu.Unlock()
	return nil
}

//export goHIDReportCallback
func goHIDReportCallback(handle C.uintptr_t, data *C.uint8_t, length C.size_t) {
	if handle == 0 || data == nil || length == 0 {
		return
	}
	h := cgo.Handle(handle)
	m, ok := h.Value().(*Monitor)
	if !ok || m == nil {
		return
	}

	raw := C.GoBytes(unsafe.Pointer(data), C.int(length))
	now := time.Now()

	m.mu.Lock()
	process := m.dedup.shouldProcess(raw, now)
	cb := m.OnReport
	m.mu.Unlock()

	if !process || cb == nil {
		return
	}
	usages := keymap.ParseHIDReport(raw)
	cb(usages)
}

//export goHIDStatusCallback
func goHIDStatusCallback(handle C.uintptr_t, connected C.int, mode C.int, deviceCount C.int, errStr *C.char) {
	if handle == 0 {
		return
	}
	h := cgo.Handle(handle)
	m, ok := h.Value().(*Monitor)
	if !ok || m == nil {
		return
	}

	var capMode CaptureMode
	switch int(mode) {
	case C.HID_MODE_SEIZED:
		capMode = CaptureSeized
	case C.HID_MODE_MONITORED:
		capMode = CaptureMonitored
	default:
		capMode = CaptureInactive
	}

	var errMsg string
	if errStr != nil {
		errMsg = C.GoString(errStr)
	}

	m.mu.Lock()
	m.status.Connected = connected != 0
	m.status.Mode = capMode
	m.status.DeviceCount = int(deviceCount)
	m.status.LastError = errMsg
	st := m.status
	cb := m.OnStatusChange
	m.mu.Unlock()

	if cb != nil {
		cb(st)
	}
}
