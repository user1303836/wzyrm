package tools

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/media"
)

const DenoPinnedVersion = "v2.9.9"

// JSRuntime describes a detected JavaScript runtime usable by yt-dlp's EJS solver.
type JSRuntime struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Managed bool   `json:"managed"`
}

func (r JSRuntime) Available() bool {
	return r.Name != "" && r.Path != ""
}

// YtdlpArg formats this runtime for yt-dlp's --js-runtimes RUNTIME[:PATH] option.
// yt-dlp parses each --js-runtimes value with split(':', 1) and delim=None, so Windows
// drive-letter colons (e.g. deno:C:\Users\...\deno.exe) remain intact when passed directly
// as an exec.Command argument.
func (r JSRuntime) YtdlpArg() string {
	return r.Name + ":" + filepath.Clean(r.Path)
}

type DenoArchive struct {
	URL    string
	SHA256 string
}

type probeCacheEntry struct {
	mtime int64
	size  int64
	ok    bool
}

type DenoInstaller struct {
	Archive      *DenoArchive
	Client       *http.Client
	goos         string
	versionProbe func(ctx context.Context, binPath string) bool
	runtimeProbe func(ctx context.Context, rt JSRuntime) bool
	detectFn     func(dataDir string) []JSRuntime

	mu          sync.Mutex
	installing  bool
	installDone chan struct{}
	installErr  error
	lastError   string
	probeCache  map[string]probeCacheEntry
}

var (
	ErrUnsupportedDeno  = errors.New("no managed JavaScript runtime for this platform")
	ErrIncompatibleDeno = errors.New("downloaded JavaScript runtime did not run")
)

func NewDenoInstaller() *DenoInstaller {
	return &DenoInstaller{
		Archive: denoArchive(runtime.GOOS, runtime.GOARCH),
		Client: &http.Client{
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "https" || len(via) >= 10 {
					return errors.New("invalid deno download redirect")
				}
				return nil
			},
		},
		goos:         runtime.GOOS,
		versionProbe: defaultProbeDeno,
		runtimeProbe: defaultProbeJSRuntime,
		detectFn:     FindJSRuntimes,
	}
}

// Pin official Deno v2.9.9 release ZIPs so a replaced build or checksum cannot change what we run.
func denoArchive(goos, arch string) *DenoArchive {
	const base = "https://github.com/denoland/deno/releases/download/" + DenoPinnedVersion + "/"
	switch goos + "/" + arch {
	case "darwin/arm64":
		return &DenoArchive{
			URL:    base + "deno-aarch64-apple-darwin.zip",
			SHA256: "09a92f9c78ae8f6215631156dd5585f038aa81f9e20d185d6f8a7dcfe925e17f",
		}
	case "darwin/amd64":
		return &DenoArchive{
			URL:    base + "deno-x86_64-apple-darwin.zip",
			SHA256: "a9b39ef1fb1839eb3a5c37573f3967ce43be4ea0cc0592cacec7a924b2f9e6cb",
		}
	case "linux/amd64":
		return &DenoArchive{
			URL:    base + "deno-x86_64-unknown-linux-gnu.zip",
			SHA256: "96d071a7efe3104f3aab665ea4cfd7be8268a9b0e1ecdb4648b0108da91dd909",
		}
	case "linux/arm64":
		return &DenoArchive{
			URL:    base + "deno-aarch64-unknown-linux-gnu.zip",
			SHA256: "038787cef2029b4c8260abfea17bbfd7b7af2d62e023d4d629d0006848c36df1",
		}
	case "windows/amd64":
		return &DenoArchive{
			URL:    base + "deno-x86_64-pc-windows-msvc.zip",
			SHA256: "efdeb5d780faba02b4af2dddaaae6b360c188f97f0e43774df56e0240b7aeade",
		}
	}
	return nil
}

func DenoBinaryName(goos string) string {
	if goos == "windows" {
		return "deno.exe"
	}
	return "deno"
}

func (i *DenoInstaller) effectiveGOOS() string {
	if i != nil && i.goos != "" {
		return i.goos
	}
	return runtime.GOOS
}

func (i *DenoInstaller) ManagedPath(dataDir string) string {
	return filepath.Join(dataDir, "bin", DenoBinaryName(i.effectiveGOOS()))
}

