//go:build darwin && cgo

#import "injector_darwin.h"

#import <ApplicationServices/ApplicationServices.h>
#import <Cocoa/Cocoa.h>
#import <dispatch/dispatch.h>
#import <stdio.h>
#import <unistd.h>

#define XIAOMI_SYNTHETIC_USER_DATA ((int64_t)0x584D4943)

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

static CGEventSourceRef create_tagged_source(void) {
    CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    if (src) {
        CGEventSourceSetUserData(src, XIAOMI_SYNTHETIC_USER_DATA);
    }
    return src;
}

static void tag_and_post(CGEventRef ev) {
    CGEventSetIntegerValueField(ev, kCGEventSourceUserData, XIAOMI_SYNTHETIC_USER_DATA);
    CGEventPost(kCGHIDEventTap, ev);
}

bool input_is_accessibility_trusted(void) {
    return AXIsProcessTrusted() ? true : false;
}

int input_send_key_combo(uint16_t keyCode, uint64_t modifiers, char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    @autoreleasepool {
        CGEventSourceRef src = create_tagged_source();
        CGEventRef down = CGEventCreateKeyboardEvent(src, (CGKeyCode)keyCode, true);
        CGEventRef up = CGEventCreateKeyboardEvent(src, (CGKeyCode)keyCode, false);
        if (!down || !up) {
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            if (src) CFRelease(src);
            copy_err(errBuf, errBufLen, "CGEventCreateKeyboardEvent failed");
            return -1;
        }

        CGEventSetFlags(down, (CGEventFlags)modifiers);
        CGEventSetFlags(up, (CGEventFlags)modifiers);

        tag_and_post(down);
        usleep(8000);
        tag_and_post(up);

        CFRelease(down);
        CFRelease(up);
        if (src) CFRelease(src);
        return 0;
    }
}

int input_send_modifier_state(uint16_t keyCode, uint64_t flag, bool down, char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    @autoreleasepool {
        CGEventSourceRef src = create_tagged_source();
        CGEventRef ev = CGEventCreateKeyboardEvent(src, (CGKeyCode)keyCode, down);
        if (!ev) {
            if (src) CFRelease(src);
            copy_err(errBuf, errBufLen, "CGEventCreateKeyboardEvent failed for modifier");
            return -1;
        }

        CGEventFlags current = CGEventSourceFlagsState(kCGEventSourceStateHIDSystemState);
        CGEventFlags nextFlags = down ? (current | (CGEventFlags)flag) : (current & ~(CGEventFlags)flag);

        CGEventSetType(ev, kCGEventFlagsChanged);
        CGEventSetFlags(ev, nextFlags);
        tag_and_post(ev);

        CFRelease(ev);
        if (src) CFRelease(src);
        return 0;
    }
}

int input_send_modifier_tap(uint16_t keyCode, uint64_t flag, char *errBuf, size_t errBufLen) {
    if (input_send_modifier_state(keyCode, flag, true, errBuf, errBufLen) != 0) {
        return -1;
    }
    usleep(25000);
    return input_send_modifier_state(keyCode, flag, false, errBuf, errBufLen);
}

static int post_media_key_event(int mediaKey, bool down, char *errBuf, size_t errBufLen) {
    NSUInteger modFlags = down ? 0xa00 : 0xb00;
    NSInteger data1 = ((NSInteger)mediaKey << 16) | ((down ? 0xa : 0xb) << 8);

    NSEvent *ev = [NSEvent otherEventWithType:NSEventTypeSystemDefined
                                     location:NSZeroPoint
                                modifierFlags:modFlags
                                    timestamp:0
                                 windowNumber:0
                                      context:nil
                                      subtype:8
                                        data1:data1
                                        data2:-1];
    if (!ev) {
        copy_err(errBuf, errBufLen, "NSEvent systemDefined creation failed");
        return -1;
    }

    CGEventRef cg = [ev CGEvent];
    if (!cg) {
        copy_err(errBuf, errBufLen, "NSEvent CGEvent conversion failed");
        return -1;
    }
    tag_and_post(cg);
    return 0;
}

int input_send_media_key(int mediaKey, char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    @autoreleasepool {
        if (post_media_key_event(mediaKey, true, errBuf, errBufLen) != 0) {
            return -1;
        }
        usleep(8000);
        return post_media_key_event(mediaKey, false, errBuf, errBufLen);
    }
}

int input_open_application(const char *bundleOrPath, char *errBuf, size_t errBufLen) {
    copy_err(errBuf, errBufLen, "");
    if (!bundleOrPath || bundleOrPath[0] == '\0') {
        copy_err(errBuf, errBufLen, "empty application identifier or path");
        return -1;
    }

    @autoreleasepool {
        NSString *input = [NSString stringWithUTF8String:bundleOrPath];
        if (!input || input.length == 0) {
            copy_err(errBuf, errBufLen, "invalid application identifier or path");
            return -1;
        }

        NSURL *appURL = nil;
        if ([input hasPrefix:@"/"] || [input hasPrefix:@"~"] || [input hasSuffix:@".app"] || [input containsString:@"/"]) {
            NSString *expanded = [input stringByExpandingTildeInPath];
            if ([[NSFileManager defaultManager] fileExistsAtPath:expanded]) {
                appURL = [NSURL fileURLWithPath:expanded];
            }
        } else {
            appURL = [[NSWorkspace sharedWorkspace] URLForApplicationWithBundleIdentifier:input];
        }

        if (!appURL) {
            copy_err(errBuf, errBufLen, "application not found");
            return -1;
        }

        NSWorkspaceOpenConfiguration *cfg = [NSWorkspaceOpenConfiguration configuration];
        __block BOOL finished = NO;
        __block NSError *openErr = nil;
        dispatch_semaphore_t sem = dispatch_semaphore_create(0);

        [[NSWorkspace sharedWorkspace] openApplicationAtURL:appURL
                                              configuration:cfg
                                          completionHandler:^(NSRunningApplication * _Nullable app, NSError * _Nullable error) {
            (void)app;
            openErr = error;
            finished = YES;
            dispatch_semaphore_signal(sem);
        }];

        if ([NSThread isMainThread]) {
            NSDate *deadline = [NSDate dateWithTimeIntervalSinceNow:5.0];
            while (!finished && [deadline timeIntervalSinceNow] > 0) {
                [[NSRunLoop currentRunLoop] runMode:NSDefaultRunLoopMode
                                         beforeDate:[NSDate dateWithTimeIntervalSinceNow:0.02]];
            }
        } else {
            dispatch_time_t timeout = dispatch_time(DISPATCH_TIME_NOW, (int64_t)(5 * NSEC_PER_SEC));
            dispatch_semaphore_wait(sem, timeout);
        }

        if (!finished) {
            copy_err(errBuf, errBufLen, "timed out waiting to open application");
            return -1;
        }
        if (openErr != nil) {
            copy_err(errBuf, errBufLen, [[openErr localizedDescription] UTF8String]);
            return -1;
        }
        return 0;
    }
}
