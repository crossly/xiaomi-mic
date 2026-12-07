//go:build darwin && cgo

#include "hid_darwin.h"
#include "_cgo_export.h"

#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/IOReturn.h>
#include <IOKit/hid/IOHIDDevice.h>
#include <IOKit/hid/IOHIDKeys.h>
#include <IOKit/hid/IOHIDManager.h>
#include <IOKit/hid/IOHIDProperties.h>
#include <IOKit/hidsystem/IOHIDEventSystemClient.h>
#include <IOKit/hidsystem/IOHIDParameter.h>
#include <IOKit/hidsystem/IOHIDServiceClient.h>
#include <mach/mach_error.h>
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define XIAOMI_VENDOR_ID 0x2717
#define XIAOMI_PRODUCT_ID 0x32B8

extern IOHIDEventSystemClientRef IOHIDEventSystemClientCreate(CFAllocatorRef allocator);

typedef struct HIDDeviceEntry {
    IOHIDDeviceRef device;
    uint8_t *reportBuf;
    CFIndex reportBufLen;
    int mode;
    struct HIDMonitorContext *ctx;
    struct HIDDeviceEntry *next;
} HIDDeviceEntry;

struct HIDMonitorContext {
    uintptr_t goHandle;
    pthread_t thread;
    pthread_mutex_t lock;
    pthread_cond_t readyCond;
    int ready;
    int stopping;
    int startErr;
    char startErrMsg[256];
    CFRunLoopRef runLoop;
    CFRunLoopSourceRef stopSource;
    IOHIDManagerRef manager;
    HIDDeviceEntry *devices;
    char lastDeviceErr[256];
};

typedef struct HIDKeyMapBackup {
    uint64_t registryID;
    CFArrayRef originalMapping;
    struct HIDKeyMapBackup *next;
} HIDKeyMapBackup;

struct HIDKeyMapState {
    pthread_mutex_t lock;
    HIDKeyMapBackup *backups;
};

static void copy_err(char *dst, size_t dstLen, const char *msg) {
    if (!dst || dstLen == 0) {
        return;
    }
    if (!msg) {
        dst[0] = '\0';
        return;
    }
    snprintf(dst, dstLen, "%s", msg);
}

static void format_ioreturn(char *dst, size_t dstLen, const char *prefix, IOReturn ret) {
    if (!dst || dstLen == 0) {
        return;
    }
    const char *merr = mach_error_string(ret);
    snprintf(dst, dstLen, "%s: %s (0x%08x)", prefix, merr ? merr : "unknown IOReturn", (unsigned int)ret);
}

static void emit_status(HIDMonitorContext *ctx) {
    int count = 0;
    int seizedCount = 0;
    int monitoredCount = 0;
    char errCopy[256];

    pthread_mutex_lock(&ctx->lock);
    for (HIDDeviceEntry *e = ctx->devices; e != NULL; e = e->next) {
        count++;
        if (e->mode == HID_MODE_SEIZED) {
            seizedCount++;
        } else if (e->mode == HID_MODE_MONITORED) {
            monitoredCount++;
        }
    }
    snprintf(errCopy, sizeof(errCopy), "%s", ctx->lastDeviceErr);
    pthread_mutex_unlock(&ctx->lock);

    int openCount = seizedCount + monitoredCount;
    int connected = openCount > 0 ? 1 : 0;
    int mode = HID_MODE_INACTIVE;
    if (openCount > 0) {
        if (seizedCount == openCount) {
            mode = HID_MODE_SEIZED;
        } else {
            mode = HID_MODE_MONITORED;
        }
    }

    goHIDStatusCallback(ctx->goHandle, connected, mode, count, errCopy);
}

static void input_report_callback(
    void *context,
    IOReturn result,
    void *sender,
    IOHIDReportType type,
    uint32_t reportID,
    uint8_t *report,
    CFIndex reportLength
) {
    (void)sender;
    (void)type;
    (void)reportID;

    if (result != kIOReturnSuccess || !context || !report || reportLength <= 0) {
        return;
    }

    HIDDeviceEntry *entry = (HIDDeviceEntry *)context;
    HIDMonitorContext *ctx = entry->ctx;
    if (!ctx) {
        return;
    }

    goHIDReportCallback(ctx->goHandle, report, (size_t)reportLength);
}