func (i *DenoInstaller) Installing() bool {
	if i == nil {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.installing
}

// SetDetectFunc overrides JS runtime discovery (primarily for hermetic tests).
func (i *DenoInstaller) SetDetectFunc(fn func(dataDir string) []JSRuntime) {
	if i != nil {
		i.mu.Lock()
		i.detectFn = fn
		i.mu.Unlock()
	}
}

// SetRuntimeProbe overrides runtime execution checks (primarily for hermetic tests).
func (i *DenoInstaller) SetRuntimeProbe(fn func(ctx context.Context, rt JSRuntime) bool) {
	if i != nil {
		i.mu.Lock()
		i.runtimeProbe = fn
		i.mu.Unlock()
	}
}

// SetVersionProbe overrides freshly downloaded Deno verification (primarily for hermetic tests).
func (i *DenoInstaller) SetVersionProbe(fn func(ctx context.Context, binPath string) bool) {
	if i != nil {
		i.mu.Lock()
		i.versionProbe = fn
		i.mu.Unlock()
	}
}

// Detect returns the highest-priority JS runtime found by this installer's detector.
func (i *DenoInstaller) Detect(dataDir string) JSRuntime {
	detect := FindJSRuntimes
	if i != nil {
		i.mu.Lock()
		if i.detectFn != nil {
			detect = i.detectFn
		}
		i.mu.Unlock()
	}
	runtimes := detect(dataDir)
	if len(runtimes) == 0 {
		return JSRuntime{}
	}
	return runtimes[0]
}

// FindJSRuntimes detects available JavaScript runtimes in priority order (deno, node, bun, quickjs),
// checking managed <dataDir>/bin first, then PATH, then standard OS installation locations.
// Each runtime name appears at most once so yt-dlp's runtime map keeps the highest-priority path.
func FindJSRuntimes(dataDir string) []JSRuntime {
	home, _ := os.UserHomeDir()
	return findJSRuntimesForOS(dataDir, runtime.GOOS, home, os.Getenv, func(name string) string {
		return media.FindBinary("", name)
	}, isExecutableForOS)
}

// DetectJSRuntime returns the highest-priority detected JS runtime, or a zero JSRuntime if none is found.
func DetectJSRuntime(dataDir string) JSRuntime {
	runtimes := FindJSRuntimes(dataDir)
	if len(runtimes) == 0 {
		return JSRuntime{}
	}
	return runtimes[0]
}

func findJSRuntimesForOS(
	dataDir, goos, home string,
	getenv func(string) string,
	lookPath func(string) string,
	isExec func(path, goos string) bool,
) []JSRuntime {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if lookPath == nil {
		lookPath = func(string) string { return "" }
	}
	if isExec == nil {
		isExec = isExecutableForOS
	}
	joinPath := filepath.Join
	exeName := func(base string) string {
		if goos == "windows" {
			return base + ".exe"
		}
		return base
	}
	userHome := strings.TrimSpace(home)
	if userHome == "" && goos == "windows" {
		userHome = strings.TrimSpace(getenv("USERPROFILE"))
	}

	var found []JSRuntime
	addFirst := func(runtimeName string, managedPath string, lookNames []string, extraPaths []string) {
		if managedPath != "" && isExec(managedPath, goos) {
			found = append(found, JSRuntime{Name: runtimeName, Path: managedPath, Managed: true})
			return
		}
		for _, bin := range lookNames {
			if p := strings.TrimSpace(lookPath(bin)); p != "" {
				found = append(found, JSRuntime{Name: runtimeName, Path: p, Managed: false})
				return
			}
		}
		for _, cand := range extraPaths {
			if cand != "" && isExec(cand, goos) {
				found = append(found, JSRuntime{Name: runtimeName, Path: cand, Managed: false})
				return
			}
		}
	}

	var managedDeno string
	if strings.TrimSpace(dataDir) != "" {
		managedDeno = joinPath(dataDir, "bin", exeName("deno"))
	}

	var denoExtras, nodeExtras, bunExtras []string
	if goos == "windows" {
		if userHome != "" {
			denoExtras = append(denoExtras, joinPath(userHome, ".deno", "bin", "deno.exe"))
			bunExtras = append(bunExtras, joinPath(userHome, ".bun", "bin", "bun.exe"))
			nodeExtras = append(nodeExtras, joinPath(userHome, "scoop", "shims", "node.exe"))
		}
		if up := strings.TrimSpace(getenv("USERPROFILE")); up != "" && up != userHome {
			denoExtras = append(denoExtras, joinPath(up, ".deno", "bin", "deno.exe"))
			bunExtras = append(bunExtras, joinPath(up, ".bun", "bin", "bun.exe"))
		}
		if localAppData := strings.TrimSpace(getenv("LOCALAPPDATA")); localAppData != "" {
			denoExtras = append(denoExtras, joinPath(localAppData, "deno", "bin", "deno.exe"))
			nodeExtras = append(nodeExtras, joinPath(localAppData, "Programs", "nodejs", "node.exe"))
		}
		if pf := strings.TrimSpace(getenv("ProgramFiles")); pf != "" {
			nodeExtras = append(nodeExtras, joinPath(pf, "nodejs", "node.exe"))
		}
		if pf86 := strings.TrimSpace(getenv("ProgramFiles(x86)")); pf86 != "" {
			nodeExtras = append(nodeExtras, joinPath(pf86, "nodejs", "node.exe"))
		}
	} else {
		if userHome != "" {
			denoExtras = append(denoExtras, joinPath(userHome, ".deno", "bin", "deno"))
			bunExtras = append(bunExtras, joinPath(userHome, ".bun", "bin", "bun"))
			nodeExtras = append(nodeExtras,
				joinPath(userHome, ".volta", "bin", "node"),
				joinPath(userHome, ".fnm", "current", "bin", "node"),
			)
		}
	}

	addFirst("deno", managedDeno, []string{"deno"}, denoExtras)
	addFirst("node", "", []string{"node"}, nodeExtras)
	addFirst("bun", "", []string{"bun"}, bunExtras)
	addFirst("quickjs", "", []string{"qjs", "quickjs"}, nil)

	return found
}

func isExecutableForOS(p, goos string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if goos == "windows" {
		return true
	}
	return st.Mode()&0o111 != 0
}

// DetectWorking returns the highest-priority working JS runtime (probed and cached by path,
// mtime, and size), filtering out broken shims or unsupported older versions (e.g. Node < 20,
// Deno < 2).
func (i *DenoInstaller) DetectWorking(ctx context.Context, dataDir string) JSRuntime {
	if i == nil {
		return JSRuntime{}
	}
	i.mu.Lock()
	detect := i.detectFn
	i.mu.Unlock()
	if detect == nil {
		detect = FindJSRuntimes
	}
	for _, rt := range detect(dataDir) {
		if i.isRuntimeWorking(ctx, rt) {
			return rt
		}
	}
	return JSRuntime{}
}

// Ensure returns an existing working JS runtime if one is detected, or installs managed Deno
// into <dataDir>/bin/ if no working JS runtime exists.
func (i *DenoInstaller) Ensure(ctx context.Context, dataDir string) (JSRuntime, error) {
	if i == nil {
		return JSRuntime{}, ErrUnsupportedDeno
	}
	if rt := i.DetectWorking(ctx, dataDir); rt.Available() {
		return rt, nil
	}
	if err := i.Install(ctx, dataDir); err != nil {
		return JSRuntime{}, err
	}
	return JSRuntime{
		Name:    "deno",
		Path:    i.ManagedPath(dataDir),
		Managed: true,
	}, nil
}

func (i *DenoInstaller) isRuntimeWorking(ctx context.Context, rt JSRuntime) bool {
	info, err := os.Stat(rt.Path)
	if err != nil || info.IsDir() {
		return false
	}
	mtime := info.ModTime().UnixNano()
	size := info.Size()

	i.mu.Lock()
	if entry, ok := i.probeCache[rt.Path]; ok && entry.mtime == mtime && entry.size == size {
		i.mu.Unlock()
		return entry.ok
	}
	i.mu.Unlock()

	i.mu.Lock()
	probe := i.runtimeProbe
	i.mu.Unlock()
	if probe == nil {
		probe = defaultProbeJSRuntime
	}
	ok := probe(ctx, rt)
	if ctx.Err() == nil {
		i.mu.Lock()
		if i.probeCache == nil {
			i.probeCache = make(map[string]probeCacheEntry)
		}
		i.probeCache[rt.Path] = probeCacheEntry{mtime: mtime, size: size, ok: ok}
		i.mu.Unlock()
	}
	return ok
}

// Install downloads, verifies (SHA-256 + --version execution), and atomically installs managed Deno.
// Concurrent callers coalesce onto the in-flight installation.
func (i *DenoInstaller) Install(ctx context.Context, dataDir string) error {
	if i == nil || i.Archive == nil {
		return ErrUnsupportedDeno
	}
	i.mu.Lock()
	if i.installing {
		done := i.installDone
		i.mu.Unlock()
		select {
		case <-done:
			i.mu.Lock()
			err := i.installErr
			i.mu.Unlock()
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	i.installing = true
	i.lastError = ""
	done := make(chan struct{})
	i.installDone = done
	i.mu.Unlock()

	err := i.doInstall(ctx, dataDir)

	i.mu.Lock()
	i.installing = false
	i.installErr = err
	if err != nil {
		i.lastError = err.Error()
	} else {
		i.lastError = ""
		delete(i.probeCache, i.ManagedPath(dataDir))
	}
	close(done)
	i.mu.Unlock()

	return err
}

func (i *DenoInstaller) doInstall(ctx context.Context, dataDir string) error {
	if i.Archive == nil || strings.TrimSpace(i.Archive.URL) == "" {
		return ErrUnsupportedDeno
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	bin := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(bin, ".deno-install-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	binName := DenoBinaryName(i.effectiveGOOS())
	if err := i.downloadAndExtract(ctx, stage, binName); err != nil {
		return err
	}

	stagedBin := filepath.Join(stage, binName)
	if i.effectiveGOOS() == "darwin" {
		_ = exec.CommandContext(ctx, "xattr", "-d", "com.apple.quarantine", stagedBin).Run()
	}

	i.mu.Lock()
	probe := i.versionProbe
	i.mu.Unlock()
	if probe == nil {
		probe = defaultProbeDeno
	}
	if !probe(ctx, stagedBin) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %s", ErrIncompatibleDeno, binName)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	destPath := filepath.Join(bin, binName)
	return os.Rename(stagedBin, destPath)
}

func (i *DenoInstaller) downloadAndExtract(ctx context.Context, stage, binName string) error {
	client := i.Client
	if client == nil {
		client = NewDenoInstaller().Client
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, i.Archive.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "wzyrm (+https://github.com/user1303836/wzyrm)")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download deno: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBinaryBytes {
		return errors.New("deno archive exceeds size limit")
	}

	f, err := os.CreateTemp(stage, "*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()

	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, digest), io.LimitReader(resp.Body, maxBinaryBytes+1))
	if err != nil {
		return err
	}
	if n == 0 || n > maxBinaryBytes || !isHexDigest(strings.ToLower(i.Archive.SHA256)) || !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), i.Archive.SHA256) {
		return errors.New("deno archive failed SHA-256 verification")
	}

	r, err := zip.NewReader(f, n)
	if err != nil {
		return err
	}
	extracted := false
	for _, entry := range r.File {
		if entry.Name != binName {
			continue
		}
		if err := extractExecutable(entry, filepath.Join(stage, binName)); err != nil {
			return err
		}
		extracted = true
	}
	if !extracted {
		return fmt.Errorf("deno binary %q not found in archive", binName)
	}
	return ctx.Err()
}

func defaultProbeDeno(ctx context.Context, binPath string) bool {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(pctx, binPath, "--version").Output()
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(out))), "deno ")
}

