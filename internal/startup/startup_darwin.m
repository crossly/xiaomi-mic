//go:build darwin && cgo

#import "startup_darwin.h"

#import <Foundation/Foundation.h>
#import <ServiceManagement/ServiceManagement.h>
#import <stdio.h>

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

API_AVAILABLE(macos(13.0))
static int map_sm_status(SMAppServiceStatus st) {
    switch (st) {
        case SMAppServiceStatusEnabled:
            return STARTUP_STATE_ENABLED;
        case SMAppServiceStatusRequiresApproval:
            return STARTUP_STATE_REQUIRES_APPROVAL;
        case SMAppServiceStatusNotRegistered:
            return STARTUP_STATE_NOT_REGISTERED;
        case SMAppServiceStatusNotFound:
            return STARTUP_STATE_NOT_FOUND;
        default:
            return STARTUP_STATE_NOT_FOUND;
    }
}

int startup_status(void) {
    @autoreleasepool {
        if (@available(macOS 13.0, *)) {
            return map_sm_status(SMAppService.mainAppService.status);
        }
        return STARTUP_STATE_UNSUPPORTED;
    }
}

int startup_set_enabled(bool enabled, int *outState, char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    @autoreleasepool {
        if (@available(macOS 13.0, *)) {
            SMAppService *svc = SMAppService.mainAppService;
            NSError *err = nil;
            BOOL ok = NO;
            if (enabled) {
                ok = [svc registerAndReturnError:&err];
            } else {
                ok = [svc unregisterAndReturnError:&err];
            }
            if (outState) {
                *outState = map_sm_status(svc.status);
            }
            if (!ok) {
                const char *desc = err ? [[err localizedDescription] UTF8String] : "SMAppService operation failed";
                copy_err(errBuf, errBufLen, desc);
                return -1;
            }
            return 0;
        }
        if (outState) {
            *outState = STARTUP_STATE_UNSUPPORTED;
        }
        copy_err(errBuf, errBufLen, "SMAppService requires macOS 13.0 or later");
        return -1;
    }
}

int startup_open_login_items_settings(char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    @autoreleasepool {
        if (@available(macOS 13.0, *)) {
            [SMAppService openSystemSettingsLoginItems];
            return 0;
        }
        copy_err(errBuf, errBufLen, "SMAppService requires macOS 13.0 or later");
        return -1;
    }
}
