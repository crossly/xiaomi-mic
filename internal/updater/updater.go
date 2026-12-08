package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRepo       = "crossly/xiaomi-mic"
	DefaultAPIBaseURL = "https://api.github.com"
	appBundleName     = "XiaomiMic.app"
	appBinaryRelPath  = "Contents/MacOS/XiaomiMic"
)

// Status represents the lifecycle phase of an update check or installation.
type Status string

const (
	StatusIdle        Status = "idle"
	StatusChecking    Status = "checking"
	StatusUpToDate    Status = "up_to_date"
	StatusAvailable   Status = "available"
	StatusDownloading Status = "downloading"
	StatusInstalling  Status = "installing"
	StatusError       Status = "error"
)

// ReleaseInfo describes a GitHub release and its matching macOS archive asset.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tagName"`
	HTMLURL     string `json:"htmlUrl"`
	AssetName   string `json:"assetName"`
	AssetURL    string `json:"assetUrl"`
	AssetSize   int64  `json:"assetSize"`
	SHA256URL   string `json:"sha256Url,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
}

// State holds the current update status snapshot exposed to the UI.
type State struct {
	Status          Status
	CurrentVersion  string
	Latest          *ReleaseInfo
	Progress        float64
	DownloadedBytes int64
	TotalBytes      int64
	Error           string
	CheckedAt       time.Time
	CanSelfUpdate   bool
}

// Clone returns a deep copy of State.
func (s State) Clone() State {
	out := s
	if s.Latest != nil {
		cp := *s.Latest
		out.Latest = &cp
	}
	return out
}

// Options configures a GitHub-backed Updater.
type Options struct {
	Repo           string
	APIBaseURL     string
	CurrentVersion string
	Arch           string
	HTTPClient     *http.Client
	AppBundlePath  string
}

// Updater checks GitHub Releases for new versions and installs .app updates on macOS.
type Updater struct {
	repo           string
	apiBaseURL     string
	currentVersion string
	arch           string
	httpClient     *http.Client
	appBundlePath  string
}

// New creates an Updater with sensible defaults for crossly/xiaomi-mic.
func New(opts Options) *Updater {
	repo := strings.TrimSpace(opts.Repo)
	if repo == "" {
		repo = DefaultRepo
	}
	apiBase := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if apiBase == "" {
		apiBase = DefaultAPIBaseURL
	}
	arch := strings.TrimSpace(opts.Arch)
	if arch == "" {
		arch = runtime.GOARCH
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	bundlePath := strings.TrimSpace(opts.AppBundlePath)
	if bundlePath == "" {
		bundlePath = detectCurrentAppBundle()
	}
	return &Updater{
		repo:           repo,
		apiBaseURL:     apiBase,
		currentVersion: NormalizeVersion(opts.CurrentVersion),
		arch:           arch,
		httpClient:     client,
		appBundlePath:  bundlePath,
	}
}

// CurrentVersion returns the normalized version of the running app.
func (u *Updater) CurrentVersion() string {
	return u.currentVersion
}

// CanSelfUpdate reports whether the running process is inside a writable .app bundle.
func (u *Updater) CanSelfUpdate() bool {
	return isAppBundlePath(u.appBundlePath)
}

// AppBundlePath returns the resolved enclosing .app bundle path, or "" if unbundled.
func (u *Updater) AppBundlePath() string {
	return u.appBundlePath
}

type githubRelease struct {
	TagName     string        `json:"tag_name"`
	HTMLURL     string        `json:"html_url"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt string        `json:"published_at"`
	Assets      []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

// Check queries GitHub Releases for the latest release and reports whether an update is available.
func (u *Updater) Check(ctx context.Context) (*ReleaseInfo, bool, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", u.apiBaseURL, u.repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, false, fmt.Errorf("updater: build request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", fmt.Sprintf("XiaomiMic/%s", u.currentVersion))

	resp, err := u.httpClient.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("updater: request latest release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("updater: GitHub API returned HTTP %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return nil, false, fmt.Errorf("updater: decode release response: %w", err)
	}
	if rel.TagName == "" {
		return nil, false, errors.New("updater: latest release has empty tag_name")
	}

	ver := NormalizeVersion(rel.TagName)
	info := &ReleaseInfo{
		Version:     ver,
		TagName:     rel.TagName,
		HTMLURL:     rel.HTMLURL,
		PublishedAt: rel.PublishedAt,
	}

	wantArchSuffix := fmt.Sprintf("-darwin-%s.zip", u.arch)
	for _, asset := range rel.Assets {
		switch {
		case strings.EqualFold(asset.Name, "SHA256SUMS.txt"):
			info.SHA256URL = asset.BrowserDownloadURL
		case strings.HasSuffix(strings.ToLower(asset.Name), wantArchSuffix):
			info.AssetName = asset.Name
			info.AssetURL = asset.BrowserDownloadURL
			info.AssetSize = asset.Size
		}
	}

	hasUpdate := CompareVersions(ver, u.currentVersion) > 0
	return info, hasUpdate, nil
}

