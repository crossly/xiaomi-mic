//go:build darwin && cgo

package ble

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework CoreBluetooth -framework Foundation
#include <stdlib.h>
#include "bridge_darwin.h"
*/
import "C"

import (
	"errors"
	"sync"
	"unsafe"
)

var (
	registryMu     sync.RWMutex
	registry       = make(map[uintptr]*DarwinTransport)
	nextHandleSeed uintptr = 1
)

func registerTransport(t *DarwinTransport) uintptr {
	registryMu.Lock()
	defer registryMu.Unlock()
	h := nextHandleSeed
	nextHandleSeed++
	registry[h] = t
	return h
}

func unregisterTransport(h uintptr) {
	registryMu.Lock()
	defer registryMu.Unlock()
	delete(registry, h)
}

func lookupTransport(h uintptr) *DarwinTransport {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return registry[h]
}

// DarwinTransport implements Transport using macOS CoreBluetooth via Objective-C CGO.
type DarwinTransport struct {
	mu       sync.RWMutex
	cb       TransportCallbacks
	handle   uintptr
	bridge   unsafe.Pointer
	closed   bool
	inflight sync.WaitGroup
}

// NewDarwinTransport creates a CoreBluetooth-backed Transport.
func NewDarwinTransport() *DarwinTransport {
	return &DarwinTransport{}
}

func (t *DarwinTransport) SetCallbacks(cb TransportCallbacks) {
	t.mu.Lock()
	t.cb = cb
	t.mu.Unlock()
}

func (t *DarwinTransport) callbacks() TransportCallbacks {
	t.mu.RLock()
	cb := t.cb
	t.mu.RUnlock()
	return cb
}

func (t *DarwinTransport) Start() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return errors.New("ble: transport closed")
	}
	if t.bridge != nil {
		return nil
	}
	h := registerTransport(t)
	bridge := C.ble_bridge_create(C.uintptr_t(h))
	if bridge == nil {
		unregisterTransport(h)
		return errors.New("ble: failed to create CoreBluetooth bridge")
	}
	t.handle = h
	t.bridge = bridge
	return nil
}

func (t *DarwinTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	h := t.handle
	bridge := t.bridge
	t.handle = 0
	t.bridge = nil
	t.mu.Unlock()

	if h != 0 {
		unregisterTransport(h)
	}
	t.inflight.Wait()
	if bridge != nil {
		C.ble_bridge_destroy(bridge)
	}
	return nil
}

func (t *DarwinTransport) acquireBridge() (unsafe.Pointer, func()) {
	t.mu.RLock()
	p := t.bridge
	if p == nil || t.closed {
		t.mu.RUnlock()
		return nil, nil
	}
	t.inflight.Add(1)
	t.mu.RUnlock()
	return p, t.inflight.Done
}

func (t *DarwinTransport) PowerState() BluetoothPowerState {
	p, release := t.acquireBridge()
	if p == nil {
		return PowerUnknown
	}
	defer release()
	return mapPowerState(int(C.ble_bridge_power_state(p)))
}

func (t *DarwinTransport) RetrievePeripherals(ids []string) []PeripheralInfo {
	if len(ids) == 0 {
		return nil
	}
	p, release := t.acquireBridge()
	if p == nil {
		return nil
	}
	defer release()
	cPtr, cArr, count := allocCStringArray(ids)
	defer freeCStringArray(cArr)
	list := C.ble_bridge_retrieve_peripherals(p, cPtr, count)
	defer C.ble_bridge_free_peripheral_list(list)
	return convertPeripheralList(list)
}

func (t *DarwinTransport) RetrieveConnectedWithService(serviceUUID string) []PeripheralInfo {
	if serviceUUID == "" {
		return nil
	}
	p, release := t.acquireBridge()
	if p == nil {
		return nil
	}
	defer release()
	cSvc := C.CString(serviceUUID)
	defer C.free(unsafe.Pointer(cSvc))
	list := C.ble_bridge_retrieve_connected(p, cSvc)
	defer C.ble_bridge_free_peripheral_list(list)
	return convertPeripheralList(list)
}

func (t *DarwinTransport) StartScan(serviceUUIDs []string, allowDuplicates bool) error {
	p, release := t.acquireBridge()
	if p == nil {
		return errors.New("ble: transport not started")
	}
	defer release()
	cPtr, cArr, count := allocCStringArray(serviceUUIDs)
	defer freeCStringArray(cArr)
	allow := C.int(0)
	if allowDuplicates {
		allow = 1
	}
	C.ble_bridge_start_scan(p, cPtr, count, allow)
	return nil
}

func (t *DarwinTransport) StopScan() error {
	p, release := t.acquireBridge()
	if p == nil {
		return nil
	}
	defer release()
	C.ble_bridge_stop_scan(p)
	return nil
}

func (t *DarwinTransport) Connect(peripheralID string) error {
	p, release := t.acquireBridge()
	if p == nil {
		return errors.New("ble: transport not started")
	}
	defer release()
	cID := C.CString(peripheralID)
	defer C.free(unsafe.Pointer(cID))
	if C.ble_bridge_connect(p, cID) != 0 {
		return errors.New("ble: connect failed")
	}
	return nil
}