static void device_matching_callback(void *context, IOReturn result, void *sender, IOHIDDeviceRef device) {
    (void)result;
    (void)sender;
    if (!context || !device) {
        return;
    }

    HIDMonitorContext *ctx = (HIDMonitorContext *)context;

    pthread_mutex_lock(&ctx->lock);
    if (ctx->stopping) {
        pthread_mutex_unlock(&ctx->lock);
        return;
    }
    for (HIDDeviceEntry *it = ctx->devices; it != NULL; it = it->next) {
        if (it->device == device) {
            pthread_mutex_unlock(&ctx->lock);
            return;
        }
    }
    pthread_mutex_unlock(&ctx->lock);

    int mode = HID_MODE_INACTIVE;
    char openErr[256] = {0};

    IOReturn ret = IOHIDDeviceOpen(device, kIOHIDOptionsTypeSeizeDevice);
    if (ret == kIOReturnSuccess) {
        mode = HID_MODE_SEIZED;
    } else {
        ret = IOHIDDeviceOpen(device, kIOHIDOptionsTypeNone);
        if (ret == kIOReturnSuccess) {
            mode = HID_MODE_MONITORED;
        } else {
            format_ioreturn(openErr, sizeof(openErr), "IOHIDDeviceOpen failed", ret);
        }
    }

    CFIndex bufLen = 64;
    CFTypeRef maxSizeProp = IOHIDDeviceGetProperty(device, CFSTR(kIOHIDMaxInputReportSizeKey));
    if (maxSizeProp && CFGetTypeID(maxSizeProp) == CFNumberGetTypeID()) {
        int32_t val = 0;
        if (CFNumberGetValue((CFNumberRef)maxSizeProp, kCFNumberSInt32Type, &val) && val > 0) {
            bufLen = (CFIndex)val;
        }
    }
    if (bufLen < 64) {
        bufLen = 64;
    }
    if (bufLen > 4096) {
        bufLen = 4096;
    }

    HIDDeviceEntry *entry = (HIDDeviceEntry *)calloc(1, sizeof(HIDDeviceEntry));
    if (!entry) {
        if (mode != HID_MODE_INACTIVE) {
            IOHIDDeviceClose(device, kIOHIDOptionsTypeNone);
        }
        return;
    }
    entry->reportBuf = (uint8_t *)calloc((size_t)bufLen, 1);
    if (!entry->reportBuf) {
        free(entry);
        if (mode != HID_MODE_INACTIVE) {
            IOHIDDeviceClose(device, kIOHIDOptionsTypeNone);
        }
        return;
    }

    CFRetain(device);
    entry->device = device;
    entry->reportBufLen = bufLen;
    entry->mode = mode;
    entry->ctx = ctx;

    if (mode != HID_MODE_INACTIVE) {
        IOHIDDeviceRegisterInputReportCallback(
            device,
            entry->reportBuf,
            entry->reportBufLen,
            input_report_callback,
            entry
        );
    }

    pthread_mutex_lock(&ctx->lock);
    entry->next = ctx->devices;
    ctx->devices = entry;
    if (openErr[0] != '\0') {
        snprintf(ctx->lastDeviceErr, sizeof(ctx->lastDeviceErr), "%s", openErr);
    } else {
        ctx->lastDeviceErr[0] = '\0';
    }
    pthread_mutex_unlock(&ctx->lock);

    emit_status(ctx);
}

static void close_and_free_device_entry(HIDDeviceEntry *entry) {
    if (!entry) {
        return;
    }
    if (entry->device) {
        if (entry->mode != HID_MODE_INACTIVE) {
            IOHIDDeviceRegisterInputReportCallback(entry->device, entry->reportBuf, entry->reportBufLen, NULL, NULL);
            IOHIDDeviceClose(entry->device, kIOHIDOptionsTypeNone);
        }
        CFRelease(entry->device);
    }
    free(entry->reportBuf);
    free(entry);
}