// Install downloads the release archive, verifies SHA-256 if available, extracts the new .app,
// strips quarantine attributes, and launches a detached helper that replaces the current bundle
// and relaunches XiaomiMic after the current process exits.
func (u *Updater) Install(ctx context.Context, rel ReleaseInfo, onProgress func(downloaded, total int64)) error {
	if !isAppBundlePath(u.appBundlePath) {
		return errors.New("updater: self-update requires running from XiaomiMic.app bundle")
	}
	if rel.AssetURL == "" {
		return fmt.Errorf("updater: no macOS %s update archive found in release %s", u.arch, rel.TagName)
	}
	if err := checkDirWritable(filepath.Dir(u.appBundlePath)); err != nil {
		return fmt.Errorf("updater: install directory is not writable: %w", err)
	}

	stageDir, err := os.MkdirTemp("", "xiaomi-mic-update-*")
	if err != nil {
		return fmt.Errorf("updater: create staging dir: %w", err)
	}
	keepStage := false
	defer func() {
		if !keepStage {
			_ = os.RemoveAll(stageDir)
		}
	}()

	archiveName := rel.AssetName
	if archiveName == "" {
		archiveName = fmt.Sprintf("XiaomiMic-%s-darwin-%s.zip", rel.Version, u.arch)
	}
	zipPath := filepath.Join(stageDir, filepath.Base(archiveName))

	actualSHA, err := u.downloadFile(ctx, rel.AssetURL, zipPath, rel.AssetSize, onProgress)
	if err != nil {
		return err
	}

	if rel.SHA256URL != "" {
		expectedSHA, err := u.fetchExpectedSHA256(ctx, rel.SHA256URL, rel.AssetName)
		if err != nil {
			return err
		}
		if expectedSHA != "" && !strings.EqualFold(actualSHA, expectedSHA) {
			return fmt.Errorf("updater: SHA-256 mismatch for %s (got %s, want %s)", rel.AssetName, actualSHA, expectedSHA)
		}
	}

	extractDir := filepath.Join(stageDir, "extracted")
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return fmt.Errorf("updater: create extract dir: %w", err)
	}
	if out, err := exec.CommandContext(ctx, "ditto", "-x", "-k", zipPath, extractDir).CombinedOutput(); err != nil {
		return fmt.Errorf("updater: extract archive: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	newAppPath := filepath.Join(extractDir, appBundleName)
	if !isValidAppBundle(newAppPath) {
		return fmt.Errorf("updater: extracted archive does not contain a valid %s", appBundleName)
	}

	// Best-effort remove quarantine xattrs so Gatekeeper does not block relaunch.
	_ = exec.CommandContext(ctx, "xattr", "-cr", newAppPath).Run()

	if err := launchSwapHelper(os.Getpid(), newAppPath, u.appBundlePath, stageDir); err != nil {
		return err
	}
	keepStage = true
	return nil
}

func (u *Updater) downloadFile(
	ctx context.Context,
	url string,
	dstPath string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("updater: build download request: %w", err)
	}
	req.Header.Set("User-Agent", fmt.Sprintf("XiaomiMic/%s", u.currentVersion))

	// Use a client without short timeout for downloading binary archives.
	dlClient := &http.Client{
		Transport: u.httpClient.Transport,
		Timeout:   5 * time.Minute,
	}
	resp, err := dlClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("updater: download archive: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("updater: archive download returned HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("updater: create archive file: %w", err)
	}
	defer f.Close()

	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var downloaded int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return "", fmt.Errorf("updater: write archive file: %w", err)
			}
			_, _ = hasher.Write(buf[:n])
			downloaded += int64(n)
			if onProgress != nil {
				onProgress(downloaded, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", fmt.Errorf("updater: read archive stream: %w", readErr)
		}
	}

	if err := f.Close(); err != nil {
		return "", fmt.Errorf("updater: close archive file: %w", err)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func (u *Updater) fetchExpectedSHA256(ctx context.Context, url, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("updater: build checksum request: %w", err)
	}
	req.Header.Set("User-Agent", fmt.Sprintf("XiaomiMic/%s", u.currentVersion))

	resp, err := u.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("updater: fetch SHA256SUMS.txt: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("updater: SHA256SUMS.txt returned HTTP %d", resp.StatusCode)
	}
	sum, ok := ParseSHA256Sums(io.LimitReader(resp.Body, 256<<10), assetName)
	if !ok {
		return "", fmt.Errorf("updater: checksum for %s not found in SHA256SUMS.txt", assetName)
	}
	return sum, nil
}