func (t *DarwinTransport) Disconnect(peripheralID string) error {
	p, release := t.acquireBridge()
	if p == nil {
		return nil
	}
	defer release()
	cID := C.CString(peripheralID)
	defer C.free(unsafe.Pointer(cID))
	if C.ble_bridge_disconnect(p, cID) != 0 {
		return errors.New("ble: disconnect failed")
	}
	return nil
}

func (t *DarwinTransport) DiscoverServices(peripheralID string, serviceUUIDs []string) error {
	p, release := t.acquireBridge()
	if p == nil {
		return errors.New("ble: transport not started")
	}
	defer release()
	cID := C.CString(peripheralID)
	defer C.free(unsafe.Pointer(cID))
	cPtr, cArr, count := allocCStringArray(serviceUUIDs)
	defer freeCStringArray(cArr)
	if C.ble_bridge_discover_services(p, cID, cPtr, count) != 0 {
		return errors.New("ble: discover services failed")
	}
	return nil
}

func (t *DarwinTransport) DiscoverCharacteristics(peripheralID string, serviceUUID string, charUUIDs []string) error {
	p, release := t.acquireBridge()
	if p == nil {
		return errors.New("ble: transport not started")
	}
	defer release()
	cID := C.CString(peripheralID)
	cSvc := C.CString(serviceUUID)
	defer C.free(unsafe.Pointer(cID))
	defer C.free(unsafe.Pointer(cSvc))
	cPtr, cArr, count := allocCStringArray(charUUIDs)
	defer freeCStringArray(cArr)
	if C.ble_bridge_discover_characteristics(p, cID, cSvc, cPtr, count) != 0 {
		return errors.New("ble: discover characteristics failed")
	}
	return nil
}

func (t *DarwinTransport) SetNotify(peripheralID string, serviceUUID string, charUUID string, enabled bool) error {
	p, release := t.acquireBridge()
	if p == nil {
		return errors.New("ble: transport not started")
	}
	defer release()
	cID := C.CString(peripheralID)
	cSvc := C.CString(serviceUUID)
	cChar := C.CString(charUUID)
	defer C.free(unsafe.Pointer(cID))
	defer C.free(unsafe.Pointer(cSvc))
	defer C.free(unsafe.Pointer(cChar))
	en := C.int(0)
	if enabled {
		en = 1
	}
	if C.ble_bridge_set_notify(p, cID, cSvc, cChar, en) != 0 {
		return errors.New("ble: set notify failed")
	}
	return nil
}

func (t *DarwinTransport) ReadCharacteristic(peripheralID string, serviceUUID string, charUUID string) error {
	p, release := t.acquireBridge()
	if p == nil {
		return errors.New("ble: transport not started")
	}
	defer release()
	cID := C.CString(peripheralID)
	cSvc := C.CString(serviceUUID)
	cChar := C.CString(charUUID)
	defer C.free(unsafe.Pointer(cID))
	defer C.free(unsafe.Pointer(cSvc))
	defer C.free(unsafe.Pointer(cChar))
	if C.ble_bridge_read_characteristic(p, cID, cSvc, cChar) != 0 {
		return errors.New("ble: read characteristic failed")
	}
	return nil
}

func (t *DarwinTransport) WriteCharacteristic(peripheralID string, serviceUUID string, charUUID string, data []byte) error {
	p, release := t.acquireBridge()
	if p == nil {
		return errors.New("ble: transport not started")
	}
	defer release()
	cID := C.CString(peripheralID)
	cSvc := C.CString(serviceUUID)
	cChar := C.CString(charUUID)
	defer C.free(unsafe.Pointer(cID))
	defer C.free(unsafe.Pointer(cSvc))
	defer C.free(unsafe.Pointer(cChar))

	var dataPtr *C.uint8_t
	if len(data) > 0 {
		dataPtr = (*C.uint8_t)(unsafe.Pointer(&data[0]))
	}
	if C.ble_bridge_write_characteristic(p, cID, cSvc, cChar, dataPtr, C.int(len(data))) != 0 {
		return errors.New("ble: write characteristic failed")
	}
	return nil
}

func mapPowerState(raw int) BluetoothPowerState {
	switch raw {
	case 1:
		return PowerResetting
	case 2:
		return PowerUnsupported
	case 3:
		return PowerUnauthorized
	case 4:
		return PowerOff
	case 5:
		return PowerOn
	default:
		return PowerUnknown
	}
}

func allocCStringArray(strs []string) (**C.char, []*C.char, C.int) {
	if len(strs) == 0 {
		return nil, nil, 0
	}
	arr := make([]*C.char, len(strs))
	for i, s := range strs {
		arr[i] = C.CString(s)
	}
	return &arr[0], arr, C.int(len(arr))
}

func freeCStringArray(arr []*C.char) {
	for _, p := range arr {
		if p != nil {
			C.free(unsafe.Pointer(p))
		}
	}
}