static void device_removal_callback(void *context, IOReturn result, void *sender, IOHIDDeviceRef device) {
    (void)result;
    (void)sender;
    if (!context || !device) {
        return;
    }

    HIDMonitorContext *ctx = (HIDMonitorContext *)context;
    HIDDeviceEntry *removed = NULL;

    pthread_mutex_lock(&ctx->lock);
    HIDDeviceEntry **prev = &ctx->devices;
    while (*prev != NULL) {
        if ((*prev)->device == device) {
            removed = *prev;
            *prev = removed->next;
            removed->next = NULL;
            break;
        }
        prev = &(*prev)->next;
    }
    pthread_mutex_unlock(&ctx->lock);

    if (removed) {
        close_and_free_device_entry(removed);
        emit_status(ctx);
    }
}

static void stop_source_perform(void *info) {
    (void)info;
    CFRunLoopStop(CFRunLoopGetCurrent());
}

static void *hid_thread_main(void *arg) {
    HIDMonitorContext *ctx = (HIDMonitorContext *)arg;
    pthread_setname_np("xiaomi-mic.hid");

    CFRunLoopRef rl = CFRunLoopGetCurrent();
    CFRetain(rl);

    CFRunLoopSourceContext sourceCtx;
    memset(&sourceCtx, 0, sizeof(sourceCtx));
    sourceCtx.perform = stop_source_perform;
    CFRunLoopSourceRef stopSource = CFRunLoopSourceCreate(kCFAllocatorDefault, 0, &sourceCtx);

    IOHIDManagerRef mgr = IOHIDManagerCreate(kCFAllocatorDefault, kIOHIDOptionsTypeNone);
    if (!mgr || !stopSource) {
        if (mgr) CFRelease(mgr);
        if (stopSource) CFRelease(stopSource);
        CFRelease(rl);
        pthread_mutex_lock(&ctx->lock);
        ctx->startErr = -1;
        copy_err(ctx->startErrMsg, sizeof(ctx->startErrMsg), "failed to create IOHIDManager or CFRunLoopSource");
        ctx->ready = 1;
        pthread_cond_signal(&ctx->readyCond);
        pthread_mutex_unlock(&ctx->lock);
        return NULL;
    }

    CFMutableDictionaryRef matching = CFDictionaryCreateMutable(
        kCFAllocatorDefault, 2, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    int32_t vid = XIAOMI_VENDOR_ID;
    int32_t pid = XIAOMI_PRODUCT_ID;
    CFNumberRef vidNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberSInt32Type, &vid);
    CFNumberRef pidNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberSInt32Type, &pid);
    if (matching && vidNum && pidNum) {
        CFDictionarySetValue(matching, CFSTR(kIOHIDVendorIDKey), vidNum);
        CFDictionarySetValue(matching, CFSTR(kIOHIDProductIDKey), pidNum);
    }
    if (vidNum) CFRelease(vidNum);
    if (pidNum) CFRelease(pidNum);

    IOHIDManagerSetDeviceMatching(mgr, matching);
    if (matching) CFRelease(matching);

    IOHIDManagerRegisterDeviceMatchingCallback(mgr, device_matching_callback, ctx);
    IOHIDManagerRegisterDeviceRemovalCallback(mgr, device_removal_callback, ctx);

    CFRunLoopAddSource(rl, stopSource, kCFRunLoopDefaultMode);
    IOHIDManagerScheduleWithRunLoop(mgr, rl, kCFRunLoopDefaultMode);

    IOReturn openRet = IOHIDManagerOpen(mgr, kIOHIDOptionsTypeNone);
    if (openRet != kIOReturnSuccess) {
        IOHIDManagerUnscheduleFromRunLoop(mgr, rl, kCFRunLoopDefaultMode);
        CFRunLoopRemoveSource(rl, stopSource, kCFRunLoopDefaultMode);
        CFRelease(mgr);
        CFRelease(stopSource);
        CFRelease(rl);
        pthread_mutex_lock(&ctx->lock);
        ctx->startErr = (int)openRet;
        format_ioreturn(ctx->startErrMsg, sizeof(ctx->startErrMsg), "IOHIDManagerOpen failed", openRet);
        ctx->ready = 1;
        pthread_cond_signal(&ctx->readyCond);
        pthread_mutex_unlock(&ctx->lock);
        return NULL;
    }

    pthread_mutex_lock(&ctx->lock);
    ctx->runLoop = rl;
    ctx->stopSource = stopSource;
    ctx->manager = mgr;
    ctx->startErr = 0;
    ctx->ready = 1;
    int shouldStop = ctx->stopping;
    pthread_cond_signal(&ctx->readyCond);
    pthread_mutex_unlock(&ctx->lock);

    if (!shouldStop) {
        CFRunLoopRun();
    }

    // Teardown on the HID thread before exiting.
    pthread_mutex_lock(&ctx->lock);
    HIDDeviceEntry *head = ctx->devices;
    ctx->devices = NULL;
    pthread_mutex_unlock(&ctx->lock);

    while (head != NULL) {
        HIDDeviceEntry *next = head->next;
        head->next = NULL;
        close_and_free_device_entry(head);
        head = next;
    }

    IOHIDManagerRegisterDeviceMatchingCallback(mgr, NULL, NULL);
    IOHIDManagerRegisterDeviceRemovalCallback(mgr, NULL, NULL);
    IOHIDManagerUnscheduleFromRunLoop(mgr, rl, kCFRunLoopDefaultMode);
    IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
    CFRelease(mgr);

    CFRunLoopRemoveSource(rl, stopSource, kCFRunLoopDefaultMode);
    return NULL;
}

