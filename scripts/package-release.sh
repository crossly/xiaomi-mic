#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RAW_VERSION="${1:-0.2.0}"
VER="${RAW_VERSION#v}"
OUT_DIR_INPUT="${2:-dist/release}"
BUILD_NUMBER="${BUILD_NUMBER:-1}"
APP_NAME="XiaomiMic"
BUNDLE_ID="com.xiaomimic.app"

if [[ -z "${VER}" ]]; then
  echo "error: version cannot be empty" >&2
  exit 1
fi

case "${OUT_DIR_INPUT}" in
  /*) OUT_DIR="${OUT_DIR_INPUT}" ;;
  *)  OUT_DIR="${ROOT_DIR}/${OUT_DIR_INPUT}" ;;
esac

mkdir -p "${OUT_DIR}"

STAGE_DIR="$(mktemp -d "${TMPDIR:-/tmp}/xiaomi-mic-release.XXXXXX")"
trap 'rm -rf "${STAGE_DIR}"' EXIT

LDFLAGS="-s -w -X main.appVersion=${VER}"
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"

build_binary() {
  local goarch="$1"
  local clang_arch="$2"
  local out_bin="$3"

  echo "==> Building darwin/${goarch} binary (version ${VER})..."
  (
    cd "${ROOT_DIR}"
    CGO_ENABLED=1 \
    GOOS=darwin \
    GOARCH="${goarch}" \
    CGO_CFLAGS="-arch ${clang_arch}" \
    CGO_LDFLAGS="-arch ${clang_arch}" \
    go build -ldflags "${LDFLAGS}" -o "${out_bin}" ./cmd/xiaomi-mic
  )
}

assemble_bundle() {
  local bin_path="$1"
  local bundle_path="$2"
  local macos_dir="${bundle_path}/Contents/MacOS"
  local resources_dir="${bundle_path}/Contents/Resources"
  local plist_path="${bundle_path}/Contents/Info.plist"

  mkdir -p "${macos_dir}" "${resources_dir}"
  cp "${bin_path}" "${macos_dir}/${APP_NAME}"
  chmod 755 "${macos_dir}/${APP_NAME}"
  cp "${ROOT_DIR}/assets/AppIcon.icns" "${resources_dir}/AppIcon.icns"
  rm -rf "${resources_dir}/XiaomiMicAudio.driver"
  ditto "${DRIVER_BUNDLE}" "${resources_dir}/XiaomiMicAudio.driver"

  cat > "${plist_path}" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleDisplayName</key>
	<string>${APP_NAME}</string>
	<key>CFBundleExecutable</key>
	<string>${APP_NAME}</string>
	<key>CFBundleIconFile</key>
	<string>AppIcon</string>
	<key>CFBundleIdentifier</key>
	<string>${BUNDLE_ID}</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>${APP_NAME}</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>${VER}</string>
	<key>CFBundleVersion</key>
	<string>${BUILD_NUMBER}</string>
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
	<key>LSUIElement</key>
	<true/>
	<key>NSBluetoothAlwaysUsageDescription</key>
	<string>XiaomiMic needs Bluetooth access to connect to your Xiaomi Bluetooth remote and receive voice audio.</string>
	<key>NSMicrophoneUsageDescription</key>
	<string>XiaomiMic uses audio permissions to test and bridge microphone audio streams.</string>
</dict>
</plist>
EOF

  plutil -lint "${plist_path}"

  local sign_identity="${MACOS_SIGNING_IDENTITY:--}"
  if [[ "${sign_identity}" == "-" ]]; then
    codesign --force --deep --sign - "${bundle_path}"
  else
    codesign --force --deep --options runtime --timestamp --sign "${sign_identity}" "${bundle_path}"
  fi

  codesign --verify --deep --strict "${bundle_path}"
}

BIN_ARM64="${STAGE_DIR}/bin/xiaomi-mic-arm64"
BIN_AMD64="${STAGE_DIR}/bin/xiaomi-mic-amd64"
BIN_UNIVERSAL="${STAGE_DIR}/bin/xiaomi-mic-universal"
DRIVER_BUNDLE="${STAGE_DIR}/XiaomiMicAudio.driver"
mkdir -p "${STAGE_DIR}/bin"

echo "==> Building universal CoreAudio HAL virtual microphone driver..."
"${ROOT_DIR}/scripts/build-virtual-driver.sh" "${DRIVER_BUNDLE}" "${VER}"

build_binary arm64 arm64 "${BIN_ARM64}"
build_binary amd64 x86_64 "${BIN_AMD64}"

echo "==> Creating universal binary via lipo..."
lipo -create "${BIN_ARM64}" "${BIN_AMD64}" -output "${BIN_UNIVERSAL}"
lipo -info "${BIN_UNIVERSAL}"

echo "==> Assembling and signing .app bundles..."
assemble_bundle "${BIN_ARM64}" "${STAGE_DIR}/arm64/${APP_NAME}.app"
assemble_bundle "${BIN_AMD64}" "${STAGE_DIR}/amd64/${APP_NAME}.app"
assemble_bundle "${BIN_UNIVERSAL}" "${STAGE_DIR}/universal/${APP_NAME}.app"

DMG_NAME="${APP_NAME}-${VER}-darwin-universal.dmg"
ARM64_ZIP_NAME="${APP_NAME}-${VER}-darwin-arm64.zip"
AMD64_ZIP_NAME="${APP_NAME}-${VER}-darwin-amd64.zip"

rm -f \
  "${OUT_DIR}/${DMG_NAME}" \
  "${OUT_DIR}/${ARM64_ZIP_NAME}" \
  "${OUT_DIR}/${AMD64_ZIP_NAME}" \
  "${OUT_DIR}/SHA256SUMS.txt"

echo "==> Creating architecture ZIP archives..."
ditto -c -k --sequesterRsrc --keepParent "${STAGE_DIR}/arm64/${APP_NAME}.app" "${OUT_DIR}/${ARM64_ZIP_NAME}"
ditto -c -k --sequesterRsrc --keepParent "${STAGE_DIR}/amd64/${APP_NAME}.app" "${OUT_DIR}/${AMD64_ZIP_NAME}"

echo "==> Creating Universal DMG..."
DMG_ROOT="${STAGE_DIR}/dmg-root"
mkdir -p "${DMG_ROOT}"
ditto "${STAGE_DIR}/universal/${APP_NAME}.app" "${DMG_ROOT}/${APP_NAME}.app"
ln -s /Applications "${DMG_ROOT}/Applications"

hdiutil create \
  -volname "${APP_NAME} ${VER}" \
  -srcfolder "${DMG_ROOT}" \
  -ov \
  -format UDZO \
  "${OUT_DIR}/${DMG_NAME}"

echo "==> Generating SHA256SUMS.txt..."
(
  cd "${OUT_DIR}"
  shasum -a 256 "${DMG_NAME}" "${ARM64_ZIP_NAME}" "${AMD64_ZIP_NAME}" > SHA256SUMS.txt
)

echo "==> Release artifacts ready in ${OUT_DIR}:"
ls -lh "${OUT_DIR}"