func defaultProbeJSRuntime(ctx context.Context, rt JSRuntime) bool {
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args := []string{"--version"}
	if rt.Name == "quickjs" {
		args = []string{"-e", "1"}
	}
	out, err := exec.CommandContext(pctx, rt.Path, args...).Output()
	if err != nil {
		return false
	}
	return jsRuntimeVersionSupported(rt.Name, string(out))
}

func jsRuntimeVersionSupported(name, versionOut string) bool {
	if name == "quickjs" {
		return true
	}
	major, ok := parseFirstMajorVersion(versionOut)
	if !ok {
		return true
	}
	switch name {
	case "deno":
		return major >= 2
	case "node":
		return major >= 20
	case "bun":
		return major >= 1
	default:
		return true
	}
}

func parseFirstMajorVersion(s string) (int, bool) {
	for _, tok := range strings.Fields(s) {
		tok = strings.TrimPrefix(strings.TrimPrefix(tok, "v"), "V")
		dot := strings.IndexByte(tok, '.')
		if dot <= 0 {
			continue
		}
		head := tok[:dot]
		n := 0
		valid := true
		for i := 0; i < len(head); i++ {
			if head[i] < '0' || head[i] > '9' {
				valid = false
				break
			}
			n = n*10 + int(head[i]-'0')
		}
		if valid {
			return n, true
		}
	}
	return 0, false
}
