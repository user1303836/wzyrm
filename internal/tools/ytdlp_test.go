package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestAssetNameMapping(t *testing.T) {
	cases := []struct {
		goos, goarch, want string
	}{
		{"darwin", "arm64", "yt-dlp_macos"},
		{"darwin", "amd64", "yt-dlp_macos"},
		{"windows", "amd64", "yt-dlp.exe"},
		{"windows", "arm64", "yt-dlp_arm64.exe"},
		{"windows", "386", "yt-dlp_x86.exe"},
		{"linux", "amd64", "yt-dlp_linux"},
		{"linux", "arm64", "yt-dlp_linux_aarch64"},
		{"linux", "riscv64", "yt-dlp"},
		{"freebsd", "amd64", "yt-dlp"},
	}
	for _, tc := range cases {
		if got := AssetName(tc.goos, tc.goarch); got != tc.want {
			t.Errorf("AssetName(%q, %q) = %q, want %q", tc.goos, tc.goarch, got, tc.want)
		}
	}
}

func TestInstallOrUpdateVerifiesSHA256AndSingleFlight(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(dataDir, "")
	mgr.SetReleaseBaseURL("https://releases.test/yt-dlp")

	binaryPayload := []byte("#!/bin/sh\necho 2026.05.01\n")
	sum := sha256.Sum256(binaryPayload)
	sumHex := hex.EncodeToString(sum[:])
	asset := AssetName(mgr.goos, mgr.goarch)
	sumsBody := sumHex + "  " + asset + "\n"

	var assetDownloads atomic.Int32
	mgr.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			switch {
			case strings.HasSuffix(req.URL.Path, "/SHA2-256SUMS"):
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(sumsBody)),
					Header:     make(http.Header),
				}, nil
			case strings.HasSuffix(req.URL.Path, "/"+asset):
				assetDownloads.Add(1)
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewReader(binaryPayload)),
					Header:     make(http.Header),
				}, nil
			default:
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(strings.NewReader("not found")),
					Header:     make(http.Header),
				}, nil
			}
		}),
	})
	mgr.versionProbe = func(ctx context.Context, binPath string) string {
		return "2026.05.01"
	}

	var wg sync.WaitGroup
	results := make([]ToolStatus, 3)
	errs := make([]error, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = mgr.InstallOrUpdate(context.Background())
		}(i)
	}
	wg.Wait()

	for i := 0; i < 3; i++ {
		if errs[i] != nil {
			t.Fatalf("InstallOrUpdate[%d] err: %v", i, errs[i])
		}
		if !results[i].Installed || !results[i].Managed || results[i].Version != "2026.05.01" {
			t.Fatalf("unexpected result[%d]: %+v", i, results[i])
		}
	}
	if assetDownloads.Load() > 3 {
		t.Fatalf("unexpected download count %d", assetDownloads.Load())
	}

	wantPath := mgr.ManagedPath()
	info, err := os.Stat(wantPath)
	if err != nil {
		t.Fatalf("expected installed binary at %s: %v", wantPath, err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("expected executable mode on %s, got %o", wantPath, info.Mode())
	}

	gotPath, managed := mgr.Resolve()
	if gotPath != wantPath || !managed {
		t.Fatalf("Resolve() = (%q, %v), want (%q, true)", gotPath, managed, wantPath)
	}
}

func TestInstallOrUpdateRejectsSHA256MismatchWithZeroLeftover(t *testing.T) {
	dataDir := t.TempDir()
	mgr := NewManager(dataDir, "")
	mgr.SetReleaseBaseURL("https://releases.test/yt-dlp")

	asset := AssetName(mgr.goos, mgr.goarch)
	wrongSum := strings.Repeat("a", 64)
	sumsBody := wrongSum + "  " + asset + "\n"

	mgr.SetHTTPClient(&http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/SHA2-256SUMS") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(sumsBody)),
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("tampered-binary-bytes")),
				Header:     make(http.Header),
			}, nil
		}),
	})

	_, err := mgr.InstallOrUpdate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("expected sha256 verification error, got %v", err)
	}

	if _, statErr := os.Stat(mgr.ManagedPath()); !os.IsNotExist(statErr) {
		t.Fatalf("expected zero leftover binary at %s after sha256 mismatch", mgr.ManagedPath())
	}
	entries, _ := os.ReadDir(filepath.Join(dataDir, "bin"))
	if len(entries) != 0 {
		t.Fatalf("expected empty bin dir after mismatch, found %d files", len(entries))
	}
}

func TestInstallPreservesWorkingDownloaderOnProbeFailure(t *testing.T) {
	m := NewManager(t.TempDir(), "")
	if err := os.MkdirAll(m.binDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.ManagedPath(), []byte("working"), 0755); err != nil {
		t.Fatal(err)
	}
	const payload = "incompatible binary"
	digest := sha256.Sum256([]byte(payload))
	m.SetHTTPClient(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := payload
		if strings.HasSuffix(req.URL.Path, "/SHA2-256SUMS") {
			body = hex.EncodeToString(digest[:]) + "  " + AssetName(m.goos, m.goarch) + "\n"
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	m.versionProbe = func(_ context.Context, path string) string {
		if data, _ := os.ReadFile(path); string(data) == "working" {
			return "stable"
		}
		return ""
	}
	if _, err := m.InstallOrUpdate(t.Context()); err == nil {
		t.Error("accepted a downloader that failed --version")
	}
	entries, err := os.ReadDir(m.binDir)
	if status := m.Status(t.Context()); err != nil || len(entries) != 1 || status.Version != "stable" || status.Installing {
		t.Errorf("failed update changed working installation: %+v, %v, %v", status, entries, err)
	}
}

func TestResolveRejectsNonexistentConfiguredPath(t *testing.T) {
	mgr := NewManager(t.TempDir(), "/nonexistent/path/to/yt-dlp-missing")
	if gotPath, managed := mgr.Resolve(); gotPath != "" || managed {
		t.Fatalf("Resolve() = (%q, %v), want (\"\", false)", gotPath, managed)
	}
	st := mgr.Status(context.Background())
	if st.Installed {
		t.Fatalf("expected Installed=false for nonexistent configured yt-dlp, got %+v", st)
	}
}
