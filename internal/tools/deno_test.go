package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDenoArchivesPinned(t *testing.T) {
	wantPlatforms := []string{
		"darwin/arm64",
		"darwin/amd64",
		"linux/amd64",
		"linux/arm64",
		"windows/amd64",
	}
	for _, platform := range wantPlatforms {
		goos, arch, _ := strings.Cut(platform, "/")
		a := denoArchive(goos, arch)
		if a == nil {
			t.Fatalf("missing pinned Deno archive for %s", platform)
		}
		if !strings.HasPrefix(a.URL, "https://github.com/denoland/deno/releases/download/v2.9.9/deno-") ||
			!strings.HasSuffix(a.URL, ".zip") || !isHexDigest(a.SHA256) {
			t.Fatalf("invalid Deno archive for %s: %+v", platform, a)
		}
	}
	if denoArchive("freebsd", "riscv64") != nil {
		t.Fatal("unsupported platform selected a Deno archive")
	}
	if err := (&DenoInstaller{}).Install(t.Context(), t.TempDir()); !errors.Is(err, ErrUnsupportedDeno) {
		t.Fatalf("expected ErrUnsupportedDeno, got %v", err)
	}
}

func TestDenoClientBlocksNonHTTPSRedirects(t *testing.T) {
	inst := NewDenoInstaller()
	if inst.Client == nil || inst.Client.CheckRedirect == nil {
		t.Fatal("expected default HTTPS redirect guard")
	}
	httpReq, _ := http.NewRequest(http.MethodGet, "http://example.com/deno.zip", nil)
	if err := inst.Client.CheckRedirect(httpReq, []*http.Request{httpReq}); err == nil {
		t.Fatal("expected HTTP redirect to be rejected")
	}
	httpsReq, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/deno.zip", nil)
	if err := inst.Client.CheckRedirect(httpsReq, []*http.Request{httpsReq}); err != nil {
		t.Fatalf("expected HTTPS redirect to succeed, got %v", err)
	}
	tooMany := make([]*http.Request, 10)
	if err := inst.Client.CheckRedirect(httpsReq, tooMany); err == nil {
		t.Fatal("expected >=10 redirects to be rejected")
	}
}

func testDenoInstaller(t *testing.T, rawZip []byte) *DenoInstaller {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(rawZip)
	}))
	t.Cleanup(srv.Close)
	i := NewDenoInstaller()
	i.Client = srv.Client()
	i.Archive = &DenoArchive{
		URL:    srv.URL + "/deno.zip",
		SHA256: fmt.Sprintf("%x", sha256.Sum256(rawZip)),
	}
	return i
}

func TestDenoInstallVerifiesSHA256ZipSlipSymlinkAndCommits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	dir := t.TempDir()
	goodBin := "#!/bin/sh\necho 'deno 2.9.9 (stable, release, aarch64-apple-darwin)'\n"
	goodZip := zipTools(t, map[string]string{"deno": goodBin})
	i := testDenoInstaller(t, goodZip)

	if err := i.Install(t.Context(), dir); err != nil {
		t.Fatalf("Install: %v", err)
	}

	check := func() {
		t.Helper()
		bin := filepath.Join(dir, "bin")
		dst := filepath.Join(bin, "deno")
		b, err := os.ReadFile(dst)
		if err != nil || string(b) != goodBin || !isExecutableFile(dst) {
			t.Fatalf("installed deno corrupted: %q, err=%v", b, err)
		}
		if entries, err := os.ReadDir(bin); err != nil || len(entries) != 1 {
			t.Fatalf("staging files leaked: %v, %v", entries, err)
		}
	}
	check()

	// Build a ZIP containing a symlink entry named "deno".
	var symlinkBuf bytes.Buffer
	zw := zip.NewWriter(&symlinkBuf)
	hdr := &zip.FileHeader{Name: "deno", Method: zip.Store}
	hdr.SetMode(os.ModeSymlink | 0o777)
	f, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("/etc/passwd")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	// Build a ZIP with duplicate "deno" entries.
	var dupBuf bytes.Buffer
	dw := zip.NewWriter(&dupBuf)
	for range 2 {
		ef, err := dw.Create("deno")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = ef.Write([]byte(goodBin))
	}
	_ = dw.Close()

	badCases := map[string][]byte{
		"truncated":      []byte("PK"),
		"zip-slip":       zipTools(t, map[string]string{"../../deno": goodBin}),
		"nested-path":    zipTools(t, map[string]string{"subdir/deno": goodBin}),
		"missing-binary": zipTools(t, map[string]string{"README.txt": "hello"}),
		"symlink":        symlinkBuf.Bytes(),
		"duplicate":      dupBuf.Bytes(),
		"wrong-program":  zipTools(t, map[string]string{"deno": "#!/bin/sh\necho 'node v22.0.0'\n"}),
	}
	for name, badZip := range badCases {
		t.Run(name, func(t *testing.T) {
			if err := testDenoInstaller(t, badZip).Install(t.Context(), dir); err == nil {
				t.Fatalf("accepted invalid deno archive (%s)", name)
			}
			check()
		})
	}

	// Mismatched SHA-256
	i.Archive.SHA256 = strings.Repeat("0", 64)
	if err := i.Install(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA-256 error, got %v", err)
	}
	check()

	// Context canceled
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	i.Archive.SHA256 = fmt.Sprintf("%x", sha256.Sum256(goodZip))
	if err := i.Install(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	check()
}

