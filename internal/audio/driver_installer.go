package audio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var (
	// ErrDriverInstallCanceled is returned when the user dismisses the macOS administrator prompt.
	ErrDriverInstallCanceled = errors.New("audio: virtual driver installation canceled by user")
	// ErrBundledDriverMissing is returned when the bundled XiaomiMicAudio.driver cannot be found.
	ErrBundledDriverMissing = errors.New("audio: bundled virtual audio driver not found")
)

// DriverInstallPhase tracks the installation/uninstallation lifecycle of the built-in virtual driver.
type DriverInstallPhase string

const (
	DriverPhaseIdle         DriverInstallPhase = "idle"
	DriverPhaseInstalling   DriverInstallPhase = "installing"
	DriverPhaseUninstalling DriverInstallPhase = "uninstalling"
	DriverPhaseInstalled    DriverInstallPhase = "installed"
	DriverPhaseError        DriverInstallPhase = "error"
)

// BundledDriverInfo describes discovery and installation status for XiaomiMicAudio.driver.
type BundledDriverInfo struct {
	BundledPath      string
	InstalledPath    string
	BundledAvailable bool
	InstalledOnDisk  bool
	ActiveInAudio    bool
}

// DetectBundledDriver locates the bundled XiaomiMicAudio.driver relative to execPath (or cwd fallback)
// and inspects whether it is currently installed in halDir.
func DetectBundledDriver(execPath, halDir string) BundledDriverInfo {
	if halDir == "" {
		halDir = HALPlugInsDir
	}
	installedPath := filepath.Join(halDir, XiaomiMicDriverBundleName)
	info := BundledDriverInfo{
		InstalledPath:   installedPath,
		InstalledOnDisk: isValidDriverBundle(installedPath),
	}

	candidates := make([]string, 0, 4)
	if execPath != "" {
		execDir := filepath.Dir(execPath)
		candidates = append(candidates,
			filepath.Join(execDir, "..", "Resources", XiaomiMicDriverBundleName),
			filepath.Join(execDir, XiaomiMicDriverBundleName),
		)
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		candidates = append(candidates,
			filepath.Join(wd, "dist", XiaomiMicDriverBundleName),
			filepath.Join(wd, "dist", "XiaomiMic.app", "Contents", "Resources", XiaomiMicDriverBundleName),
		)
	}

	for _, cand := range candidates {
		clean := filepath.Clean(cand)
		if isValidDriverBundle(clean) {
			info.BundledPath = clean
			info.BundledAvailable = true
			break
		}
	}
	return info
}

func isValidDriverBundle(dir string) bool {
	if dir == "" {
		return false
	}
	plistPath := filepath.Join(dir, "Contents", "Info.plist")
	binPath := filepath.Join(dir, "Contents", "MacOS", "XiaomiMicAudio")
	if fi, err := os.Stat(plistPath); err != nil || fi.IsDir() {
		return false
	}
	if fi, err := os.Stat(binPath); err != nil || fi.IsDir() {
		return false
	}
	return true
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const restartCoreAudioSnippet = `
restart_coreaudiod() {
	if launchctl kickstart -kp system/com.apple.audio.coreaudiod >/dev/null 2>&1; then
		return 0
	fi
	if ! pgrep -qx coreaudiod >/dev/null 2>&1; then
		return 0
	fi
	killall coreaudiod >/dev/null 2>&1 || true
	return 0
}
`

// BuildInstallDriverScript constructs a root shell script that atomically installs
// XiaomiMicAudio.driver into halDir with proper ownership/permissions and safely reloads coreaudiod.
func BuildInstallDriverScript(srcPath, halDir string) (string, error) {
	if !isValidDriverBundle(srcPath) {
		return "", fmt.Errorf("%w: %s", ErrBundledDriverMissing, srcPath)
	}
	if halDir == "" {
		halDir = HALPlugInsDir
	}
	dstPath := filepath.Join(halDir, XiaomiMicDriverBundleName)
	stagePath := dstPath + ".new"

	return fmt.Sprintf(`set -euo pipefail
HAL_DIR=%s
SRC=%s
DST=%s
STAGE=%s
mkdir -p "$HAL_DIR"
rm -rf "$STAGE"
/usr/bin/ditto "$SRC" "$STAGE"
/usr/bin/xattr -cr "$STAGE" >/dev/null 2>&1 || true
/usr/sbin/chown -R root:wheel "$STAGE"
/bin/chmod -R go-w "$STAGE"
rm -rf "$DST"
mv "$STAGE" "$DST"
%s
restart_coreaudiod
`, shellSingleQuote(halDir), shellSingleQuote(srcPath), shellSingleQuote(dstPath), shellSingleQuote(stagePath), restartCoreAudioSnippet), nil
}

// BuildUninstallDriverScript constructs a root shell script that removes XiaomiMicAudio.driver
// from halDir and safely reloads coreaudiod.
func BuildUninstallDriverScript(halDir string) string {
	if halDir == "" {
		halDir = HALPlugInsDir
	}
	dstPath := filepath.Join(halDir, XiaomiMicDriverBundleName)
	return fmt.Sprintf(`set -euo pipefail
DST=%s
if [ -d "$DST" ]; then
	rm -rf "$DST"
fi
%s
restart_coreaudiod
`, shellSingleQuote(dstPath), restartCoreAudioSnippet)
}

// DriverInstaller manages detection, installation, and removal of the bundled virtual audio driver.
type DriverInstaller struct {
	HALDir string
	Run    func(ctx context.Context, script, prompt string) error
}

// NewDriverInstaller returns a DriverInstaller backed by macOS administrator privilege elevation.
func NewDriverInstaller() *DriverInstaller {
	return &DriverInstaller{
		HALDir: HALPlugInsDir,
		Run:    runPrivilegedShellScript,
	}
}

// Detect returns the current bundled and on-disk status of XiaomiMicAudio.driver.
func (d *DriverInstaller) Detect() BundledDriverInfo {
	execPath, _ := os.Executable()
	return DetectBundledDriver(execPath, d.HALDir)
}

// Install installs bundledPath into HALDir and reloads coreaudiod.
func (d *DriverInstaller) Install(ctx context.Context, bundledPath, prompt string) error {
	if bundledPath == "" {
		bundledPath = d.Detect().BundledPath
	}
	script, err := BuildInstallDriverScript(bundledPath, d.HALDir)
	if err != nil {
		return err
	}
	runner := d.Run
	if runner == nil {
		runner = runPrivilegedShellScript
	}
	return runner(ctx, script, prompt)
}

// Uninstall removes XiaomiMicAudio.driver from HALDir and reloads coreaudiod.
func (d *DriverInstaller) Uninstall(ctx context.Context, prompt string) error {
	script := BuildUninstallDriverScript(d.HALDir)
	runner := d.Run
	if runner == nil {
		runner = runPrivilegedShellScript
	}
	return runner(ctx, script, prompt)
}
