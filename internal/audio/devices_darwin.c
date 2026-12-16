#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>

#include "devices_darwin.h"
#include "_cgo_export.h"

static char *copyCFStringUTF8(CFStringRef cfStr) {
    if (!cfStr) {
        return strdup("");
    }
    CFIndex length = CFStringGetLength(cfStr);
    CFIndex maxSize = CFStringGetMaximumSizeForEncoding(length, kCFStringEncodingUTF8) + 1;
    if (maxSize <= 0) {
        return strdup("");
    }
    char *buf = (char *)malloc((size_t)maxSize);
    if (!buf) {
        return strdup("");
    }
    if (!CFStringGetCString(cfStr, buf, maxSize, kCFStringEncodingUTF8)) {
        free(buf);
        return strdup("");
    }
    return buf;
}

static char *getDeviceStringProp(AudioDeviceID devID, AudioObjectPropertySelector selector) {
    AudioObjectPropertyAddress addr = {
        selector,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    if (!AudioObjectHasProperty(devID, &addr)) {
        return strdup("");
    }
    CFStringRef cfStr = NULL;
    UInt32 size = (UInt32)sizeof(cfStr);
    OSStatus err = AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, &cfStr);
    if (err != noErr || !cfStr) {
        return strdup("");
    }
    char *res = copyCFStringUTF8(cfStr);
    CFRelease(cfStr);
    return res;
}

static int getDeviceChannelCount(AudioDeviceID devID, AudioObjectPropertyScope scope) {
    AudioObjectPropertyAddress addr = {
        kAudioDevicePropertyStreamConfiguration,
        scope,
        kAudioObjectPropertyElementMain
    };
    if (!AudioObjectHasProperty(devID, &addr)) {
        return 0;
    }
    UInt32 size = 0;
    OSStatus err = AudioObjectGetPropertyDataSize(devID, &addr, 0, NULL, &size);
    if (err != noErr || size == 0) {
        return 0;
    }
    AudioBufferList *abl = (AudioBufferList *)malloc(size);
    if (!abl) {
        return 0;
    }
    err = AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, abl);
    int channels = 0;
    if (err == noErr) {
        for (UInt32 i = 0; i < abl->mNumberBuffers; i++) {
            channels += (int)abl->mBuffers[i].mNumberChannels;
        }
    }
    free(abl);
    return channels;
}

static uint32_t getDeviceTransportType(AudioDeviceID devID) {
    AudioObjectPropertyAddress addr = {
        kAudioDevicePropertyTransportType,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    if (!AudioObjectHasProperty(devID, &addr)) {
        return 0;
    }
    UInt32 transport = 0;
    UInt32 size = (UInt32)sizeof(transport);
    if (AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, &transport) != noErr) {
        return 0;
    }
    return (uint32_t)transport;
}

AudioDeviceListC audio_list_devices(void) {
    AudioDeviceListC result = {NULL, 0, 0};

    AudioObjectPropertyAddress addr = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    UInt32 size = 0;
    OSStatus err = AudioObjectGetPropertyDataSize(kAudioObjectSystemObject, &addr, 0, NULL, &size);
    if (err != noErr) {
        result.status = (int)err;
        return result;
    }
    if (size == 0) {
        return result;
    }

    int count = (int)(size / sizeof(AudioDeviceID));
    AudioDeviceID *devIDs = (AudioDeviceID *)malloc(size);
    if (!devIDs) {
        result.status = -1;
        return result;
    }

    err = AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &size, devIDs);
    if (err != noErr) {
        free(devIDs);
        result.status = (int)err;
        return result;
    }

    count = (int)(size / sizeof(AudioDeviceID));
    if (count <= 0) {
        free(devIDs);
        return result;
    }

    AudioDeviceInfoC *items = (AudioDeviceInfoC *)calloc((size_t)count, sizeof(AudioDeviceInfoC));
    if (!items) {
        free(devIDs);
        result.status = -1;
        return result;
    }

    for (int i = 0; i < count; i++) {
        AudioDeviceID id = devIDs[i];
        uint32_t transport = getDeviceTransportType(id);
        items[i].id = (uint32_t)id;
        items[i].uid = getDeviceStringProp(id, kAudioDevicePropertyDeviceUID);
        items[i].name = getDeviceStringProp(id, kAudioObjectPropertyName);
        items[i].output_channels = getDeviceChannelCount(id, kAudioDevicePropertyScopeOutput);
        items[i].input_channels = getDeviceChannelCount(id, kAudioDevicePropertyScopeInput);
        items[i].transport_type = transport;
        items[i].is_virtual = (transport == kAudioDeviceTransportTypeVirtual) ? 1 : 0;
    }

    free(devIDs);
    result.items = items;
    result.count = count;
    result.status = 0;
    return result;
}

void audio_free_device_list(AudioDeviceListC list) {
    if (!list.items) {
        return;
    }
    for (int i = 0; i < list.count; i++) {
        free(list.items[i].uid);
        free(list.items[i].name);
    }
    free(list.items);
}

static OSStatus ensureElementUnmuted(AudioDeviceID devID, AudioObjectPropertyElement elem) {
    AudioObjectPropertyAddress addr = {
        kAudioDevicePropertyMute,
        kAudioDevicePropertyScopeOutput,
        elem
    };
    if (!AudioObjectHasProperty(devID, &addr)) {
        return noErr;
    }
    Boolean settable = false;
    if (AudioObjectIsPropertySettable(devID, &addr, &settable) != noErr || !settable) {
        return noErr;
    }
    UInt32 mute = 0;
    UInt32 size = (UInt32)sizeof(mute);
    if (AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, &mute) == noErr && mute == 0) {
        return noErr;
    }
    mute = 0;
    return AudioObjectSetPropertyData(devID, &addr, 0, NULL, (UInt32)sizeof(mute), &mute);
}