func TestDenoWindowsArchiveOnlyExtractsDenoExe(t *testing.T) {
	raw := zipTools(t, map[string]string{
		"deno.exe":          "MZ-deno-exe",
		"deno":              "unix-binary",
		"nested/deno.exe":   "wrong",
		"README.md":         "docs",
		"../../escape.exe":  "escape",
	})
	i := testDenoInstaller(t, raw)
	i.goos = "windows"
	stage := t.TempDir()
	if err := i.downloadAndExtract(t.Context(), stage, "deno.exe"); err != nil {
		t.Fatalf("downloadAndExtract: %v", err)
	}
	entries, err := os.ReadDir(stage)
	if err != nil || len(entries) != 1 || entries[0].Name() != "deno.exe" {
		t.Fatalf("unexpected extracted entries: %v, %v", entries, err)
	}
	got, _ := os.ReadFile(filepath.Join(stage, "deno.exe"))
	if string(got) != "MZ-deno-exe" {
		t.Fatalf("unexpected deno.exe content: %q", got)
	}
}

func TestDenoInstallCoalescesConcurrentCallers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	dir := t.TempDir()
	raw := zipTools(t, map[string]string{"deno": "#!/bin/sh\necho 'deno 2.9.9'\n"})
	var downloads atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	inst := NewDenoInstaller()
	inst.Client = srv.Client()
	inst.Archive = &DenoArchive{
		URL:    srv.URL + "/deno.zip",
		SHA256: fmt.Sprintf("%x", sha256.Sum256(raw)),
	}

	var wg sync.WaitGroup
	errs := make([]error, 3)
	for idx := range 3 {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			errs[k] = inst.Install(t.Context(), dir)
		}(idx)
	}

	<-started
	if !inst.Installing() {
		t.Fatal("expected Installing() == true while in flight")
	}

	// A canceled waiter returns context.Canceled without aborting the shared install.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := inst.Install(canceled, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled for canceled waiter, got %v", err)
	}

	close(release)
	wg.Wait()

	for k, err := range errs {
		if err != nil {
			t.Fatalf("caller %d failed: %v", k, err)
		}
	}
	if downloads.Load() != 1 {
		t.Fatalf("expected 1 coalesced download, got %d", downloads.Load())
	}
	if inst.Installing() {
		t.Fatal("expected Installing() == false after completion")
	}
}

