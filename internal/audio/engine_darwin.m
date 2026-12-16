#import <AVFoundation/AVFoundation.h>
#import <AudioToolbox/AudioToolbox.h>
#import <CoreAudio/CoreAudio.h>
#import <Foundation/Foundation.h>
#import <os/lock.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

#import "devices_darwin.h"
#import "engine_darwin.h"

#define XM_RING_CAP 32768
#define XM_RING_MASK (XM_RING_CAP - 1)

typedef struct {
    os_unfair_lock lock;
    float buf[XM_RING_CAP];
    int read_pos;
    int write_pos;
    int count;
    _Atomic int count_atomic;
} XMAudioRing;

static void xmRingInit(XMAudioRing *r) {
    r->lock = OS_UNFAIR_LOCK_INIT;
    r->read_pos = 0;
    r->write_pos = 0;
    r->count = 0;
    atomic_store_explicit(&r->count_atomic, 0, memory_order_relaxed);
    memset(r->buf, 0, sizeof(r->buf));
}

static int xmRingWrite(XMAudioRing *r, const float *samples, int count) {
    if (!r || !samples || count <= 0) {
        return 0;
    }
    os_unfair_lock_lock(&r->lock);
    if (count >= XM_RING_CAP) {
        const float *tail = samples + (count - XM_RING_CAP);
        memcpy(r->buf, tail, (size_t)XM_RING_CAP * sizeof(float));
        r->read_pos = 0;
        r->write_pos = 0;
        r->count = XM_RING_CAP;
        atomic_store_explicit(&r->count_atomic, XM_RING_CAP, memory_order_release);
        os_unfair_lock_unlock(&r->lock);
        return XM_RING_CAP;
    }

    int overflow = r->count + count - XM_RING_CAP;
    if (overflow > 0) {
        r->read_pos = (r->read_pos + overflow) & XM_RING_MASK;
        r->count -= overflow;
    }

    int first = XM_RING_CAP - r->write_pos;
    if (first > count) {
        first = count;
    }
    memcpy(&r->buf[r->write_pos], samples, (size_t)first * sizeof(float));
    int rem = count - first;
    if (rem > 0) {
        memcpy(&r->buf[0], samples + first, (size_t)rem * sizeof(float));
    }
    r->write_pos = (r->write_pos + count) & XM_RING_MASK;
    r->count += count;
    atomic_store_explicit(&r->count_atomic, r->count, memory_order_release);
    os_unfair_lock_unlock(&r->lock);
    return count;
}

static int xmRingTryRead(XMAudioRing *r, float *dst, int count) {
    if (!r || !dst || count <= 0) {
        return 0;
    }
    // Lock-free fast path when idle (99%+ of real-time render callbacks when not speaking).
    if (atomic_load_explicit(&r->count_atomic, memory_order_acquire) == 0) {
        return 0;
    }
    if (!os_unfair_lock_trylock(&r->lock)) {
        return 0;
    }
    int n = r->count;
    if (n > count) {
        n = count;
    }
    if (n > 0) {
        int first = XM_RING_CAP - r->read_pos;
        if (first > n) {
            first = n;
        }
        memcpy(dst, &r->buf[r->read_pos], (size_t)first * sizeof(float));
        int rem = n - first;
        if (rem > 0) {
            memcpy(dst + first, &r->buf[0], (size_t)rem * sizeof(float));
        }
        r->read_pos = (r->read_pos + n) & XM_RING_MASK;
        r->count -= n;
        atomic_store_explicit(&r->count_atomic, r->count, memory_order_release);
    }
    os_unfair_lock_unlock(&r->lock);
    return n;
}

static void xmRingFlush(XMAudioRing *r) {
    if (!r) {
        return;
    }
    os_unfair_lock_lock(&r->lock);
    r->read_pos = 0;
    r->write_pos = 0;
    r->count = 0;
    atomic_store_explicit(&r->count_atomic, 0, memory_order_release);
    os_unfair_lock_unlock(&r->lock);
}

static int xmRingCount(XMAudioRing *r) {
    if (!r) {
        return 0;
    }
    return atomic_load_explicit(&r->count_atomic, memory_order_acquire);
}

static void setErrOut(char **errOut, NSString *msg) {
    if (!errOut) {
        return;
    }
    const char *utf8 = [msg UTF8String];
    *errOut = strdup(utf8 ? utf8 : "unknown audio engine error");
}

