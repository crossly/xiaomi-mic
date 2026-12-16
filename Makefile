GOTOOLCHAIN ?= auto
GO := GOTOOLCHAIN=$(GOTOOLCHAIN) go

VERSION ?= 0.2.0
BUILD_NUMBER ?= 1
APP_VERSION := $(patsubst v%,%,$(VERSION))
LDFLAGS := -s -w -X main.appVersion=$(APP_VERSION)

APP_NAME := XiaomiMic
BUNDLE_ID := com.xiaomimic.app
DIST_DIR := dist
APP_BUNDLE := $(DIST_DIR)/$(APP_NAME).app
MACOS_DIR := $(APP_BUNDLE)/Contents/MacOS
RESOURCES_DIR := $(APP_BUNDLE)/Contents/Resources
BINARY := $(DIST_DIR)/xiaomi-mic

.PHONY: test build run icon driver bundle release install-driver clean

icon:
	@TMP_ICONSET=$$(mktemp -d /tmp/XiaomiMic.XXXXXX).iconset; \
	mkdir -p "$$TMP_ICONSET"; \
	$(GO) run scripts/gen-icon.go -out assets/AppIcon.png -embed internal/appicon/icon.png -iconset "$$TMP_ICONSET" && \
	iconutil -c icns "$$TMP_ICONSET" -o assets/AppIcon.icns; \
	STATUS=$$?; \
	rm -rf "$$TMP_ICONSET"; \
	exit $$STATUS

test:
	GOTOOLCHAIN=$(GOTOOLCHAIN) CGO_ENABLED=1 go test -v ./...

build:
	@mkdir -p $(DIST_DIR)
	CGO_ENABLED=1 $(GO) build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/xiaomi-mic

run:
	CGO_ENABLED=1 $(GO) run ./cmd/xiaomi-mic

driver:
	./scripts/build-virtual-driver.sh "$(DIST_DIR)/XiaomiMicAudio.driver" "$(APP_VERSION)"

bundle: driver
	@mkdir -p $(MACOS_DIR) $(RESOURCES_DIR)
	CGO_ENABLED=1 $(GO) build -ldflags "$(LDFLAGS)" -o $(MACOS_DIR)/$(APP_NAME) ./cmd/xiaomi-mic
	cp assets/AppIcon.icns $(RESOURCES_DIR)/AppIcon.icns
	rm -rf "$(RESOURCES_DIR)/XiaomiMicAudio.driver"
	ditto "$(DIST_DIR)/XiaomiMicAudio.driver" "$(RESOURCES_DIR)/XiaomiMicAudio.driver"
	@printf '%s\n' \
		'<?xml version="1.0" encoding="UTF-8"?>' \
		'<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' \
		'<plist version="1.0">' \
		'<dict>' \
		'	<key>CFBundleDevelopmentRegion</key>' \
		'	<string>en</string>' \
		'	<key>CFBundleDisplayName</key>' \
		'	<string>XiaomiMic</string>' \
		'	<key>CFBundleExecutable</key>' \
		'	<string>XiaomiMic</string>' \
		'	<key>CFBundleIconFile</key>' \
		'	<string>AppIcon</string>' \
		'	<key>CFBundleIdentifier</key>' \
		'	<string>com.xiaomimic.app</string>' \
		'	<key>CFBundleInfoDictionaryVersion</key>' \
		'	<string>6.0</string>' \
		'	<key>CFBundleName</key>' \
		'	<string>XiaomiMic</string>' \
		'	<key>CFBundlePackageType</key>' \
		'	<string>APPL</string>' \
		'	<key>CFBundleShortVersionString</key>' \
		'	<string>$(APP_VERSION)</string>' \
		'	<key>CFBundleVersion</key>' \
		'	<string>$(BUILD_NUMBER)</string>' \
		'	<key>LSMinimumSystemVersion</key>' \
		'	<string>13.0</string>' \
		'	<key>LSUIElement</key>' \
		'	<true/>' \
		'	<key>NSBluetoothAlwaysUsageDescription</key>' \
		'	<string>XiaomiMic needs Bluetooth access to connect to your Xiaomi Bluetooth remote and receive voice audio.</string>' \
		'	<key>NSMicrophoneUsageDescription</key>' \
		'	<string>XiaomiMic uses audio permissions to test and bridge microphone audio streams.</string>' \
		'</dict>' \
		'</plist>' > $(APP_BUNDLE)/Contents/Info.plist
	plutil -lint $(APP_BUNDLE)/Contents/Info.plist
	codesign --force --deep --sign - $(APP_BUNDLE)

release:
	./scripts/package-release.sh "$(VERSION)" dist/release

install-driver:
	./scripts/install-virtual-audio.sh

clean:
	rm -rf $(DIST_DIR)
