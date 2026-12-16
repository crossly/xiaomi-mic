//go:build darwin && cgo

package i18n

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>

static char *copyFirstPreferredLanguage(void) {
    CFArrayRef langs = CFLocaleCopyPreferredLanguages();
    if (!langs) {
        return NULL;
    }
    char *out = NULL;
    if (CFArrayGetCount(langs) > 0) {
        CFTypeRef first = CFArrayGetValueAtIndex(langs, 0);
        if (first && CFGetTypeID(first) == CFStringGetTypeID()) {
            CFStringRef cfStr = (CFStringRef)first;
            CFIndex maxSize = CFStringGetMaximumSizeForEncoding(CFStringGetLength(cfStr), kCFStringEncodingUTF8) + 1;
            if (maxSize > 0) {
                char *buf = (char *)malloc((size_t)maxSize);
                if (buf) {
                    if (CFStringGetCString(cfStr, buf, maxSize, kCFStringEncodingUTF8)) {
                        out = buf;
                    } else {
                        free(buf);
                    }
                }
            }
        }
    }
    CFRelease(langs);
    return out;
}
*/
import "C"

import "unsafe"

func detectDarwinPreferredLang() (Lang, bool) {
	cStr := C.copyFirstPreferredLanguage()
	if cStr == nil {
		return LangEn, false
	}
	defer C.free(unsafe.Pointer(cStr))
	tag := C.GoString(cStr)
	if tag == "" {
		return LangEn, false
	}
	return classifyLocaleTag(tag), true
}