@interface XMOutputEngine : NSObject {
@public
    XMAudioRing _primaryRing;
    XMAudioRing _monitorRing;
    _Atomic int _primaryRunningAtomic;
    _Atomic int _monitorRunningAtomic;
}
@property (nonatomic, strong) NSLock *stateLock;
@property (nonatomic, strong) AVAudioFormat *mono16kFormat;

@property (nonatomic, strong) AVAudioEngine *primaryEngine;
@property (nonatomic, strong) AVAudioSourceNode *primarySource;
@property (nonatomic, strong) id primaryConfigObserver;
@property (nonatomic, assign) uint32_t primaryDeviceID;
@property (nonatomic, assign) BOOL primaryIsVirtual;
@property (nonatomic, assign) BOOL primaryRunning;

@property (nonatomic, strong) AVAudioEngine *monitorEngine;
@property (nonatomic, strong) AVAudioSourceNode *monitorSource;
@property (nonatomic, strong) id monitorConfigObserver;
@property (nonatomic, assign) BOOL monitorEnabled;
@property (nonatomic, assign) BOOL monitorRunning;
@property (nonatomic, assign) BOOL closed;
@end

@implementation XMOutputEngine

- (instancetype)init {
    self = [super init];
    if (self) {
        _stateLock = [[NSLock alloc] init];
        _mono16kFormat = [[AVAudioFormat alloc] initWithCommonFormat:AVAudioPCMFormatFloat32
                                                          sampleRate:16000.0
                                                            channels:1
                                                         interleaved:NO];
        xmRingInit(&_primaryRing);
        xmRingInit(&_monitorRing);
    }
    return self;
}

- (void)stopPrimaryLocked {
    if (self.primaryConfigObserver) {
        [[NSNotificationCenter defaultCenter] removeObserver:self.primaryConfigObserver];
        self.primaryConfigObserver = nil;
    }
    if (self.primaryEngine) {
        @try {
            [self.primaryEngine stop];
            if (self.primarySource) {
                [self.primaryEngine detachNode:self.primarySource];
            }
        } @catch (NSException *ex) {
            (void)ex;
        }
    }
    self.primarySource = nil;
    self.primaryEngine = nil;
    self.primaryRunning = NO;
    atomic_store_explicit(&_primaryRunningAtomic, 0, memory_order_release);
    xmRingFlush(&_primaryRing);
}

- (void)stopMonitorLocked {
    if (self.monitorConfigObserver) {
        [[NSNotificationCenter defaultCenter] removeObserver:self.monitorConfigObserver];
        self.monitorConfigObserver = nil;
    }
    if (self.monitorEngine) {
        @try {
            [self.monitorEngine stop];
            if (self.monitorSource) {
                [self.monitorEngine detachNode:self.monitorSource];
            }
        } @catch (NSException *ex) {
            (void)ex;
        }
    }
    self.monitorSource = nil;
    self.monitorEngine = nil;
    self.monitorRunning = NO;
    atomic_store_explicit(&_monitorRunningAtomic, 0, memory_order_release);
    xmRingFlush(&_monitorRing);
}