static OSStatus ensureElementUnityVolume(AudioDeviceID devID, AudioObjectPropertyElement elem) {
    AudioObjectPropertyAddress addr = {
        kAudioDevicePropertyVolumeScalar,
        kAudioDevicePropertyScopeOutput,
        elem
    };
    if (!AudioObjectHasProperty(devID, &addr)) {
        return noErr;
    }
    Boolean settable = false;
    if (AudioObjectIsPropertySettable(devID, &addr, &settable) != noErr || !settable) {
        return noErr;
    }
    Float32 current = 0.0f;
    UInt32 size = (UInt32)sizeof(current);
    if (AudioObjectGetPropertyData(devID, &addr, 0, NULL, &size, &current) == noErr) {
        if (fabsf(current - 1.0f) <= 0.002f) {
            return noErr;
        }
    }
    Float32 target = 1.0f;
    return AudioObjectSetPropertyData(devID, &addr, 0, NULL, (UInt32)sizeof(target), &target);
}

int audio_ensure_unity_volume(uint32_t device_id) {
    if (device_id == 0) {
        return -1;
    }
    AudioDeviceID devID = (AudioDeviceID)device_id;
    AudioObjectPropertyElement elems[3] = {
        kAudioObjectPropertyElementMain,
        1,
        2
    };
    OSStatus lastErr = noErr;
    for (int i = 0; i < 3; i++) {
        OSStatus err1 = ensureElementUnmuted(devID, elems[i]);
        if (err1 != noErr) {
            lastErr = err1;
        }
        OSStatus err2 = ensureElementUnityVolume(devID, elems[i]);
        if (err2 != noErr) {
            lastErr = err2;
        }
    }
    return (int)lastErr;
}

uint32_t audio_default_output_device_id(void) {
    AudioObjectPropertyAddress addr = {
        kAudioHardwarePropertyDefaultOutputDevice,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    AudioDeviceID devID = kAudioObjectUnknown;
    UInt32 size = (UInt32)sizeof(devID);
    if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &size, &devID) != noErr) {
        return 0;
    }
    return (uint32_t)devID;
}

static AudioObjectPropertySelector defaultDeviceSelectorForKind(int kind) {
    switch (kind) {
    case 0:
        return kAudioHardwarePropertyDefaultInputDevice;
    case 2:
        return kAudioHardwarePropertyDefaultSystemOutputDevice;
    default:
        return kAudioHardwarePropertyDefaultOutputDevice;
    }
}

char *audio_default_device_uid(int kind) {
    AudioObjectPropertyAddress addr = {
        defaultDeviceSelectorForKind(kind),
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    AudioDeviceID devID = kAudioObjectUnknown;
    UInt32 size = (UInt32)sizeof(devID);
    if (AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &size, &devID) != noErr || devID == kAudioObjectUnknown) {
        return strdup("");
    }
    return getDeviceStringProp(devID, kAudioDevicePropertyDeviceUID);
}

int audio_set_default_device_by_uid(int kind, const char *uid) {
    if (!uid || uid[0] == '\0') {
        return -1;
    }
    CFStringRef cfUID = CFStringCreateWithCString(kCFAllocatorDefault, uid, kCFStringEncodingUTF8);
    if (!cfUID) {
        return -1;
    }
    AudioDeviceID devID = kAudioObjectUnknown;
    AudioValueTranslation translation;
    translation.mInputData = &cfUID;
    translation.mInputDataSize = (UInt32)sizeof(CFStringRef);
    translation.mOutputData = &devID;
    translation.mOutputDataSize = (UInt32)sizeof(AudioDeviceID);

    AudioObjectPropertyAddress translateAddr = {
        kAudioHardwarePropertyDeviceForUID,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    UInt32 transSize = (UInt32)sizeof(translation);
    OSStatus err = AudioObjectGetPropertyData(kAudioObjectSystemObject, &translateAddr, 0, NULL, &transSize, &translation);
    CFRelease(cfUID);
    if (err != noErr || devID == kAudioObjectUnknown) {
        return (int)(err != noErr ? err : -1);
    }

    AudioObjectPropertyAddress setAddr = {
        defaultDeviceSelectorForKind(kind),
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    err = AudioObjectSetPropertyData(kAudioObjectSystemObject, &setAddr, 0, NULL, (UInt32)sizeof(devID), &devID);
    return (int)err;
}

static OSStatus audioDevicesPropertyListener(
    AudioObjectID inObjectID,
    UInt32 inNumberAddresses,
    const AudioObjectPropertyAddress *inAddresses,
    void *inClientData
) {
    (void)inObjectID;
    (void)inNumberAddresses;
    (void)inAddresses;
    if (inClientData != NULL) {
        goAudioDevicesChanged((uintptr_t)inClientData);
    }
    return noErr;
}

int audio_watch_devices_add(uintptr_t handle) {
    AudioObjectPropertyAddress addr = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    OSStatus err = AudioObjectAddPropertyListener(
        kAudioObjectSystemObject,
        &addr,
        audioDevicesPropertyListener,
        (void *)handle
    );
    return (int)err;
}

void audio_watch_devices_remove(uintptr_t handle) {
    AudioObjectPropertyAddress addr = {
        kAudioHardwarePropertyDevices,
        kAudioObjectPropertyScopeGlobal,
        kAudioObjectPropertyElementMain
    };
    AudioObjectRemovePropertyListener(
        kAudioObjectSystemObject,
        &addr,
        audioDevicesPropertyListener,
        (void *)handle
    );
}
