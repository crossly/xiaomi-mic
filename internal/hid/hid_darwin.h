#ifndef XIAOMI_MIC_HID_DARWIN_H
#define XIAOMI_MIC_HID_DARWIN_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct HIDMonitorContext HIDMonitorContext;
typedef struct HIDKeyMapState HIDKeyMapState;

typedef struct {
    uint64_t src;
    uint64_t dst;
} HIDKeyMapPair;

enum {
    HID_MODE_INACTIVE = 0,
    HID_MODE_SEIZED = 1,
    HID_MODE_MONITORED = 2
};

HIDMonitorContext *hid_monitor_start(uintptr_t goHandle, int *outErr, char *errBuf, size_t errBufLen);
void hid_monitor_stop(HIDMonitorContext *ctx);

HIDKeyMapState *hid_keymap_create(void);
void hid_keymap_destroy(HIDKeyMapState *state);

int hid_keymap_apply(HIDKeyMapState *state, const HIDKeyMapPair *pairs, size_t count, char *errBuf, size_t errBufLen);
int hid_keymap_restore(HIDKeyMapState *state, char *errBuf, size_t errBufLen);

#ifdef __cplusplus
}
#endif

#endif /* XIAOMI_MIC_HID_DARWIN_H */
