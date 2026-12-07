#ifndef XIAOMIMIC_BLE_BRIDGE_DARWIN_H
#define XIAOMIMIC_BLE_BRIDGE_DARWIN_H

#include <stdint.h>

typedef struct {
    char *id;
    char *name;
} BLEPeripheralInfoC;

typedef struct {
    BLEPeripheralInfoC *items;
    int count;
} BLEPeripheralListC;

void *ble_bridge_create(uintptr_t go_handle);
void ble_bridge_destroy(void *bridge);
int ble_bridge_power_state(void *bridge);

BLEPeripheralListC ble_bridge_retrieve_peripherals(void *bridge, const char **uuids, int count);
BLEPeripheralListC ble_bridge_retrieve_connected(void *bridge, const char *service_uuid);
void ble_bridge_free_peripheral_list(BLEPeripheralListC list);

void ble_bridge_start_scan(void *bridge, const char **service_uuids, int count, int allow_duplicates);
void ble_bridge_stop_scan(void *bridge);

int ble_bridge_connect(void *bridge, const char *peripheral_id);
int ble_bridge_disconnect(void *bridge, const char *peripheral_id);

int ble_bridge_discover_services(void *bridge, const char *peripheral_id, const char **service_uuids, int count);
int ble_bridge_discover_characteristics(void *bridge, const char *peripheral_id, const char *service_uuid, const char **char_uuids, int count);
int ble_bridge_set_notify(void *bridge, const char *peripheral_id, const char *service_uuid, const char *char_uuid, int enabled);
int ble_bridge_read_characteristic(void *bridge, const char *peripheral_id, const char *service_uuid, const char *char_uuid);
int ble_bridge_write_characteristic(void *bridge, const char *peripheral_id, const char *service_uuid, const char *char_uuid, const uint8_t *data, int length);

#endif
