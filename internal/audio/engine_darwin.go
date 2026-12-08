//go:build darwin && cgo

package audio

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework AVFoundation -framework AudioToolbox -framework CoreAudio -framework Foundation
#include "engine_darwin.h"
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

type darwinOutputEngine struct {
	mu     sync.RWMutex
	ptr    unsafe.Pointer
	closed bool
}

func newDefaultOutputEngine() OutputEngine {
	return &darwinOutputEngine{
		ptr: C.audio_engine_create(),
	}
}

func (e *darwinOutputEngine) SelectDevice(deviceID uint32, isVirtual bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.ptr == nil {
		return errors.New("audio: output engine closed")
	}
	var errCStr *C.char
	defer func() {
		if errCStr != nil {
			C.audio_engine_free_err(errCStr)
		}
	}()
	virt := C.int(0)
	if isVirtual {
		virt = 1
	}
	if C.audio_engine_select_device(e.ptr, C.uint32_t(deviceID), virt, &errCStr) != 0 {
		if errCStr != nil {
			return errors.New(C.GoString(errCStr))
		}
		return errors.New("audio: failed to select output device")
	}
	return nil
}

func (e *darwinOutputEngine) SetMonitorEnabled(enabled bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.ptr == nil {
		return errors.New("audio: output engine closed")
	}
	var errCStr *C.char
	defer func() {
		if errCStr != nil {
			C.audio_engine_free_err(errCStr)
		}
	}()
	en := C.int(0)
	if enabled {
		en = 1
	}
	if C.audio_engine_set_monitor(e.ptr, en, &errCStr) != 0 {
		if errCStr != nil {
			return errors.New(C.GoString(errCStr))
		}
		return errors.New("audio: failed to set local monitor")
	}
	return nil
}

func (e *darwinOutputEngine) Enqueue(samples []float32) int {
	if len(samples) == 0 {
		return 0
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed || e.ptr == nil {
		return 0
	}
	return int(C.audio_engine_enqueue(e.ptr, (*C.float)(unsafe.Pointer(&samples[0])), C.int(len(samples))))
}

func (e *darwinOutputEngine) Flush() {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed || e.ptr == nil {
		return
	}
	C.audio_engine_flush(e.ptr)
}

func (e *darwinOutputEngine) Queued() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.closed || e.ptr == nil {
		return 0
	}
	return int(C.audio_engine_queued(e.ptr))
}

func (e *darwinOutputEngine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	ptr := e.ptr
	e.ptr = nil

	if ptr != nil {
		C.audio_engine_destroy(ptr)
	}
	return nil
}

func defaultListDevices() ([]DeviceInfo, error) {
	return ListOutputDevices()
}

func defaultEnsureUnityVolume(deviceID uint32) error {
	return EnsureUnityVolume(deviceID)
}
