#import <CoreBluetooth/CoreBluetooth.h>
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>

#import "bridge_darwin.h"
#include "_cgo_export.h"

static const void *kBLEQueueKey = &kBLEQueueKey;
static NSString *const kATVVServiceUUID = @"AB5E0001-5A21-4F05-BC7D-AF01F617B664";

static int mapCBManagerState(CBManagerState state) {
    switch (state) {
        case CBManagerStateUnknown:      return 0;
        case CBManagerStateResetting:    return 1;
        case CBManagerStateUnsupported:  return 2;
        case CBManagerStateUnauthorized: return 3;
        case CBManagerStatePoweredOff:   return 4;
        case CBManagerStatePoweredOn:    return 5;
        default:                         return 0;
    }
}

static char *dupNSString(NSString *str) {
    if (!str) {
        str = @"";
    }
    const char *utf8 = [str UTF8String];
    if (!utf8) {
        utf8 = "";
    }
    return strdup(utf8);
}

static NSArray<CBUUID *> *cbuuidsFromCStrings(const char **strs, int count) {
    if (!strs || count <= 0) {
        return nil;
    }
    NSMutableArray<CBUUID *> *out = [NSMutableArray arrayWithCapacity:(NSUInteger)count];
    for (int i = 0; i < count; i++) {
        if (strs[i] && strs[i][0] != '\0') {
            NSString *s = [NSString stringWithUTF8String:strs[i]];
            if (s.length > 0) {
                [out addObject:[CBUUID UUIDWithString:s]];
            }
        }
    }
    return out.count > 0 ? out : nil;
}

@interface XMBluetoothBridge : NSObject <CBCentralManagerDelegate, CBPeripheralDelegate>
@property (nonatomic, assign) uintptr_t goHandle;
@property (nonatomic, strong) dispatch_queue_t queue;
@property (nonatomic, strong) CBCentralManager *central;
@property (nonatomic, strong) NSMutableDictionary<NSString *, CBPeripheral *> *peripherals;
@property (nonatomic, assign) BOOL closed;
@end

@implementation XMBluetoothBridge

- (instancetype)initWithGoHandle:(uintptr_t)goHandle {
    self = [super init];
    if (self) {
        _goHandle = goHandle;
        _closed = NO;
        _peripherals = [NSMutableDictionary dictionary];
        _queue = dispatch_queue_create("com.xiaomimic.ble", DISPATCH_QUEUE_SERIAL);
        dispatch_queue_set_specific(_queue, kBLEQueueKey, (__bridge void *)self, NULL);
        NSDictionary *opts = @{CBCentralManagerOptionShowPowerAlertKey: @NO};
        _central = [[CBCentralManager alloc] initWithDelegate:self queue:_queue options:opts];
    }
    return self;
}

- (void)runSync:(dispatch_block_t)block {
    if (dispatch_get_specific(kBLEQueueKey) == (__bridge void *)self) {
        block();
    } else {
        dispatch_sync(_queue, block);
    }
}

- (void)runAsync:(dispatch_block_t)block {
    __weak XMBluetoothBridge *weakSelf = self;
    dispatch_async(_queue, ^{
        XMBluetoothBridge *strongSelf = weakSelf;
        if (!strongSelf || strongSelf.closed) {
            return;
        }
        block();
    });
}

- (void)destroy {
    [self runSync:^{
        if (self.closed) {
            return;
        }
        self.closed = YES;
        if (self.central.isScanning) {
            [self.central stopScan];
        }
        for (CBPeripheral *p in self.peripherals.allValues) {
            p.delegate = nil;
            if (p.state == CBPeripheralStateConnected || p.state == CBPeripheralStateConnecting) {
                [self.central cancelPeripheralConnection:p];
            }
        }
        [self.peripherals removeAllObjects];
        self.central.delegate = nil;
        self.central = nil;
    }];
}

