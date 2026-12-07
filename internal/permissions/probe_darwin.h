#ifndef XIAOMI_MIC_PERMISSIONS_DARWIN_H
#define XIAOMI_MIC_PERMISSIONS_DARWIN_H

#include <stdbool.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

enum {
    PERM_STATUS_GRANTED = 0,
    PERM_STATUS_DENIED = 1,
    PERM_STATUS_NOT_DETERMINED = 2,
    PERM_STATUS_RESTRICTED = 3,
    PERM_STATUS_UNAVAILABLE = 4
};

enum {
    PERM_KIND_BLUETOOTH = 0,
    PERM_KIND_INPUT_MONITORING = 1,
    PERM_KIND_ACCESSIBILITY = 2,
    PERM_KIND_MICROPHONE = 3
};

typedef struct {
    int bluetooth;
    int inputMonitoring;
    int accessibility;
    int microphone;
} PermProbeResult;

PermProbeResult perm_probe_all(void);
bool perm_request(int kind);
int perm_open_url(const char *urlStr, char *errBuf, size_t errBufLen);

#ifdef __cplusplus
}
#endif

#endif /* XIAOMI_MIC_PERMISSIONS_DARWIN_H */
