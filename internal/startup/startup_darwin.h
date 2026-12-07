#ifndef XIAOMI_MIC_STARTUP_DARWIN_H
#define XIAOMI_MIC_STARTUP_DARWIN_H

#include <stdbool.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

enum {
    STARTUP_STATE_ENABLED = 0,
    STARTUP_STATE_REQUIRES_APPROVAL = 1,
    STARTUP_STATE_NOT_REGISTERED = 2,
    STARTUP_STATE_NOT_FOUND = 3,
    STARTUP_STATE_UNSUPPORTED = 4
};

int startup_status(void);
int startup_set_enabled(bool enabled, int *outState, char *errBuf, size_t errBufLen);
int startup_open_login_items_settings(char *errBuf, size_t errBufLen);

#ifdef __cplusplus
}
#endif

#endif /* XIAOMI_MIC_STARTUP_DARWIN_H */