- (CBPeripheral *)peripheralForID:(NSString *)peripheralID {
    if (peripheralID.length == 0) {
        return nil;
    }
    CBPeripheral *p = self.peripherals[peripheralID];
    if (p) {
        return p;
    }
    NSUUID *uuid = [[NSUUID alloc] initWithUUIDString:peripheralID];
    if (!uuid) {
        return nil;
    }
    NSArray<CBPeripheral *> *found = [self.central retrievePeripheralsWithIdentifiers:@[uuid]];
    if (found.count > 0) {
        p = found.firstObject;
        p.delegate = self;
        self.peripherals[peripheralID] = p;
        return p;
    }
    return nil;
}

- (CBService *)findServiceOnPeripheral:(CBPeripheral *)peripheral uuidString:(NSString *)uuidStr {
    if (!peripheral || uuidStr.length == 0) {
        return nil;
    }
    CBUUID *target = [CBUUID UUIDWithString:uuidStr];
    for (CBService *svc in peripheral.services) {
        if ([svc.UUID isEqual:target]) {
            return svc;
        }
    }
    return nil;
}

- (CBCharacteristic *)findCharacteristicOnService:(CBService *)service uuidString:(NSString *)uuidStr {
    if (!service || uuidStr.length == 0) {
        return nil;
    }
    CBUUID *target = [CBUUID UUIDWithString:uuidStr];
    for (CBCharacteristic *ch in service.characteristics) {
        if ([ch.UUID isEqual:target]) {
            return ch;
        }
    }
    return nil;
}

#pragma mark - CBCentralManagerDelegate

- (void)centralManagerDidUpdateState:(CBCentralManager *)central {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        goBLEOnPowerState(self.goHandle, mapCBManagerState(central.state));
    }
}

- (void)centralManager:(CBCentralManager *)central
 didDiscoverPeripheral:(CBPeripheral *)peripheral
     advertisementData:(NSDictionary<NSString *, id> *)advertisementData
                  RSSI:(NSNumber *)RSSI {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString;
        if (pid.length == 0) {
            return;
        }
        peripheral.delegate = self;
        self.peripherals[pid] = peripheral;

        NSString *name = advertisementData[CBAdvertisementDataLocalNameKey];
        if (name.length == 0) {
            name = peripheral.name ?: @"";
        }

        int advertisesATVV = 0;
        NSArray<CBUUID *> *advServices = advertisementData[CBAdvertisementDataServiceUUIDsKey];
        if (advServices.count > 0) {
            CBUUID *atvvUUID = [CBUUID UUIDWithString:kATVVServiceUUID];
            for (CBUUID *u in advServices) {
                if ([u isEqual:atvvUUID]) {
                    advertisesATVV = 1;
                    break;
                }
            }
        }

        goBLEOnDiscovered(
            self.goHandle,
            (char *)[pid UTF8String],
            (char *)[name UTF8String],
            RSSI ? [RSSI intValue] : -127,
            advertisesATVV
        );
    }
}

- (void)centralManager:(CBCentralManager *)central didConnectPeripheral:(CBPeripheral *)peripheral {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        NSString *name = peripheral.name ?: @"";
        peripheral.delegate = self;
        self.peripherals[pid] = peripheral;
        goBLEOnConnected(self.goHandle, (char *)[pid UTF8String], (char *)[name UTF8String]);
    }
}

- (void)centralManager:(CBCentralManager *)central
didFailToConnectPeripheral:(CBPeripheral *)peripheral
                 error:(NSError *)error {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        NSString *errMsg = error ? error.localizedDescription : @"connect failed";
        goBLEOnConnectFailed(self.goHandle, (char *)[pid UTF8String], (char *)[errMsg UTF8String]);
    }
}

- (void)centralManager:(CBCentralManager *)central
didDisconnectPeripheral:(CBPeripheral *)peripheral
                 error:(NSError *)error {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        const char *errCStr = error ? [error.localizedDescription UTF8String] : NULL;
        goBLEOnDisconnected(self.goHandle, (char *)[pid UTF8String], (char *)errCStr);
    }
}

#pragma mark - CBPeripheralDelegate