HIDMonitorContext *hid_monitor_start(uintptr_t goHandle, int *outErr, char *errBuf, size_t errBufLen) {
    if (outErr) *outErr = 0;
    copy_err(errBuf, errBufLen, "");

    HIDMonitorContext *ctx = (HIDMonitorContext *)calloc(1, sizeof(HIDMonitorContext));
    if (!ctx) {
        if (outErr) *outErr = -1;
        copy_err(errBuf, errBufLen, "out of memory");
        return NULL;
    }

    ctx->goHandle = goHandle;
    pthread_mutex_init(&ctx->lock, NULL);
    pthread_cond_init(&ctx->readyCond, NULL);

    int rc = pthread_create(&ctx->thread, NULL, hid_thread_main, ctx);
    if (rc != 0) {
        if (outErr) *outErr = rc;
        copy_err(errBuf, errBufLen, "pthread_create failed");
        pthread_cond_destroy(&ctx->readyCond);
        pthread_mutex_destroy(&ctx->lock);
        free(ctx);
        return NULL;
    }

    pthread_mutex_lock(&ctx->lock);
    while (!ctx->ready) {
        pthread_cond_wait(&ctx->readyCond, &ctx->lock);
    }
    int startErr = ctx->startErr;
    char startMsg[256];
    snprintf(startMsg, sizeof(startMsg), "%s", ctx->startErrMsg);
    pthread_mutex_unlock(&ctx->lock);

    if (startErr != 0) {
        pthread_join(ctx->thread, NULL);
        if (outErr) *outErr = startErr;
        copy_err(errBuf, errBufLen, startMsg);
        pthread_cond_destroy(&ctx->readyCond);
        pthread_mutex_destroy(&ctx->lock);
        free(ctx);
        return NULL;
    }

    return ctx;
}

void hid_monitor_stop(HIDMonitorContext *ctx) {
    if (!ctx) {
        return;
    }

    pthread_mutex_lock(&ctx->lock);
    ctx->stopping = 1;
    CFRunLoopRef rl = ctx->runLoop;
    CFRunLoopSourceRef stopSource = ctx->stopSource;
    if (rl && stopSource) {
        CFRunLoopSourceSignal(stopSource);
        CFRunLoopWakeUp(rl);
    }
    pthread_mutex_unlock(&ctx->lock);

    pthread_join(ctx->thread, NULL);

    if (stopSource) {
        CFRelease(stopSource);
    }
    if (rl) {
        CFRelease(rl);
    }

    pthread_cond_destroy(&ctx->readyCond);
    pthread_mutex_destroy(&ctx->lock);
    free(ctx);
}

static IOHIDEventSystemClientRef create_hid_event_client(void) {
    IOHIDEventSystemClientRef client = IOHIDEventSystemClientCreate(kCFAllocatorDefault);
    if (!client) {
        client = IOHIDEventSystemClientCreateSimpleClient(kCFAllocatorDefault);
    }
    return client;
}