func TestDenoEnsureSkipsDownloadWhenWorkingJSRuntimeExists(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	dir := t.TempDir()

	// Create a fake working Node v22 binary and an old Node v18 binary.
	node22 := filepath.Join(dir, "node22")
	if err := os.WriteFile(node22, []byte("#!/bin/sh\necho 'v22.14.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	node18 := filepath.Join(dir, "node18")
	if err := os.WriteFile(node18, []byte("#!/bin/sh\necho 'v18.19.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	goodZip := zipTools(t, map[string]string{"deno": "#!/bin/sh\necho 'deno 2.9.9'\n"})
	var downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		_, _ = w.Write(goodZip)
	}))
	defer srv.Close()

	inst := NewDenoInstaller()
	inst.Client = srv.Client()
	inst.Archive = &DenoArchive{
		URL:    srv.URL + "/deno.zip",
		SHA256: fmt.Sprintf("%x", sha256.Sum256(goodZip)),
	}

	// 1. Working Node v22 detected -> zero downloads!
	inst.SetDetectFunc(func(string) []JSRuntime {
		return []JSRuntime{{Name: "node", Path: node22, Managed: false}}
	})
	rt, err := inst.Ensure(t.Context(), dir)
	if err != nil || rt.Name != "node" || rt.Path != node22 || rt.Managed {
		t.Fatalf("Ensure with Node 22 = (%+v, %v)", rt, err)
	}
	if downloads.Load() != 0 {
		t.Fatalf("expected 0 Deno downloads when Node 22 present, got %d", downloads.Load())
	}

	// 2. Old Node v18 detected -> rejected as unsupported, installs managed Deno!
	inst.SetDetectFunc(func(string) []JSRuntime {
		return []JSRuntime{{Name: "node", Path: node18, Managed: false}}
	})
	rt, err = inst.Ensure(t.Context(), dir)
	if err != nil || rt.Name != "deno" || !rt.Managed || rt.Path != filepath.Join(dir, "bin", "deno") {
		t.Fatalf("Ensure with Node 18 = (%+v, %v)", rt, err)
	}
	if downloads.Load() != 1 {
		t.Fatalf("expected 1 Deno download to replace old Node 18, got %d", downloads.Load())
	}
}

func TestFindJSRuntimesCrossPlatformAndWindowsPaths(t *testing.T) {
	// 1. Windows standard locations (.exe) without PATH entries
	winRoot := t.TempDir()
	winData := filepath.Join(winRoot, "data")
	winHome := filepath.Join(winRoot, "Users", "Alice")
	winPF := filepath.Join(winRoot, "ProgramFiles")

	mustTouch := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("exe"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	userDeno := filepath.Join(winHome, ".deno", "bin", "deno.exe")
	userBun := filepath.Join(winHome, ".bun", "bin", "bun.exe")
	pfNode := filepath.Join(winPF, "nodejs", "node.exe")
	mustTouch(userDeno)
	mustTouch(userBun)
	mustTouch(pfNode)

	winEnv := func(k string) string {
		switch k {
		case "USERPROFILE":
			return winHome
		case "ProgramFiles":
			return winPF
		default:
			return ""
		}
	}

	rts := findJSRuntimesForOS(winData, "windows", winHome, winEnv, nil, isExecutableForOS)
	if len(rts) != 3 {
		t.Fatalf("expected 3 Windows runtimes (deno, node, bun), got %+v", rts)
	}
	if rts[0].Name != "deno" || rts[0].Path != userDeno || rts[0].Managed {
		t.Fatalf("unexpected Windows deno runtime: %+v", rts[0])
	}
	if rts[1].Name != "node" || rts[1].Path != pfNode || rts[1].Managed {
		t.Fatalf("unexpected Windows node runtime: %+v", rts[1])
	}
	if rts[2].Name != "bun" || rts[2].Path != userBun || rts[2].Managed {
		t.Fatalf("unexpected Windows bun runtime: %+v", rts[2])
	}

	// Managed <dataDir>/bin/deno.exe takes precedence over ~/.deno/bin/deno.exe without duplicating "deno".
	managedDeno := filepath.Join(winData, "bin", "deno.exe")
	mustTouch(managedDeno)
	rts = findJSRuntimesForOS(winData, "windows", winHome, winEnv, nil, isExecutableForOS)
	if len(rts) != 3 || rts[0].Name != "deno" || rts[0].Path != managedDeno || !rts[0].Managed {
		t.Fatalf("expected managed deno.exe first without duplicate, got %+v", rts)
	}

	// Verify YtdlpArg preserves Windows drive-letter colon intact for yt-dlp split(':', 1).
	winRT := JSRuntime{Name: "deno", Path: `C:\Users\Alice\.wzyrm\bin\deno.exe`, Managed: true}
	if got := winRT.YtdlpArg(); got != `deno:C:\Users\Alice\.wzyrm\bin\deno.exe` {
		t.Fatalf("YtdlpArg() = %q", got)
	}

	// 2. Unix standard locations (~/.deno/bin/deno, ~/.bun/bin/bun)
	unixRoot := t.TempDir()
	unixHome := filepath.Join(unixRoot, "home")
	unixDeno := filepath.Join(unixHome, ".deno", "bin", "deno")
	unixBun := filepath.Join(unixHome, ".bun", "bin", "bun")
	for _, p := range []string{unixDeno, unixBun} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// On Windows NTFS, os.WriteFile(..., 0o755) does not set POSIX execute bits,
	// so evaluate file executability using host OS semantics while exercising the
	// darwin candidate lookup paths.
	unixRTs := findJSRuntimesForOS(filepath.Join(unixRoot, "data"), "darwin", unixHome, nil, nil, func(p, _ string) bool {
		return isExecutableForOS(p, runtime.GOOS)
	})
	if len(unixRTs) != 2 || unixRTs[0].Path != unixDeno || unixRTs[1].Path != unixBun {
		t.Fatalf("unexpected Unix runtimes: %+v", unixRTs)
	}
}