- (void)peripheral:(CBPeripheral *)peripheral didDiscoverServices:(NSError *)error {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        if (error) {
            goBLEOnServicesDiscovered(self.goHandle, (char *)[pid UTF8String], NULL, 0, (char *)[error.localizedDescription UTF8String]);
            return;
        }

        NSArray<CBService *> *services = peripheral.services;
        int count = (int)services.count;
        const char **uuids = NULL;
        if (count > 0) {
            uuids = (const char **)calloc((size_t)count, sizeof(const char *));
            for (int i = 0; i < count; i++) {
                uuids[i] = [services[(NSUInteger)i].UUID.UUIDString UTF8String];
            }
        }
        goBLEOnServicesDiscovered(self.goHandle, (char *)[pid UTF8String], (char **)uuids, count, NULL);
        if (uuids) {
            free(uuids);
        }
    }
}

- (void)peripheral:(CBPeripheral *)peripheral
didDiscoverCharacteristicsForService:(CBService *)service
             error:(NSError *)error {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        NSString *suid = service.UUID.UUIDString ?: @"";
        if (error) {
            goBLEOnCharacteristicsDiscovered(self.goHandle, (char *)[pid UTF8String], (char *)[suid UTF8String], NULL, 0, (char *)[error.localizedDescription UTF8String]);
            return;
        }

        NSArray<CBCharacteristic *> *chars = service.characteristics;
        int count = (int)chars.count;
        const char **uuids = NULL;
        if (count > 0) {
            uuids = (const char **)calloc((size_t)count, sizeof(const char *));
            for (int i = 0; i < count; i++) {
                uuids[i] = [chars[(NSUInteger)i].UUID.UUIDString UTF8String];
            }
        }
        goBLEOnCharacteristicsDiscovered(self.goHandle, (char *)[pid UTF8String], (char *)[suid UTF8String], (char **)uuids, count, NULL);
        if (uuids) {
            free(uuids);
        }
    }
}

- (void)peripheral:(CBPeripheral *)peripheral
didUpdateNotificationStateForCharacteristic:(CBCharacteristic *)characteristic
             error:(NSError *)error {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        NSString *suid = characteristic.service.UUID.UUIDString ?: @"";
        NSString *cuid = characteristic.UUID.UUIDString ?: @"";
        const char *errCStr = error ? [error.localizedDescription UTF8String] : NULL;
        goBLEOnNotifyStateChanged(
            self.goHandle,
            (char *)[pid UTF8String],
            (char *)[suid UTF8String],
            (char *)[cuid UTF8String],
            characteristic.isNotifying ? 1 : 0,
            (char *)errCStr
        );
    }
}

- (void)peripheral:(CBPeripheral *)peripheral
didUpdateValueForCharacteristic:(CBCharacteristic *)characteristic
             error:(NSError *)error {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        NSString *suid = characteristic.service.UUID.UUIDString ?: @"";
        NSString *cuid = characteristic.UUID.UUIDString ?: @"";
        if (error) {
            goBLEOnCharacteristicValue(
                self.goHandle,
                (char *)[pid UTF8String],
                (char *)[suid UTF8String],
                (char *)[cuid UTF8String],
                NULL,
                0,
                (char *)[error.localizedDescription UTF8String]
            );
            return;
        }
        NSData *val = characteristic.value;
        goBLEOnCharacteristicValue(
            self.goHandle,
            (char *)[pid UTF8String],
            (char *)[suid UTF8String],
            (char *)[cuid UTF8String],
            val.length > 0 ? (void *)val.bytes : NULL,
            (int)val.length,
            NULL
        );
    }
}

- (void)peripheral:(CBPeripheral *)peripheral
didWriteValueForCharacteristic:(CBCharacteristic *)characteristic
             error:(NSError *)error {
    @autoreleasepool {
        if (self.closed) {
            return;
        }
        NSString *pid = peripheral.identifier.UUIDString ?: @"";
        NSString *suid = characteristic.service.UUID.UUIDString ?: @"";
        NSString *cuid = characteristic.UUID.UUIDString ?: @"";
        const char *errCStr = error ? [error.localizedDescription UTF8String] : NULL;
        goBLEOnCharacteristicWritten(
            self.goHandle,
            (char *)[pid UTF8String],
            (char *)[suid UTF8String],
            (char *)[cuid UTF8String],
            (char *)errCStr
        );
    }
}