static int is_xiaomi_service(IOHIDServiceClientRef service) {
    int32_t vid = 0;
    int32_t pid = 0;

    CFTypeRef vidProp = IOHIDServiceClientCopyProperty(service, CFSTR(kIOHIDVendorIDKey));
    if (vidProp) {
        if (CFGetTypeID(vidProp) == CFNumberGetTypeID()) {
            CFNumberGetValue((CFNumberRef)vidProp, kCFNumberSInt32Type, &vid);
        }
        CFRelease(vidProp);
    }

    CFTypeRef pidProp = IOHIDServiceClientCopyProperty(service, CFSTR(kIOHIDProductIDKey));
    if (pidProp) {
        if (CFGetTypeID(pidProp) == CFNumberGetTypeID()) {
            CFNumberGetValue((CFNumberRef)pidProp, kCFNumberSInt32Type, &pid);
        }
        CFRelease(pidProp);
    }

    return vid == XIAOMI_VENDOR_ID && pid == XIAOMI_PRODUCT_ID;
}

static uint64_t get_service_registry_id(IOHIDServiceClientRef service) {
    uint64_t regID = 0;
    CFTypeRef regProp = IOHIDServiceClientGetRegistryID(service);
    if (regProp && CFGetTypeID(regProp) == CFNumberGetTypeID()) {
        CFNumberGetValue((CFNumberRef)regProp, kCFNumberSInt64Type, &regID);
    }
    return regID;
}

static HIDKeyMapBackup *find_backup_locked(HIDKeyMapState *state, uint64_t regID) {
    for (HIDKeyMapBackup *b = state->backups; b != NULL; b = b->next) {
        if (b->registryID == regID) {
            return b;
        }
    }
    return NULL;
}

static void snapshot_service_locked(HIDKeyMapState *state, IOHIDServiceClientRef service, uint64_t regID) {
    if (find_backup_locked(state, regID) != NULL) {
        return;
    }

    HIDKeyMapBackup *b = (HIDKeyMapBackup *)calloc(1, sizeof(HIDKeyMapBackup));
    if (!b) {
        return;
    }
    b->registryID = regID;

    CFTypeRef existing = IOHIDServiceClientCopyProperty(service, CFSTR(kIOHIDUserKeyUsageMapKey));
    if (existing) {
        if (CFGetTypeID(existing) == CFArrayGetTypeID()) {
            b->originalMapping = (CFArrayRef)existing;
        } else {
            CFRelease(existing);
        }
    }

    b->next = state->backups;
    state->backups = b;
}

static CFArrayRef create_keymap_array(const HIDKeyMapPair *pairs, size_t count) {
    CFMutableArrayRef arr = CFArrayCreateMutable(
        kCFAllocatorDefault, (CFIndex)count, &kCFTypeArrayCallBacks);
    if (!arr) {
        return NULL;
    }

    for (size_t i = 0; i < count; i++) {
        CFMutableDictionaryRef dict = CFDictionaryCreateMutable(
            kCFAllocatorDefault, 2, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
        if (!dict) {
            CFRelease(arr);
            return NULL;
        }
        int64_t srcVal = (int64_t)pairs[i].src;
        int64_t dstVal = (int64_t)pairs[i].dst;
        CFNumberRef srcNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberSInt64Type, &srcVal);
        CFNumberRef dstNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberSInt64Type, &dstVal);
        if (srcNum && dstNum) {
            CFDictionarySetValue(dict, CFSTR(kIOHIDKeyboardModifierMappingSrcKey), srcNum);
            CFDictionarySetValue(dict, CFSTR(kIOHIDKeyboardModifierMappingDstKey), dstNum);
            CFArrayAppendValue(arr, dict);
        }
        if (srcNum) CFRelease(srcNum);
        if (dstNum) CFRelease(dstNum);
        CFRelease(dict);
    }
    return arr;
}

HIDKeyMapState *hid_keymap_create(void) {
    HIDKeyMapState *state = (HIDKeyMapState *)calloc(1, sizeof(HIDKeyMapState));
    if (!state) {
        return NULL;
    }
    pthread_mutex_init(&state->lock, NULL);
    return state;
}

static void free_backups_locked(HIDKeyMapState *state) {
    HIDKeyMapBackup *b = state->backups;
    state->backups = NULL;
    while (b != NULL) {
        HIDKeyMapBackup *next = b->next;
        if (b->originalMapping) {
            CFRelease(b->originalMapping);
        }
        free(b);
        b = next;
    }
}