- (BOOL)startEngineForRing:(XMAudioRing *)ring
                  deviceID:(uint32_t)deviceID
               isMonitor:(BOOL)isMonitor
                    errOut:(char **)errOut {
    @try {
        AVAudioEngine *eng = [[AVAudioEngine alloc] init];
        if (deviceID != 0) {
            AudioDeviceID devID = (AudioDeviceID)deviceID;
            AudioUnit au = eng.outputNode.audioUnit;
            if (!au) {
                setErrOut(errOut, @"AVAudioEngine outputNode audioUnit unavailable");
                return NO;
            }
            OSStatus st = AudioUnitSetProperty(
                au,
                kAudioOutputUnitProperty_CurrentDevice,
                kAudioUnitScope_Global,
                0,
                &devID,
                (UInt32)sizeof(devID)
            );
            if (st != noErr) {
                setErrOut(errOut, [NSString stringWithFormat:@"failed to bind AudioDeviceID %u (OSStatus %d)", deviceID, (int)st]);
                return NO;
            }
        }

        AVAudioSourceNode *src = [[AVAudioSourceNode alloc]
            initWithFormat:self.mono16kFormat
               renderBlock:^OSStatus(BOOL *isSilence, const AudioTimeStamp *timestamp, AVAudioFrameCount frameCount, AudioBufferList *outputData) {
                   (void)timestamp;
                   if (!outputData || outputData->mNumberBuffers < 1 || !outputData->mBuffers[0].mData) {
                       if (isSilence) {
                           *isSilence = YES;
                       }
                       return noErr;
                   }
                   float *dst = (float *)outputData->mBuffers[0].mData;
                   int needed = (int)frameCount;
                   int read = xmRingTryRead(ring, dst, needed);
                   if (read < needed) {
                       memset(dst + read, 0, (size_t)(needed - read) * sizeof(float));
                   }
                   if (isSilence) {
                       *isSilence = (read == 0) ? YES : NO;
                   }
                   return noErr;
               }];

        [eng attachNode:src];
#if defined(__MAC_27_0)
        if (@available(macOS 27.0, *)) {
            NSError *connErr = nil;
            if (![eng connect:src to:eng.mainMixerNode format:self.mono16kFormat error:&connErr]) {
                @try {
                    [eng detachNode:src];
                } @catch (NSException *ex) {
                    (void)ex;
                }
                setErrOut(errOut, connErr ? connErr.localizedDescription : @"AVAudioEngine connect failed");
                return NO;
            }
        } else {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
            [eng connect:src to:eng.mainMixerNode format:self.mono16kFormat];
#pragma clang diagnostic pop
        }
#else
        [eng connect:src to:eng.mainMixerNode format:self.mono16kFormat];
#endif
        [eng prepare];

        NSError *nsErr = nil;
        if (![eng startAndReturnError:&nsErr]) {
            @try {
                [eng stop];
                [eng detachNode:src];
            } @catch (NSException *ex) {
                (void)ex;
            }
            setErrOut(errOut, nsErr ? nsErr.localizedDescription : @"AVAudioEngine start failed");
            return NO;
        }

        __weak XMOutputEngine *weakSelf = self;
        id obs = [[NSNotificationCenter defaultCenter]
            addObserverForName:AVAudioEngineConfigurationChangeNotification
                        object:eng
                         queue:nil
                    usingBlock:^(NSNotification *note) {
                        (void)note;
                        XMOutputEngine *strongSelf = weakSelf;
                        if (!strongSelf) {
                            return;
                        }
                        [strongSelf handleConfigChangeForMonitor:isMonitor];
                    }];

        if (isMonitor) {
            self.monitorEngine = eng;
            self.monitorSource = src;
            self.monitorConfigObserver = obs;
            self.monitorRunning = YES;
            atomic_store_explicit(&_monitorRunningAtomic, 1, memory_order_release);
        } else {
            self.primaryEngine = eng;
            self.primarySource = src;
            self.primaryConfigObserver = obs;
            self.primaryRunning = YES;
            atomic_store_explicit(&_primaryRunningAtomic, 1, memory_order_release);
        }
        return YES;
    } @catch (NSException *ex) {
        setErrOut(errOut, [NSString stringWithFormat:@"AVAudioEngine exception: %@", ex.reason ?: ex.name]);
        return NO;
    }
}

- (void)handleConfigChangeForMonitor:(BOOL)isMonitor {
    [self.stateLock lock];
    if (self.closed) {
        [self.stateLock unlock];
        return;
    }
    if (isMonitor) {
        if (self.monitorEngine && !self.monitorEngine.isRunning) {
            @try {
                NSError *err = nil;
                if (![self.monitorEngine startAndReturnError:&err]) {
                    [self stopMonitorLocked];
                }
            } @catch (NSException *ex) {
                (void)ex;
                [self stopMonitorLocked];
            }
        }
    } else {
        if (self.primaryEngine && !self.primaryEngine.isRunning) {
            @try {
                NSError *err = nil;
                if (![self.primaryEngine startAndReturnError:&err]) {
                    [self stopPrimaryLocked];
                }
            } @catch (NSException *ex) {
                (void)ex;
                [self stopPrimaryLocked];
            }
        }
    }
    [self.stateLock unlock];
}

- (BOOL)syncMonitorLocked:(char **)errOut {
    uint32_t defID = audio_default_output_device_id();
    BOOL shouldRun = self.primaryRunning && self.monitorEnabled && self.primaryIsVirtual && (self.primaryDeviceID != defID);
    if (!shouldRun) {
        if (self.monitorRunning) {
            [self stopMonitorLocked];
        }
        return YES;
    }
    if (!self.monitorRunning) {
        return [self startEngineForRing:&_monitorRing deviceID:0 isMonitor:YES errOut:errOut];
    }
    return YES;
}

