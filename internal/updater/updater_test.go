package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.1.0", 0},
		{"v0.1.1", "0.1.1", 0},
		{"0.1.2", "0.1.1", 1},
		{"0.1.1", "0.1.2", -1},
		{"0.2.0", "0.1.9", 1},
		{"1.0.0", "0.99.99", 1},
		{"0.2.0-beta.1", "0.2.0", -1},
		{"0.2.0", "0.2.0-beta.1", 1},
		{"0.2.0-beta.2", "0.2.0-beta.1", 1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseSHA256Sums(t *testing.T) {
	raw := `
780a077ff5bb89c139ae87f9cfb1c31c03b6bba564972de08af80d3352197342  XiaomiMic-0.1.1-darwin-universal.dmg
cac19280ac6b2c299dae6f625c9dd16012508fd5430d458c2be7beed15431a2b  XiaomiMic-0.1.1-darwin-arm64.zip
2e82f003933f5b3b5ce01efd686d234a863fdffc9b6d6b47ce0cb77300ab3fb8 *XiaomiMic-0.1.1-darwin-amd64.zip
`
	sum, ok := ParseSHA256Sums(strings.NewReader(raw), "XiaomiMic-0.1.1-darwin-arm64.zip")
	if !ok || sum != "cac19280ac6b2c299dae6f625c9dd16012508fd5430d458c2be7beed15431a2b" {
		t.Fatalf("ParseSHA256Sums(arm64) = (%q, %v)", sum, ok)
	}
	sum2, ok2 := ParseSHA256Sums(strings.NewReader(raw), "XiaomiMic-0.1.1-darwin-amd64.zip")
	if !ok2 || sum2 != "2e82f003933f5b3b5ce01efd686d234a863fdffc9b6d6b47ce0cb77300ab3fb8" {
		t.Fatalf("ParseSHA256Sums(amd64) = (%q, %v)", sum2, ok2)
	}
	if _, ok := ParseSHA256Sums(strings.NewReader(raw), "missing.zip"); ok {
		t.Fatal("expected missing.zip not found")
	}
}

func TestResolveAppBundlePath(t *testing.T) {
	if got := ResolveAppBundlePath("/Applications/XiaomiMic.app/Contents/MacOS/XiaomiMic"); got != "/Applications/XiaomiMic.app" {
		t.Fatalf("ResolveAppBundlePath(.app) = %q", got)
	}
	if got := ResolveAppBundlePath("/usr/local/bin/xiaomi-mic"); got != "" {
		t.Fatalf("ResolveAppBundlePath(raw bin) = %q, want empty", got)
	}
}

func TestCheckAvailableAndUpToDate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/crossly/xiaomi-mic/releases/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{
			"tag_name": "v0.1.2",
			"html_url": "https://example.test/releases/v0.1.2",
			"published_at": "2026-12-08T04:00:00Z",
			"assets": [
				{"name": "XiaomiMic-0.1.2-darwin-arm64.zip", "browser_download_url": "https://example.test/arm64.zip", "size": 12345},
				{"name": "XiaomiMic-0.1.2-darwin-amd64.zip", "browser_download_url": "https://example.test/amd64.zip", "size": 23456},
				{"name": "SHA256SUMS.txt", "browser_download_url": "https://example.test/SHA256SUMS.txt", "size": 300}
			]
		}`)
	}))
	defer srv.Close()

	u := New(Options{
		APIBaseURL:     srv.URL,
		CurrentVersion: "0.1.1",
		Arch:           "arm64",
		HTTPClient:     srv.Client(),
	})

	rel, hasUpdate, err := u.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !hasUpdate {
		t.Fatal("expected hasUpdate=true")
	}
	if rel.Version != "0.1.2" || rel.AssetName != "XiaomiMic-0.1.2-darwin-arm64.zip" || rel.AssetURL != "https://example.test/arm64.zip" || rel.SHA256URL != "https://example.test/SHA256SUMS.txt" {
		t.Fatalf("unexpected release info: %+v", rel)
	}

	uLatest := New(Options{
		APIBaseURL:     srv.URL,
		CurrentVersion: "0.1.2",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})
	rel2, hasUpdate2, err := uLatest.Check(context.Background())
	if err != nil {
		t.Fatalf("Check(latest): %v", err)
	}
	if hasUpdate2 {
		t.Fatal("expected hasUpdate=false when on latest")
	}
	if rel2.AssetName != "XiaomiMic-0.1.2-darwin-amd64.zip" {
		t.Fatalf("expected amd64 asset, got %q", rel2.AssetName)
	}
}

func TestInstallRejectsUnbundledAndSHA256Mismatch(t *testing.T) {
	uUnbundled := New(Options{
		CurrentVersion: "0.1.1",
		AppBundlePath:  "/tmp/not-a-bundle",
	})
	if err := uUnbundled.Install(context.Background(), ReleaseInfo{AssetURL: "https://example.test/a.zip"}, nil); err == nil {
		t.Fatal("expected error for unbundled app")
	}

	fakeApp := filepath.Join(t.TempDir(), "XiaomiMic.app")
	if err := os.MkdirAll(filepath.Join(fakeApp, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	payload := []byte("corrupted-zip-content")
	wrongHash := sha256.Sum256([]byte("different-content"))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/arm64.zip":
			_, _ = w.Write(payload)
		case "/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  XiaomiMic-0.1.2-darwin-arm64.zip\n", hex.EncodeToString(wrongHash[:]))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	u := New(Options{
		CurrentVersion: "0.1.1",
		Arch:           "arm64",
		HTTPClient:     srv.Client(),
		AppBundlePath:  fakeApp,
	})
	err := u.Install(context.Background(), ReleaseInfo{
		Version:   "0.1.2",
		TagName:   "v0.1.2",
		AssetName: "XiaomiMic-0.1.2-darwin-arm64.zip",
		AssetURL:  srv.URL + "/arm64.zip",
		SHA256URL: srv.URL + "/SHA256SUMS.txt",
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
}
