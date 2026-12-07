//go:build darwin && cgo

#import "probe_darwin.h"

#import <AVFoundation/AVFoundation.h>
#import <ApplicationServices/ApplicationServices.h>
#import <Cocoa/Cocoa.h>
#import <CoreBluetooth/CoreBluetooth.h>
#import <IOKit/hidsystem/IOHIDLib.h>
#import <dispatch/dispatch.h>
#import <stdio.h>

static int probe_bluetooth(void) {
    if (@available(macOS 10.15, *)) {
        switch (CBManager.authorization) {
            case CBManagerAuthorizationAllowedAlways:
                return PERM_STATUS_GRANTED;
            case CBManagerAuthorizationDenied:
                return PERM_STATUS_DENIED;
            case CBManagerAuthorizationNotDetermined:
                return PERM_STATUS_NOT_DETERMINED;
            case CBManagerAuthorizationRestricted:
                return PERM_STATUS_RESTRICTED;
            default:
                return PERM_STATUS_UNAVAILABLE;
        }
    }
    return PERM_STATUS_UNAVAILABLE;
}

static int probe_input_monitoring(void) {
    if (@available(macOS 10.15, *)) {
        switch (IOHIDCheckAccess(kIOHIDRequestTypeListenEvent)) {
            case kIOHIDAccessTypeGranted:
                return PERM_STATUS_GRANTED;
            case kIOHIDAccessTypeDenied:
                return PERM_STATUS_DENIED;
            case kIOHIDAccessTypeUnknown:
                return PERM_STATUS_NOT_DETERMINED;
            default:
                return PERM_STATUS_UNAVAILABLE;
        }
    }
    return PERM_STATUS_GRANTED;
}

static int probe_accessibility(void) {
    return AXIsProcessTrusted() ? PERM_STATUS_GRANTED : PERM_STATUS_DENIED;
}

static int probe_microphone(void) {
    AVAuthorizationStatus st = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
    switch (st) {
        case AVAuthorizationStatusAuthorized:
            return PERM_STATUS_GRANTED;
        case AVAuthorizationStatusDenied:
            return PERM_STATUS_DENIED;
        case AVAuthorizationStatusNotDetermined:
            return PERM_STATUS_NOT_DETERMINED;
        case AVAuthorizationStatusRestricted:
            return PERM_STATUS_RESTRICTED;
        default:
            return PERM_STATUS_UNAVAILABLE;
    }
}

PermProbeResult perm_probe_all(void) {
    PermProbeResult res;
    @autoreleasepool {
        res.bluetooth = probe_bluetooth();
        res.inputMonitoring = probe_input_monitoring();
        res.accessibility = probe_accessibility();
        res.microphone = probe_microphone();
    }
    return res;
}

int perm_open_url(const char *urlStr, char *errBuf, size_t errBufLen) {
    if (errBuf && errBufLen > 0) {
        errBuf[0] = '\0';
    }
    if (!urlStr || urlStr[0] == '\0') {
        if (errBuf && errBufLen > 0) {
            snprintf(errBuf, errBufLen, "empty settings URL");
        }
        return -1;
    }

    @autoreleasepool {
        NSString *str = [NSString stringWithUTF8String:urlStr];
        NSURL *url = str ? [NSURL URLWithString:str] : nil;
        if (!url) {
            if (errBuf && errBufLen > 0) {
                snprintf(errBuf, errBufLen, "invalid settings URL");
            }
            return -1;
        }
        BOOL ok = [[NSWorkspace sharedWorkspace] openURL:url];
        if (!ok) {
            if (errBuf && errBufLen > 0) {
                snprintf(errBuf, errBufLen, "NSWorkspace openURL failed");
            }
            return -1;
        }
        return 0;
    }
}

bool perm_request(int kind) {
    @autoreleasepool {
        switch (kind) {
            case PERM_KIND_INPUT_MONITORING:
                if (@available(macOS 10.15, *)) {
                    return IOHIDRequestAccess(kIOHIDRequestTypeListenEvent);
                }
                return true;

            case PERM_KIND_ACCESSIBILITY: {
                CFDictionaryRef opts = (__bridge CFDictionaryRef)@{
                    (__bridge id)kAXTrustedCheckOptionPrompt: @YES
                };
                return AXIsProcessTrustedWithOptions(opts) ? true : false;
            }

            case PERM_KIND_MICROPHONE: {
                AVAuthorizationStatus cur = [AVCaptureDevice authorizationStatusForMediaType:AVMediaTypeAudio];
                if (cur == AVAuthorizationStatusAuthorized) {
                    return true;
                }
                if (cur != AVAuthorizationStatusNotDetermined) {
                    return false;
                }
                __block BOOL granted = NO;
                __block BOOL finished = NO;
                dispatch_semaphore_t sem = dispatch_semaphore_create(0);
                [AVCaptureDevice requestAccessForMediaType:AVMediaTypeAudio
                                         completionHandler:^(BOOL g) {
                    granted = g;
                    finished = YES;
                    dispatch_semaphore_signal(sem);
                }];
                if ([NSThread isMainThread]) {
                    NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:60.0];
                    while (!finished && [deadline timeIntervalSinceNow] > 0) {
                        [[NSRunLoop currentRunLoop] runMode:NSDefaultRunLoopMode
                                                 beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.05]];
                    }
                } else {
                    dispatch_time_t timeout = dispatch_time(DISPATCH_TIME_NOW, (int64_t)(60 * NSEC_PER_SEC));
                    dispatch_semaphore_wait(sem, timeout);
                }
                return granted ? true : false;
            }

            case PERM_KIND_BLUETOOTH:
                if (probe_bluetooth() == PERM_STATUS_GRANTED) {
                    return true;
                }
                perm_open_url("x-apple.systempreferences:com.apple.preference.security?Privacy_Bluetooth", NULL, 0);
                return probe_bluetooth() == PERM_STATUS_GRANTED;

            default:
                return false;
        }
    }
}
