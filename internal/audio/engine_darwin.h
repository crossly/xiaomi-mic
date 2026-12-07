#ifndef XIAOMIMIC_AUDIO_ENGINE_DARWIN_H
#define XIAOMIMIC_AUDIO_ENGINE_DARWIN_H

#include <stdint.h>

void *audio_engine_create(void);
void audio_engine_destroy(void *engine);

int audio_engine_select_device(void *engine, uint32_t device_id, int is_virtual, char **err_out);
int audio_engine_set_monitor(void *engine, int enabled, char **err_out);
int audio_engine_enqueue(void *engine, const float *samples, int count);
void audio_engine_flush(void *engine);
int audio_engine_queued(void *engine);
void audio_engine_free_err(char *err_str);

#endif
