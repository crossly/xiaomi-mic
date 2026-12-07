//go:build darwin && cgo

package audio

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework CoreAudio -framework AudioToolbox -framework CoreFoundation
#include "devices_darwin.h"
*/
import "C"

import (
	"fmt"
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