- (int)selectDevice:(uint32_t)deviceID isVirtual:(BOOL)isVirtual errOut:(char **)errOut {
    [self.stateLock lock];
    if (self.closed) {
        [self.stateLock unlock];
        setErrOut(errOut, @"audio engine closed");
        return -1;
    }
    [self stopPrimaryLocked];
    [self stopMonitorLocked];

    if (deviceID == 0) {
        self.primaryDeviceID = 0;
        self.primaryIsVirtual = NO;
        [self.stateLock unlock];
        return 0;
    }

    self.primaryDeviceID = deviceID;
    self.primaryIsVirtual = isVirtual;
    BOOL ok = [self startEngineForRing:&_primaryRing deviceID:deviceID isMonitor:NO errOut:errOut];
    if (ok) {
        (void)[self syncMonitorLocked:NULL];
    } else {
        self.primaryDeviceID = 0;
        self.primaryIsVirtual = NO;
    }
    [self.stateLock unlock];
    return ok ? 0 : -1;
}

- (int)setMonitorEnabled:(BOOL)enabled errOut:(char **)errOut {
    [self.stateLock lock];
    if (self.closed) {
        [self.stateLock unlock];
        setErrOut(errOut, @"audio engine closed");
        return -1;
    }
    self.monitorEnabled = enabled;
    BOOL ok = [self syncMonitorLocked:errOut];
    [self.stateLock unlock];
    return ok ? 0 : -1;
}

- (int)enqueueSamples:(const float *)samples count:(int)count {
    if (!samples || count <= 0) {
        return 0;
    }
    int written = 0;
    if (atomic_load_explicit(&_primaryRunningAtomic, memory_order_acquire)) {
        written = xmRingWrite(&_primaryRing, samples, count);
    }
    if (atomic_load_explicit(&_monitorRunningAtomic, memory_order_acquire)) {
        xmRingWrite(&_monitorRing, samples, count);
    }
    return written;
}

- (void)flush {
    xmRingFlush(&_primaryRing);
    xmRingFlush(&_monitorRing);
}

- (int)queuedCount {
    return xmRingCount(&_primaryRing);
}

- (void)destroy {
    [self.stateLock lock];
    if (!self.closed) {
        self.closed = YES;
        [self stopMonitorLocked];
        [self stopPrimaryLocked];
    }
    [self.stateLock unlock];
}

@end

void *audio_engine_create(void) {
    @autoreleasepool {
        XMOutputEngine *eng = [[XMOutputEngine alloc] init];
        return (void *)CFBridgingRetain(eng);
    }
}

void audio_engine_destroy(void *enginePtr) {
    @autoreleasepool {
        if (!enginePtr) {
            return;
        }
        XMOutputEngine *eng = (XMOutputEngine *)CFBridgingRelease(enginePtr);
        [eng destroy];
    }
}

int audio_engine_select_device(void *enginePtr, uint32_t device_id, int is_virtual, char **err_out) {
    @autoreleasepool {
        if (!enginePtr) {
            setErrOut(err_out, @"audio engine is null");
            return -1;
        }
        XMOutputEngine *eng = (__bridge XMOutputEngine *)enginePtr;
        return [eng selectDevice:device_id isVirtual:(is_virtual != 0) errOut:err_out];
    }
}

int audio_engine_set_monitor(void *enginePtr, int enabled, char **err_out) {
    @autoreleasepool {
        if (!enginePtr) {
            setErrOut(err_out, @"audio engine is null");
            return -1;
        }
        XMOutputEngine *eng = (__bridge XMOutputEngine *)enginePtr;
        return [eng setMonitorEnabled:(enabled != 0) errOut:err_out];
    }
}

int audio_engine_enqueue(void *enginePtr, const float *samples, int count) {
    if (!enginePtr || !samples || count <= 0) {
        return 0;
    }
    XMOutputEngine *eng = (__bridge XMOutputEngine *)enginePtr;
    int written = 0;
    if (atomic_load_explicit(&eng->_primaryRunningAtomic, memory_order_acquire)) {
        written = xmRingWrite(&eng->_primaryRing, samples, count);
    }
    if (atomic_load_explicit(&eng->_monitorRunningAtomic, memory_order_acquire)) {
        xmRingWrite(&eng->_monitorRing, samples, count);
    }
    return written;
}

void audio_engine_flush(void *enginePtr) {
    if (!enginePtr) {
        return;
    }
    XMOutputEngine *eng = (__bridge XMOutputEngine *)enginePtr;
    xmRingFlush(&eng->_primaryRing);
    xmRingFlush(&eng->_monitorRing);
}

int audio_engine_queued(void *enginePtr) {
    if (!enginePtr) {
        return 0;
    }
    XMOutputEngine *eng = (__bridge XMOutputEngine *)enginePtr;
    return xmRingCount(&eng->_primaryRing);
}

void audio_engine_free_err(char *err_str) {
    if (err_str) {
        free(err_str);
    }
}