// ParseSHA256Sums extracts the expected SHA-256 hex digest for filename from a shasum output stream.
func ParseSHA256Sums(r io.Reader, filename string) (string, bool) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == filename || filepath.Base(name) == filename {
			return strings.ToLower(fields[0]), true
		}
	}
	return "", false
}

// launchSwapHelper spawns a detached shell script that waits for pid to exit,
// atomically swaps dstApp with srcApp, cleans up stageDir, and relaunches dstApp.
func launchSwapHelper(pid int, srcApp, dstApp, stageDir string) error {
	script := `
PID="$1"
SRC="$2"
DST="$3"
STAGE="$4"
BACKUP="${DST}.old-update"

i=0
while kill -0 "$PID" 2>/dev/null; do
  i=$((i + 1))
  if [ "$i" -ge 150 ]; then
    break
  fi
  sleep 0.1
done

rm -rf "$BACKUP"
if mv "$DST" "$BACKUP"; then
  if mv "$SRC" "$DST"; then
    rm -rf "$BACKUP"
    xattr -cr "$DST" 2>/dev/null || true
    rm -rf "$STAGE"
    open -n "$DST"
    exit 0
  else
    mv "$BACKUP" "$DST" 2>/dev/null || true
  fi
fi
rm -rf "$STAGE"
exit 1
`
	cmd := exec.Command("/bin/sh", "-c", script, "xiaomi-mic-updater", strconv.Itoa(pid), srcApp, dstApp, stageDir)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("updater: launch install helper: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

// NormalizeVersion strips a leading "v"/"V" and whitespace from a version string.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// CompareVersions compares two semantic versions (ignoring optional leading "v").
// Returns -1 if a < b, 0 if a == b, and 1 if a > b.
func CompareVersions(a, b string) int {
	aCore, aPre := splitVersion(NormalizeVersion(a))
	bCore, bPre := splitVersion(NormalizeVersion(b))

	maxLen := len(aCore)
	if len(bCore) > maxLen {
		maxLen = len(bCore)
	}
	for i := 0; i < maxLen; i++ {
		av, bv := 0, 0
		if i < len(aCore) {
			av = aCore[i]
		}
		if i < len(bCore) {
			bv = bCore[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}

	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre == "":
		return 1 // release > prerelease
	case bPre == "":
		return -1
	case aPre < bPre:
		return -1
	case aPre > bPre:
		return 1
	default:
		return 0
	}
}

func splitVersion(v string) ([]int, string) {
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	var pre string
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	if v == "" {
		return nil, pre
	}
	parts := strings.Split(v, ".")
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			n = 0
		}
		nums[i] = n
	}
	return nums, pre
}

// ResolveAppBundlePath locates the enclosing *.app bundle from an executable path,
// or returns "" if the executable is not running inside a .app bundle.
func ResolveAppBundlePath(exePath string) string {
	clean := filepath.Clean(exePath)
	if clean == "." || clean == "" {
		return ""
	}
	dir := clean
	for {
		if strings.HasSuffix(strings.ToLower(dir), ".app") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

func detectCurrentAppBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		exe = resolved
	}
	return ResolveAppBundlePath(exe)
}

func isAppBundlePath(path string) bool {
	if path == "" || !strings.HasSuffix(strings.ToLower(path), ".app") {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func isValidAppBundle(appPath string) bool {
	if !isAppBundlePath(appPath) {
		return false
	}
	st, err := os.Stat(filepath.Join(appPath, appBinaryRelPath))
	return err == nil && !st.IsDir()
}

func checkDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".xiaomi-mic-write-test-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

// OpenURL opens an http(s) URL in the default macOS browser.
func OpenURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if !strings.HasPrefix(rawURL, "https://") && !strings.HasPrefix(rawURL, "http://") {
		return fmt.Errorf("updater: refusing to open non-http URL %q", rawURL)
	}
	if err := exec.Command("open", rawURL).Run(); err != nil {
		return fmt.Errorf("updater: open url: %w", err)
	}
	return nil
}
