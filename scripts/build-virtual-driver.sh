#!/usr/bin/env bash
#
# build-virtual-driver.sh — Build the universal (arm64 + x86_64) CoreAudio HAL
# virtual microphone driver bundle (XiaomiMicAudio.driver) from C source.
#
# Usage:
#   ./scripts/build-virtual-driver.sh [output-driver-path] [version]
#
# Defaults:
#   output-driver-path: dist/XiaomiMicAudio.driver
#   version:            1.0.0

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
OUT_DRIVER="${1:-${ROOT_DIR}/dist/XiaomiMicAudio.driver}"
DRIVER_VERSION="${2:-1.0.0}"
SIGN_IDENTITY="${MACOS_SIGNING_IDENTITY:--}"
MIN_MACOS="13.0"

SRC_C="${ROOT_DIR}/driver/XiaomiMicAudio/XiaomiMicAudio.c"
SRC_PLIST="${ROOT_DIR}/driver/XiaomiMicAudio/Info.plist"
APP_ICNS="${ROOT_DIR}/assets/AppIcon.icns"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

CFLAGS=(
	-bundle
	-O3
	-fvisibility=hidden
	-Wno-deprecated-declarations
	-mmacosx-version-min="${MIN_MACOS}"
	-framework CoreAudio
	-framework CoreFoundation
	-framework Accelerate
)

echo "Building XiaomiMicAudio.driver (arm64 + x86_64 universal)..."
clang -arch arm64 "${CFLAGS[@]}" "${SRC_C}" -o "${TMP_DIR}/XiaomiMicAudio-arm64"
clang -arch x86_64 "${CFLAGS[@]}" "${SRC_C}" -o "${TMP_DIR}/XiaomiMicAudio-x86_64"

rm -rf "${OUT_DRIVER}"
mkdir -p "${OUT_DRIVER}/Contents/MacOS" "${OUT_DRIVER}/Contents/Resources"

lipo -create -output "${OUT_DRIVER}/Contents/MacOS/XiaomiMicAudio" \
	"${TMP_DIR}/XiaomiMicAudio-arm64" \
	"${TMP_DIR}/XiaomiMicAudio-x86_64"

# Ensure the factory symbol is exported cleanly.
if ! nm -gU "${OUT_DRIVER}/Contents/MacOS/XiaomiMicAudio" | grep -q '_XiaomiMicAudio_Create'; then
	echo "error: _XiaomiMicAudio_Create symbol not exported in XiaomiMicAudio binary" >&2
	exit 1
fi

cp "${SRC_PLIST}" "${OUT_DRIVER}/Contents/Info.plist"
/usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString ${DRIVER_VERSION}" "${OUT_DRIVER}/Contents/Info.plist"
if [[ -f "${APP_ICNS}" ]]; then
	cp "${APP_ICNS}" "${OUT_DRIVER}/Contents/Resources/XiaomiMicAudio.icns"
fi

plutil -lint "${OUT_DRIVER}/Contents/Info.plist"
codesign --force --deep --sign "${SIGN_IDENTITY}" "${OUT_DRIVER}"
codesign --verify --deep --strict "${OUT_DRIVER}"

echo "Built and signed: ${OUT_DRIVER}"
lipo -info "${OUT_DRIVER}/Contents/MacOS/XiaomiMicAudio"
