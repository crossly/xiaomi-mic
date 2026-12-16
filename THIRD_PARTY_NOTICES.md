# Third-Party Notices & Upstream Attributions

XiaomiMic is licensed under the **GNU General Public License v3.0 only (`GPL-3.0-only`)**.
See [LICENSE](LICENSE) for the full license text.

---

## 1. Upstream Reference & Rewrite Attribution

### `HD838A/remote-mic-app`
- **Repository**: https://github.com/HD838A/remote-mic-app
- **License**: GNU General Public License v3.0 only (`GPL-3.0-only`)
- **Relationship & Summary of Modifications**:
  XiaomiMic is a streamlined Go / `egoist/mygo` rewrite inspired by and referencing the Xiaomi remote protocol, HID key-mapping design, CoreAudio loopback contract, and macOS permission workflow of `HD838A/remote-mic-app`.
  Major modifications in XiaomiMic include:
  - Reimplemented from Swift/SwiftUI into Go + `github.com/egoist/mygo` native macOS UI (menu bar tray + `NSPopover` small window) with lightweight CGO bridges for macOS system frameworks.
  - Scoped strictly to core Xiaomi Bluetooth remote functionality (RC001 / RC003 connection & battery, 16kHz ATVV IMA-ADPCM voice bridge & test tone/metering, 12-button HID key mapping & voice key modes, app settings, macOS permission guidance via `permissionflow`, Login Item management via `SMAppService`, and live Simplified Chinese / English UI).
  - Removed non-core components (Apple/Siri Remote, Chromecast, iPhone/Watch/web remotes, macros, per-app profiles, MCP/transcript history, membership, Sparkle auto-updater).
  - Uses an independent product name (`XiaomiMic`), bundle identifier (`com.xiaomimic.app`), and original app icon artwork.

---

## 2. Go & Native UI Dependencies

### `github.com/egoist/mygo`
- **Repository**: https://github.com/egoist/mygo
- **License**: MIT License
- **Copyright**: `Copyright (c) 2026 MyGo contributors`

```text
MIT License

Copyright (c) 2026 MyGo contributors

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

### `jaywcjlove/PermissionFlow` (via `github.com/egoist/mygo/plugins/permissionflow`)
- **Repository**: https://github.com/jaywcjlove/PermissionFlow
- **License**: MIT License
- **Copyright**: `Copyright (c) 2026 小弟调调`
- **Note**: `mygo/plugins/permissionflow` independently implements the macOS floating System Settings drag-and-drop permission guide design inspired by PermissionFlow.

### Other Permissive Go Modules (`go.mod`)
- **`github.com/ebitengine/purego`** — Apache License 2.0
- **`github.com/go-text/typesetting`** — Unlicense / BSD-3-Clause / Apache-2.0
- **`golang.org/x/image`**, **`golang.org/x/net`**, **`golang.org/x/text`** — BSD-3-Clause

All permissive dependencies above are compatible with `GPL-3.0-only`.

---

## 3. Built-in Virtual Audio Driver (`XiaomiMicAudio.driver`)

XiaomiMic includes a built-in, open-source 2-channel CoreAudio HAL virtual microphone driver compiled from source in [driver/XiaomiMicAudio/XiaomiMicAudio.c](driver/XiaomiMicAudio/XiaomiMicAudio.c) and bundled inside `XiaomiMic.app/Contents/Resources/XiaomiMicAudio.driver`:

- **Upstream Source**: Derived from `ExistentialAudio/BlackHole` `v0.7.1` (https://github.com/ExistentialAudio/BlackHole)
- **Original Copyright**: `Copyright (C) 2019–2026 Existential Audio Inc.`
- **License**: GNU General Public License v3.0 (`GPL-3.0`), fully compatible with XiaomiMic's `GPL-3.0-only` license.
- **Modifications & Branding Compliance**:
  - Completely rebranded as `XiaomiMic 2ch` (`XiaomiMicAudio.driver`, Bundle ID `com.xiaomimic.audio.2ch`, CoreAudio UID `XiaomiMic2ch_UID`, Manufacturer `XiaomiMic`, fresh `CFPlugInFactories` UUID) with no BlackHole names, logos, or trademarks.
  - Defaults `kDevice_TransportType` to `kAudioDeviceTransportTypeUSB` (`'usb '`) so macOS voice input applications (including Doubao and system dictation) recognize it as a standard USB microphone.

XiaomiMic also continues to detect and support user-installed third-party CoreAudio loopback devices:
- **BlackHole (`BlackHole 2ch`)** — https://existential.audio/blackhole/ · https://github.com/ExistentialAudio/BlackHole (`GPL-3.0`)
- **`MiRemoteV 2ch`** — https://github.com/HD838A/remote-mic-app/releases (`GPL-3.0`)

---

## 4. Trademarks & Unofficial Disclaimer

- **Xiaomi / 小米** and related remote model designations are trademarks of Xiaomi Inc.
- **SayAll** is the brand name of `HD838A/remote-mic-app`.
- **macOS**, **CoreBluetooth**, **CoreAudio**, and **Finder** are trademarks of Apple Inc.

XiaomiMic is an independent, unofficial community open-source project and is not affiliated with, endorsed by, or sponsored by Xiaomi Inc., Apple Inc., or SayAll.
