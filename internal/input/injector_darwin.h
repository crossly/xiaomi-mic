#ifndef XIAOMI_MIC_INJECTOR_DARWIN_H
#define XIAOMI_MIC_INJECTOR_DARWIN_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

bool input_is_accessibility_trusted(void);
int input_send_key_combo(uint16_t keyCode, uint64_t modifiers, char *errBuf, size_t errBufLen);
int input_send_modifier_state(uint16_t keyCode, uint64_t flag, bool down, char *errBuf, size_t errBufLen);
int input_send_modifier_tap(uint16_t keyCode, uint64_t flag, char *errBuf, size_t errBufLen);
int input_send_media_key(int mediaKey, char *errBuf, size_t errBufLen);
int input_open_application(const char *bundleOrPath, char *errBuf, size_t errBufLen);

#ifdef __cplusplus
}
#endif

#endif /* XIAOMI_MIC_INJECTOR_DARWIN_H */