func convertPeripheralList(list C.BLEPeripheralListC) []PeripheralInfo {
	if list.count <= 0 || list.items == nil {
		return nil
	}
	items := unsafe.Slice(list.items, int(list.count))
	out := make([]PeripheralInfo, len(items))
	for i, it := range items {
		out[i] = PeripheralInfo{
			ID:   C.GoString(it.id),
			Name: C.GoString(it.name),
		}
	}
	return out
}

func goErrorFromCStr(cstr *C.char) error {
	if cstr == nil {
		return nil
	}
	return errors.New(C.GoString(cstr))
}

//export goBLEOnPowerState
func goBLEOnPowerState(handle C.uintptr_t, state C.int) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	if cb := t.callbacks(); cb.OnPowerState != nil {
		cb.OnPowerState(mapPowerState(int(state)))
	}
}

//export goBLEOnDiscovered
func goBLEOnDiscovered(handle C.uintptr_t, id *C.char, name *C.char, rssi C.int, advertisesATVV C.int) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	if cb := t.callbacks(); cb.OnDiscovered != nil {
		cb.OnDiscovered(
			PeripheralInfo{
				ID:   C.GoString(id),
				Name: C.GoString(name),
			},
			int(rssi),
			advertisesATVV != 0,
		)
	}
}

//export goBLEOnConnected
func goBLEOnConnected(handle C.uintptr_t, id *C.char, name *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	if cb := t.callbacks(); cb.OnConnected != nil {
		cb.OnConnected(C.GoString(id), C.GoString(name))
	}
}

//export goBLEOnConnectFailed
func goBLEOnConnectFailed(handle C.uintptr_t, id *C.char, errStr *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	if cb := t.callbacks(); cb.OnConnectFailed != nil {
		cb.OnConnectFailed(C.GoString(id), goErrorFromCStr(errStr))
	}
}

//export goBLEOnDisconnected
func goBLEOnDisconnected(handle C.uintptr_t, id *C.char, errStr *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	if cb := t.callbacks(); cb.OnDisconnected != nil {
		cb.OnDisconnected(C.GoString(id), goErrorFromCStr(errStr))
	}
}

//export goBLEOnServicesDiscovered
func goBLEOnServicesDiscovered(handle C.uintptr_t, id *C.char, uuids **C.char, count C.int, errStr *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	var list []string
	if count > 0 && uuids != nil {
		cSlice := unsafe.Slice(uuids, int(count))
		list = make([]string, len(cSlice))
		for i, p := range cSlice {
			list[i] = C.GoString(p)
		}
	}
	if cb := t.callbacks(); cb.OnServicesDiscovered != nil {
		cb.OnServicesDiscovered(C.GoString(id), list, goErrorFromCStr(errStr))
	}
}

//export goBLEOnCharacteristicsDiscovered
func goBLEOnCharacteristicsDiscovered(handle C.uintptr_t, id *C.char, serviceUUID *C.char, uuids **C.char, count C.int, errStr *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	var list []string
	if count > 0 && uuids != nil {
		cSlice := unsafe.Slice(uuids, int(count))
		list = make([]string, len(cSlice))
		for i, p := range cSlice {
			list[i] = C.GoString(p)
		}
	}
	if cb := t.callbacks(); cb.OnCharacteristicsDiscovered != nil {
		cb.OnCharacteristicsDiscovered(C.GoString(id), C.GoString(serviceUUID), list, goErrorFromCStr(errStr))
	}
}

//export goBLEOnNotifyStateChanged
func goBLEOnNotifyStateChanged(handle C.uintptr_t, id *C.char, serviceUUID *C.char, charUUID *C.char, enabled C.int, errStr *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	if cb := t.callbacks(); cb.OnNotifyStateChanged != nil {
		cb.OnNotifyStateChanged(C.GoString(id), C.GoString(serviceUUID), C.GoString(charUUID), enabled != 0, goErrorFromCStr(errStr))
	}
}

//export goBLEOnCharacteristicValue
func goBLEOnCharacteristicValue(handle C.uintptr_t, id *C.char, serviceUUID *C.char, charUUID *C.char, data unsafe.Pointer, length C.int, errStr *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	var bytes []byte
	if length > 0 && data != nil {
		bytes = C.GoBytes(data, length)
	}
	if cb := t.callbacks(); cb.OnCharacteristicValue != nil {
		cb.OnCharacteristicValue(C.GoString(id), C.GoString(serviceUUID), C.GoString(charUUID), bytes, goErrorFromCStr(errStr))
	}
}

//export goBLEOnCharacteristicWritten
func goBLEOnCharacteristicWritten(handle C.uintptr_t, id *C.char, serviceUUID *C.char, charUUID *C.char, errStr *C.char) {
	t := lookupTransport(uintptr(handle))
	if t == nil {
		return
	}
	if cb := t.callbacks(); cb.OnCharacteristicWritten != nil {
		cb.OnCharacteristicWritten(C.GoString(id), C.GoString(serviceUUID), C.GoString(charUUID), goErrorFromCStr(errStr))
	}
}
