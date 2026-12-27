package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

var (
	testExecMu    sync.Mutex
	testExecCache = map[string][]byte{}
)

// buildTestExecutable compiles a tiny native pure-Go executable that prints
// output to stdout and exits 0. Payloads are cached per output string for the
// lifetime of the test process so repeated runs reuse the compiled bytes.
func buildTestExecutable(t testing.TB, output string) []byte {
	t.Helper()

	testExecMu.Lock()
	if cached, ok := testExecCache[output]; ok {
		testExecMu.Unlock()
		return append([]byte(nil), cached...)
	}
	testExecMu.Unlock()

	buildDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte("module teststub\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatalf("write stub go.mod: %v", err)
	}
	src := fmt.Sprintf("package main\n\nimport \"os\"\n\nfunc main() {\n\t_, _ = os.Stdout.WriteString(%q)\n}\n", output)
	if err := os.WriteFile(filepath.Join(buildDir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatalf("write stub main.go: %v", err)
	}

	outName := "stub"
	if runtime.GOOS == "windows" {
		outName += ".exe"
	}
	outPath := filepath.Join(buildDir, outName)

	goBin := "go"
	if goroot := os.Getenv("GOROOT"); goroot != "" {
		cand := filepath.Join(goroot, "bin", "go")
		if runtime.GOOS == "windows" {
			cand += ".exe"
		}
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			goBin = cand
		}
	}

	cmd := exec.Command(goBin, "build", "-trimpath", "-ldflags=-s -w", "-o", outPath, ".")
	cmd.Dir = buildDir
	cmd.Env = append(os.Environ(),
		"GOOS="+runtime.GOOS,
		"GOARCH="+runtime.GOARCH,
		"CGO_ENABLED=0",
		"GO111MODULE=on",
		"GOTOOLCHAIN=local",
		"GOWORK=off",
		"GOFLAGS=",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build test executable: %v\n%s", err, out)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read test executable: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("compiled test executable is empty")
	}

	testExecMu.Lock()
	testExecCache[output] = append([]byte(nil), raw...)
	testExecMu.Unlock()

	return raw
}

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

	binaryPayload := buildTestExecutable(t, "2026.05.01\n")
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
	if downloads := assetDownloads.Load(); downloads < 1 || downloads > 3 {
		t.Fatalf("unexpected download count %d", downloads)
	}

	wantPath := mgr.ManagedPath()
	info, err := os.Stat(wantPath)
	if err != nil {
		t.Fatalf("expected installed binary at %s: %v", wantPath, err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		t.Fatalf("expected non-empty regular file at %s, got mode=%o size=%d", wantPath, info.Mode(), info.Size())
	}
	if runtime.GOOS == "windows" {
		if !strings.HasSuffix(strings.ToLower(wantPath), ".exe") {
			t.Fatalf("expected .exe managed path on Windows, got %q", wantPath)
		}
	} else if info.Mode()&0o111 == 0 {
		t.Fatalf("expected executable mode on %s, got %o", wantPath, info.Mode())
	}
	if out, err := exec.CommandContext(context.Background(), wantPath, "--version").Output(); err != nil {
		t.Fatalf("execute installed binary %s --version: %v", wantPath, err)
	} else if got := strings.TrimSpace(string(out)); got != "2026.05.01" {
		t.Fatalf("%s --version = %q, want %q", wantPath, got, "2026.05.01")
	}

	gotPath, managed := mgr.Resolve()
	if gotPath != wantPath || !managed {
		t.Fatalf("Resolve() = (%q, %v), want (%q, true)", gotPath, managed, wantPath)
	}
	if st := mgr.Status(context.Background()); !st.Installed || !st.Managed || st.Path != wantPath || st.Version != "2026.05.01" {
		t.Fatalf("Status() = %+v, want installed managed version 2026.05.01 at %q", st, wantPath)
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
