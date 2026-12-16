//go:build darwin && cgo

package audio

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework CoreAudio -framework AudioToolbox -framework CoreFoundation
#include "devices_darwin.h"
#include <stdlib.h>
*/
import "C"

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

// ListOutputDevices enumerates all CoreAudio output-capable devices, tagging virtual and
// recommended duplex virtual bridges at the top of the list.
func ListOutputDevices() ([]DeviceInfo, error) {
	list := C.audio_list_devices()
	defer C.audio_free_device_list(list)

	if list.status != 0 {
		return nil, fmt.Errorf("audio: CoreAudio device enumeration failed (OSStatus %d)", int(list.status))
	}
	if list.count <= 0 || list.items == nil {
		return nil, nil
	}

	raw := unsafe.Slice(list.items, int(list.count))
	out := make([]DeviceInfo, 0, len(raw))
	for _, it := range raw {
		outCh := int(it.output_channels)
		if outCh <= 0 {
			continue
		}
		name := C.GoString(it.name)
		uid := C.GoString(it.uid)
		inCh := int(it.input_channels)
		transportType := uint32(it.transport_type)
		kind, isVirtual, isRecommended := ClassifyVirtualChannel(uid, name, transportType, inCh, outCh)

		out = append(out, DeviceInfo{
			ID:             uint32(it.id),
			UID:            uid,
			Name:           name,
			OutputChannels: outCh,
			InputChannels:  inCh,
			TransportType:  transportType,
			IsVirtual:      isVirtual,
			IsRecommended:  isRecommended,
			ChannelKind:    kind,
		})
	}

	SortOutputDevices(out)
	return out, nil
}

// EnsureUnityVolume unmutes and sets output volume scalar to 1.0 on the specified device ID
// without modifying macOS system default input/output devices.
func EnsureUnityVolume(deviceID uint32) error {
	if deviceID == 0 {
		return fmt.Errorf("audio: invalid device ID 0")
	}
	if st := C.audio_ensure_unity_volume(C.uint32_t(deviceID)); st != 0 {
		return fmt.Errorf("audio: EnsureUnityVolume failed (OSStatus %d)", int(st))
	}
	return nil
}

// DefaultOutputDeviceID returns the current macOS system default output AudioDeviceID (read-only).
func DefaultOutputDeviceID() uint32 {
	return uint32(C.audio_default_output_device_id())
}

// DefaultSystemAudioDevices records macOS system default input/output/system-output device UIDs
// so installing a virtual HAL driver never hijacks the user's system audio routing.
type DefaultSystemAudioDevices struct {
	InputUID        string
	OutputUID       string
	SystemOutputUID string
}

func defaultDeviceUIDForKind(kind C.int) string {
	cStr := C.audio_default_device_uid(kind)
	if cStr == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(cStr))
	return C.GoString(cStr)
}

func setDefaultDeviceUIDForKind(kind C.int, uid string) error {
	if uid == "" {
		return nil
	}
	cStr := C.CString(uid)
	defer C.free(unsafe.Pointer(cStr))
	if st := C.audio_set_default_device_by_uid(kind, cStr); st != 0 {
		return fmt.Errorf("audio: restore default device kind=%d uid=%s failed (OSStatus %d)", int(kind), uid, int(st))
	}
	return nil
}

// GetDefaultSystemAudioDevices snapshots the current macOS system default input, output,
// and system-alert output device UIDs without modifying them.
func GetDefaultSystemAudioDevices() DefaultSystemAudioDevices {
	return DefaultSystemAudioDevices{
		InputUID:        defaultDeviceUIDForKind(0),
		OutputUID:       defaultDeviceUIDForKind(1),
		SystemOutputUID: defaultDeviceUIDForKind(2),
	}
}

// RestoreSystemAudioDefaultsIfHijacked restores any macOS system default audio route
// (input, output, or system output) that shifted away from prev after coreaudiod reload.
func RestoreSystemAudioDefaultsIfHijacked(prev DefaultSystemAudioDevices, driverUID string) {
	cur := GetDefaultSystemAudioDevices()
	if prev.InputUID != "" && !strings.EqualFold(prev.InputUID, driverUID) && !strings.EqualFold(cur.InputUID, prev.InputUID) {
		_ = setDefaultDeviceUIDForKind(0, prev.InputUID)
	}
	if prev.OutputUID != "" && !strings.EqualFold(prev.OutputUID, driverUID) && !strings.EqualFold(cur.OutputUID, prev.OutputUID) {
		_ = setDefaultDeviceUIDForKind(1, prev.OutputUID)
	}
	if prev.SystemOutputUID != "" && !strings.EqualFold(prev.SystemOutputUID, driverUID) && !strings.EqualFold(cur.SystemOutputUID, prev.SystemOutputUID) {
		_ = setDefaultDeviceUIDForKind(2, prev.SystemOutputUID)
	}
}

type deviceWatcher struct {
	onChange func()
	ch       chan struct{}
	done     chan struct{}
	stopped  atomic.Bool
}

var (
	deviceWatcherMu   sync.RWMutex
	deviceWatcherSeq  atomic.Uintptr
	deviceWatchers    = make(map[uintptr]*deviceWatcher)
)

// WatchOutputDevices registers a CoreAudio listener on kAudioHardwarePropertyDevices
// and invokes onChange asynchronously whenever macOS audio devices are added or removed.
// Call the returned stop function to unregister the listener and release resources.
func WatchOutputDevices(onChange func()) (stop func()) {
	if onChange == nil {
		return func() {}
	}
	w := &deviceWatcher{
		onChange: onChange,
		ch:       make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	id := deviceWatcherSeq.Add(1)
	deviceWatcherMu.Lock()
	deviceWatchers[id] = w
	deviceWatcherMu.Unlock()

	if st := C.audio_watch_devices_add(C.uintptr_t(id)); st != 0 {
		deviceWatcherMu.Lock()
		delete(deviceWatchers, id)
		deviceWatcherMu.Unlock()
		return func() {}
	}

	go func() {
		for {
			select {
			case <-w.done:
				return
			case <-w.ch:
				if w.stopped.Load() {
					return
				}
				w.onChange()
			}
		}
	}()

	var once sync.Once
	return func() {
		once.Do(func() {
			w.stopped.Store(true)
			C.audio_watch_devices_remove(C.uintptr_t(id))
			deviceWatcherMu.Lock()
			delete(deviceWatchers, id)
			deviceWatcherMu.Unlock()
			close(w.done)
		})
	}
}

func defaultWatchDevices(onChange func()) (stop func()) {
	return WatchOutputDevices(onChange)
}

//export goAudioDevicesChanged
func goAudioDevicesChanged(handle C.uintptr_t) {
	if handle == 0 {
		return
	}
	deviceWatcherMu.RLock()
	w := deviceWatchers[uintptr(handle)]
	if w != nil && !w.stopped.Load() {
		select {
		case w.ch <- struct{}{}:
		default:
		}
	}
	deviceWatcherMu.RUnlock()
}