@end

#pragma mark - C Bridge Entry Points

void *ble_bridge_create(uintptr_t go_handle) {
    @autoreleasepool {
        XMBluetoothBridge *bridge = [[XMBluetoothBridge alloc] initWithGoHandle:go_handle];
        return (void *)CFBridgingRetain(bridge);
    }
}

void ble_bridge_destroy(void *bridgePtr) {
    @autoreleasepool {
        if (!bridgePtr) {
            return;
        }
        XMBluetoothBridge *bridge = (XMBluetoothBridge *)CFBridgingRelease(bridgePtr);
        [bridge destroy];
    }
}

int ble_bridge_power_state(void *bridgePtr) {
    @autoreleasepool {
        if (!bridgePtr) {
            return 0;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        __block int state = 0;
        [bridge runSync:^{
            if (!bridge.closed && bridge.central) {
                state = mapCBManagerState(bridge.central.state);
            }
        }];
        return state;
    }
}

static BLEPeripheralListC buildPeripheralList(XMBluetoothBridge *bridge, NSArray<CBPeripheral *> *peripherals) {
    BLEPeripheralListC list = {NULL, 0};
    if (peripherals.count == 0) {
        return list;
    }
    int count = (int)peripherals.count;
    list.items = (BLEPeripheralInfoC *)calloc((size_t)count, sizeof(BLEPeripheralInfoC));
    list.count = count;
    for (int i = 0; i < count; i++) {
        CBPeripheral *p = peripherals[(NSUInteger)i];
        NSString *pid = p.identifier.UUIDString ?: @"";
        p.delegate = bridge;
        if (pid.length > 0) {
            bridge.peripherals[pid] = p;
        }
        list.items[i].id = dupNSString(pid);
        list.items[i].name = dupNSString(p.name ?: @"");
    }
    return list;
}

BLEPeripheralListC ble_bridge_retrieve_peripherals(void *bridgePtr, const char **uuids, int count) {
    @autoreleasepool {
        BLEPeripheralListC empty = {NULL, 0};
        if (!bridgePtr || !uuids || count <= 0) {
            return empty;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSMutableArray<NSUUID *> *nsUUIDs = [NSMutableArray arrayWithCapacity:(NSUInteger)count];
        for (int i = 0; i < count; i++) {
            if (uuids[i]) {
                NSString *s = [NSString stringWithUTF8String:uuids[i]];
                NSUUID *u = s ? [[NSUUID alloc] initWithUUIDString:s] : nil;
                if (u) {
                    [nsUUIDs addObject:u];
                }
            }
        }
        if (nsUUIDs.count == 0) {
            return empty;
        }
        __block BLEPeripheralListC result = empty;
        [bridge runSync:^{
            if (!bridge.closed && bridge.central) {
                NSArray<CBPeripheral *> *found = [bridge.central retrievePeripheralsWithIdentifiers:nsUUIDs];
                result = buildPeripheralList(bridge, found);
            }
        }];
        return result;
    }
}

BLEPeripheralListC ble_bridge_retrieve_connected(void *bridgePtr, const char *service_uuid) {
    @autoreleasepool {
        BLEPeripheralListC empty = {NULL, 0};
        if (!bridgePtr || !service_uuid || service_uuid[0] == '\0') {
            return empty;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *suid = [NSString stringWithUTF8String:service_uuid];
        if (suid.length == 0) {
            return empty;
        }
        CBUUID *svcUUID = [CBUUID UUIDWithString:suid];
        __block BLEPeripheralListC result = empty;
        [bridge runSync:^{
            if (!bridge.closed && bridge.central) {
                NSArray<CBPeripheral *> *found = [bridge.central retrieveConnectedPeripheralsWithServices:@[svcUUID]];
                result = buildPeripheralList(bridge, found);
            }
        }];
        return result;
    }
}

void ble_bridge_free_peripheral_list(BLEPeripheralListC list) {
    if (!list.items) {
        return;
    }
    for (int i = 0; i < list.count; i++) {
        free(list.items[i].id);
        free(list.items[i].name);
    }
    free(list.items);
}

void ble_bridge_start_scan(void *bridgePtr, const char **service_uuids, int count, int allow_duplicates) {
    @autoreleasepool {
        if (!bridgePtr) {
            return;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSArray<CBUUID *> *services = cbuuidsFromCStrings(service_uuids, count);
        NSDictionary *options = allow_duplicates ? @{CBCentralManagerScanOptionAllowDuplicatesKey: @YES} : nil;
        [bridge runAsync:^{
            if (bridge.central.state == CBManagerStatePoweredOn) {
                [bridge.central scanForPeripheralsWithServices:services options:options];
            }
        }];
    }
}

void ble_bridge_stop_scan(void *bridgePtr) {
    @autoreleasepool {
        if (!bridgePtr) {
            return;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        [bridge runAsync:^{
            if (bridge.central.isScanning) {
                [bridge.central stopScan];
            }
        }];
    }
}

int ble_bridge_connect(void *bridgePtr, const char *peripheral_id) {
    @autoreleasepool {
        if (!bridgePtr || !peripheral_id) {
            return -1;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *pid = [NSString stringWithUTF8String:peripheral_id];
        if (pid.length == 0) {
            return -1;
        }
        [bridge runAsync:^{
            CBPeripheral *p = [bridge peripheralForID:pid];
            if (!p) {
                goBLEOnConnectFailed(bridge.goHandle, (char *)[pid UTF8String], "peripheral not found");
                return;
            }
            p.delegate = bridge;
            [bridge.central connectPeripheral:p options:nil];
        }];
        return 0;
    }
}

int ble_bridge_disconnect(void *bridgePtr, const char *peripheral_id) {
    @autoreleasepool {
        if (!bridgePtr || !peripheral_id) {
            return -1;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *pid = [NSString stringWithUTF8String:peripheral_id];
        if (pid.length == 0) {
            return -1;
        }
        [bridge runAsync:^{
            CBPeripheral *p = [bridge peripheralForID:pid];
            if (p) {
                [bridge.central cancelPeripheralConnection:p];
            }
        }];
        return 0;
    }
}

int ble_bridge_discover_services(void *bridgePtr, const char *peripheral_id, const char **service_uuids, int count) {
    @autoreleasepool {
        if (!bridgePtr || !peripheral_id) {
            return -1;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *pid = [NSString stringWithUTF8String:peripheral_id];
        NSArray<CBUUID *> *services = cbuuidsFromCStrings(service_uuids, count);
        [bridge runAsync:^{
            CBPeripheral *p = [bridge peripheralForID:pid];
            if (!p) {
                goBLEOnServicesDiscovered(bridge.goHandle, (char *)[pid UTF8String], NULL, 0, "peripheral not found");
                return;
            }
            [p discoverServices:services];
        }];
        return 0;
    }
}

int ble_bridge_discover_characteristics(void *bridgePtr, const char *peripheral_id, const char *service_uuid, const char **char_uuids, int count) {
    @autoreleasepool {
        if (!bridgePtr || !peripheral_id || !service_uuid) {
            return -1;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *pid = [NSString stringWithUTF8String:peripheral_id];
        NSString *suid = [NSString stringWithUTF8String:service_uuid];
        NSArray<CBUUID *> *chars = cbuuidsFromCStrings(char_uuids, count);
        [bridge runAsync:^{
            CBPeripheral *p = [bridge peripheralForID:pid];
            CBService *svc = [bridge findServiceOnPeripheral:p uuidString:suid];
            if (!svc) {
                goBLEOnCharacteristicsDiscovered(bridge.goHandle, (char *)[pid UTF8String], (char *)[suid UTF8String], NULL, 0, "service not found");
                return;
            }
            [p discoverCharacteristics:chars forService:svc];
        }];
        return 0;
    }
}

int ble_bridge_set_notify(void *bridgePtr, const char *peripheral_id, const char *service_uuid, const char *char_uuid, int enabled) {
    @autoreleasepool {
        if (!bridgePtr || !peripheral_id || !service_uuid || !char_uuid) {
            return -1;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *pid = [NSString stringWithUTF8String:peripheral_id];
        NSString *suid = [NSString stringWithUTF8String:service_uuid];
        NSString *cuid = [NSString stringWithUTF8String:char_uuid];
        [bridge runAsync:^{
            CBPeripheral *p = [bridge peripheralForID:pid];
            CBService *svc = [bridge findServiceOnPeripheral:p uuidString:suid];
            CBCharacteristic *ch = [bridge findCharacteristicOnService:svc uuidString:cuid];
            if (!ch) {
                goBLEOnNotifyStateChanged(bridge.goHandle, (char *)[pid UTF8String], (char *)[suid UTF8String], (char *)[cuid UTF8String], 0, "characteristic not found");
                return;
            }
            [p setNotifyValue:(enabled != 0) forCharacteristic:ch];
        }];
        return 0;
    }
}

int ble_bridge_read_characteristic(void *bridgePtr, const char *peripheral_id, const char *service_uuid, const char *char_uuid) {
    @autoreleasepool {
        if (!bridgePtr || !peripheral_id || !service_uuid || !char_uuid) {
            return -1;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *pid = [NSString stringWithUTF8String:peripheral_id];
        NSString *suid = [NSString stringWithUTF8String:service_uuid];
        NSString *cuid = [NSString stringWithUTF8String:char_uuid];
        [bridge runAsync:^{
            CBPeripheral *p = [bridge peripheralForID:pid];
            CBService *svc = [bridge findServiceOnPeripheral:p uuidString:suid];
            CBCharacteristic *ch = [bridge findCharacteristicOnService:svc uuidString:cuid];
            if (!ch) {
                goBLEOnCharacteristicValue(bridge.goHandle, (char *)[pid UTF8String], (char *)[suid UTF8String], (char *)[cuid UTF8String], NULL, 0, "characteristic not found");
                return;
            }
            [p readValueForCharacteristic:ch];
        }];
        return 0;
    }
}

int ble_bridge_write_characteristic(void *bridgePtr, const char *peripheral_id, const char *service_uuid, const char *char_uuid, const uint8_t *data, int length) {
    @autoreleasepool {
        if (!bridgePtr || !peripheral_id || !service_uuid || !char_uuid || (!data && length > 0)) {
            return -1;
        }
        XMBluetoothBridge *bridge = (__bridge XMBluetoothBridge *)bridgePtr;
        NSString *pid = [NSString stringWithUTF8String:peripheral_id];
        NSString *suid = [NSString stringWithUTF8String:service_uuid];
        NSString *cuid = [NSString stringWithUTF8String:char_uuid];
        NSData *payload = (length > 0) ? [NSData dataWithBytes:data length:(NSUInteger)length] : [NSData data];
        [bridge runAsync:^{
            CBPeripheral *p = [bridge peripheralForID:pid];
            CBService *svc = [bridge findServiceOnPeripheral:p uuidString:suid];
            CBCharacteristic *ch = [bridge findCharacteristicOnService:svc uuidString:cuid];
            if (!ch) {
                goBLEOnCharacteristicWritten(bridge.goHandle, (char *)[pid UTF8String], (char *)[suid UTF8String], (char *)[cuid UTF8String], "characteristic not found");
                return;
            }
            CBCharacteristicWriteType writeType = CBCharacteristicWriteWithResponse;
            if ((ch.properties & CBCharacteristicPropertyWrite) == 0 &&
                (ch.properties & CBCharacteristicPropertyWriteWithoutResponse) != 0) {
                writeType = CBCharacteristicWriteWithoutResponse;
            }
            [p writeValue:payload forCharacteristic:ch type:writeType];
        }];
        return 0;
    }
}