void hid_keymap_destroy(HIDKeyMapState *state) {
    if (!state) {
        return;
    }
    pthread_mutex_lock(&state->lock);
    free_backups_locked(state);
    pthread_mutex_unlock(&state->lock);
    pthread_mutex_destroy(&state->lock);
    free(state);
}

int hid_keymap_apply(HIDKeyMapState *state, const HIDKeyMapPair *pairs, size_t count, char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    if (!state || !pairs || count == 0) {
        copy_err(errBuf, errBufLen, "invalid keymap arguments");
        return -1;
    }

    IOHIDEventSystemClientRef client = create_hid_event_client();
    if (!client) {
        copy_err(errBuf, errBufLen, "IOHIDEventSystemClientCreate failed");
        return -1;
    }

    CFArrayRef services = IOHIDEventSystemClientCopyServices(client);
    if (!services) {
        CFRelease(client);
        copy_err(errBuf, errBufLen, "IOHIDEventSystemClientCopyServices returned null");
        return -1;
    }

    int matched = 0;
    int applied = 0;
    CFIndex n = CFArrayGetCount(services);

    pthread_mutex_lock(&state->lock);
    for (CFIndex i = 0; i < n; i++) {
        IOHIDServiceClientRef service = (IOHIDServiceClientRef)CFArrayGetValueAtIndex(services, i);
        if (!service || !is_xiaomi_service(service)) {
            continue;
        }
        matched++;
        uint64_t regID = get_service_registry_id(service);
        snapshot_service_locked(state, service, regID);

        // macOS 15+ subtlety: apply the voice entry alone first, then apply the
        // full mapping table if additional entries (e.g., power suppression) exist.
        CFArrayRef voiceOnly = create_keymap_array(&pairs[0], 1);
        if (!voiceOnly) {
            continue;
        }
        Boolean ok = IOHIDServiceClientSetProperty(service, CFSTR(kIOHIDUserKeyUsageMapKey), voiceOnly);
        CFRelease(voiceOnly);

        if (count > 1) {
            CFArrayRef fullArr = create_keymap_array(pairs, count);
            if (fullArr) {
                ok = IOHIDServiceClientSetProperty(service, CFSTR(kIOHIDUserKeyUsageMapKey), fullArr);
                CFRelease(fullArr);
            } else {
                ok = false;
            }
        }
        if (ok) {
            applied++;
        }
    }
    pthread_mutex_unlock(&state->lock);

    CFRelease(services);
    CFRelease(client);

    if (matched == 0) {
        copy_err(errBuf, errBufLen, "no matching Xiaomi HID service found");
        return -2;
    }
    if (applied == 0) {
        copy_err(errBuf, errBufLen, "IOHIDServiceClientSetProperty failed for matching Xiaomi services");
        return -1;
    }
    return 0;
}

int hid_keymap_restore(HIDKeyMapState *state, char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    if (!state) {
        return 0;
    }

    pthread_mutex_lock(&state->lock);
    if (!state->backups) {
        pthread_mutex_unlock(&state->lock);
        return 0;
    }

    IOHIDEventSystemClientRef client = create_hid_event_client();
    CFArrayRef services = client ? IOHIDEventSystemClientCopyServices(client) : NULL;
    CFArrayRef emptyArr = CFArrayCreate(kCFAllocatorDefault, NULL, 0, &kCFTypeArrayCallBacks);

    if (services) {
        CFIndex n = CFArrayGetCount(services);
        for (CFIndex i = 0; i < n; i++) {
            IOHIDServiceClientRef service = (IOHIDServiceClientRef)CFArrayGetValueAtIndex(services, i);
            if (!service || !is_xiaomi_service(service)) {
                continue;
            }
            uint64_t regID = get_service_registry_id(service);
            HIDKeyMapBackup *backup = find_backup_locked(state, regID);
            if (!backup) {
                continue;
            }
            CFArrayRef toRestore = backup->originalMapping ? backup->originalMapping : emptyArr;
            if (toRestore) {
                IOHIDServiceClientSetProperty(service, CFSTR(kIOHIDUserKeyUsageMapKey), toRestore);
            }
        }
    }

    free_backups_locked(state);
    pthread_mutex_unlock(&state->lock);

    if (emptyArr) CFRelease(emptyArr);
    if (services) CFRelease(services);
    if (client) CFRelease(client);
    return 0;
}
