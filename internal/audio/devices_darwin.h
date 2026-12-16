#ifndef XIAOMIMIC_AUDIO_DEVICES_DARWIN_H
#define XIAOMIMIC_AUDIO_DEVICES_DARWIN_H

#include <stdint.h>

typedef struct {
    uint32_t id;
    char *uid;
    char *name;
    int output_channels;
    int input_channels;
    uint32_t transport_type;
    int is_virtual;
} AudioDeviceInfoC;

typedef struct {
    AudioDeviceInfoC *items;
    int count;
    int status;
} AudioDeviceListC;

AudioDeviceListC audio_list_devices(void);
void audio_free_device_list(AudioDeviceListC list);
int audio_ensure_unity_volume(uint32_t device_id);
uint32_t audio_default_output_device_id(void);
char *audio_default_device_uid(int kind);
int audio_set_default_device_by_uid(int kind, const char *uid);
int audio_watch_devices_add(uintptr_t handle);
void audio_watch_devices_remove(uintptr_t handle);

#endif
