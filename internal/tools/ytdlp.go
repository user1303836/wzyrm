package tools

import (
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

const (
	defaultReleaseBaseURL = "https://github.com/yt-dlp/yt-dlp/releases/latest/download"
	maxBinaryBytes        = 256 * 1024 * 1024
)

type ToolStatus struct {
	Installed  bool   `json:"installed"`
	Managed    bool   `json:"managed"`
	Installing bool   `json:"installing"`
	Path       string `json:"path"`
	Version    string `json:"version"`
	LastError  string `json:"last_error,omitempty"`
}

type Manager struct {
	binDir         string
	configuredPath string
	releaseBaseURL string
	goos           string
	goarch         string
	client         *http.Client
	versionProbe   func(ctx context.Context, binPath string) string

	mu            sync.Mutex
	installing    bool
	installDone   chan struct{}
	installResult ToolStatus
	installErr    error
	lastError     string

	verPath  string
	verMtime int64
	verSize  int64
	verValue string
}

func NewManager(dataDir, configuredYtdlpPath string) *Manager {
	m := &Manager{
		binDir:         filepath.Join(dataDir, "bin"),
		configuredPath: strings.TrimSpace(configuredYtdlpPath),
		releaseBaseURL: defaultReleaseBaseURL,
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		client: &http.Client{
			Timeout: 5 * time.Minute,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.Scheme != "https" || len(via) >= 10 {
					return errors.New("invalid yt-dlp redirect")
				}
				return nil
			},
		},
	}
	m.versionProbe = defaultProbeVersion
	return m
}

func (m *Manager) SetHTTPClient(c *http.Client) {
	if c != nil {
		m.client = c
	}
}

func (m *Manager) SetReleaseBaseURL(u string) {
	m.releaseBaseURL = strings.TrimRight(u, "/")
}

func AssetName(goos, goarch string) string {
	switch goos {
	case "darwin":
		return "yt-dlp_macos"
	case "windows":
		switch goarch {
		case "arm64":
			return "yt-dlp_arm64.exe"
		case "386":
			return "yt-dlp_x86.exe"
		default:
			return "yt-dlp.exe"
		}
	case "linux":
		switch goarch {
		case "arm64":
			return "yt-dlp_linux_aarch64"
		case "amd64":
			return "yt-dlp_linux"
		default:
			return "yt-dlp"
		}
	default:
		return "yt-dlp"
	}
}

func BinaryName(goos string) string {
	if goos == "windows" {
		return "yt-dlp.exe"
	}
	return "yt-dlp"
}

func (m *Manager) ManagedPath() string {
	return filepath.Join(m.binDir, BinaryName(m.goos))
}

// Resolve locates yt-dlp in priority order: explicit config, managed <data_dir>/bin/yt-dlp, then system PATH/Homebrew.
func (m *Manager) Resolve() (path string, managed bool) {
	if m == nil {
		return "", false
	}
	if m.configuredPath != "" {
		if isExecutableFile(m.configuredPath) {
			return m.configuredPath, false
		}
		if !strings.ContainsAny(m.configuredPath, "/\\") {
			if p, err := exec.LookPath(m.configuredPath); err == nil && p != "" {
				return p, false
			}
		}
	}
	mp := m.ManagedPath()
	if isExecutableFile(mp) {
		return mp, true
	}
	if m.configuredPath != "" {
		return "", false
	}
	if sys := media.FindBinary("", "yt-dlp"); sys != "" {
		return sys, false
	}
	return "", false
}

func (m *Manager) Status(ctx context.Context) ToolStatus {
	if m == nil {
		return ToolStatus{}
	}
	binPath, managed := m.Resolve()

	m.mu.Lock()
	installing := m.installing
	lastErr := m.lastError
	m.mu.Unlock()

	st := ToolStatus{
		Installed:  binPath != "",
		Managed:    managed,
		Installing: installing,
		Path:       binPath,
		LastError:  lastErr,
	}
	if binPath != "" {
		st.Version = m.cachedVersion(ctx, binPath)
	}
	return st
}

func (m *Manager) cachedVersion(ctx context.Context, binPath string) string {
	info, err := os.Stat(binPath)
	if err != nil {
		return ""
	}
	mtime := info.ModTime().UnixNano()
	size := info.Size()

	m.mu.Lock()
	if m.verPath == binPath && m.verMtime == mtime && m.verSize == size && m.verValue != "" {
		v := m.verValue
		m.mu.Unlock()
		return v
	}
	m.mu.Unlock()

	v := m.versionProbe(ctx, binPath)
	if v != "" {
		m.mu.Lock()
		m.verPath = binPath
		m.verMtime = mtime
		m.verSize = size
		m.verValue = v
		m.mu.Unlock()
	}
	return v
}

func (m *Manager) InstallOrUpdate(ctx context.Context) (ToolStatus, error) {
	m.mu.Lock()
	if m.installing {
		done := m.installDone
		m.mu.Unlock()
		select {
		case <-done:
			m.mu.Lock()
			res, err := m.installResult, m.installErr
			m.mu.Unlock()
			return res, err
		case <-ctx.Done():
			return m.Status(context.Background()), ctx.Err()
		}
	}
	m.installing = true
	m.lastError = ""
	done := make(chan struct{})
	m.installDone = done
	m.mu.Unlock()

	res, err := m.doInstall(ctx)

	m.mu.Lock()
	m.installing = false
	m.installResult = res
	m.installErr = err
	if err != nil {
		m.lastError = err.Error()
	} else {
		m.lastError = ""
		m.verPath = ""
	}
	close(done)
	m.mu.Unlock()

	return res, err
}

func (m *Manager) doInstall(ctx context.Context) (ToolStatus, error) {
	asset := AssetName(m.goos, m.goarch)
	sumsURL := m.releaseBaseURL + "/SHA2-256SUMS"
	assetURL := m.releaseBaseURL + "/" + asset

	expectedHash, err := m.fetchExpectedSHA256(ctx, sumsURL, asset)
	if err != nil {
		return m.Status(ctx), err
	}

	if err := os.MkdirAll(m.binDir, 0o755); err != nil {
		return m.Status(ctx), fmt.Errorf("create bin dir: %w", err)
	}

	pattern := ".yt-dlp-dl-*"
	if m.goos == "windows" {
		pattern += ".exe"
	}
	tmpFile, err := os.CreateTemp(m.binDir, pattern)
	if err != nil {
		return m.Status(ctx), fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		tmpFile.Close()
		return m.Status(ctx), err
	}
	req.Header.Set("User-Agent", "wzyrm/0.1 (+https://github.com/user1303836/wzyrm)")

	resp, err := m.client.Do(req)
	if err != nil {
		tmpFile.Close()
		return m.Status(ctx), fmt.Errorf("download %s: %w", asset, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		tmpFile.Close()
		return m.Status(ctx), fmt.Errorf("download %s: HTTP %d", asset, resp.StatusCode)
	}

	hasher := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tmpFile, hasher), io.LimitReader(resp.Body, maxBinaryBytes+1))
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return m.Status(ctx), fmt.Errorf("write %s: %w", asset, copyErr)
	}
	if closeErr != nil {
		return m.Status(ctx), closeErr
	}
	if written <= 0 {
		return m.Status(ctx), fmt.Errorf("downloaded empty binary for %s", asset)
	}
	if written > maxBinaryBytes {
		return m.Status(ctx), fmt.Errorf("%s exceeds max allowed size", asset)
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHash, expectedHash) {
		return m.Status(ctx), fmt.Errorf("sha256 verification failed for %s: expected %s, got %s", asset, expectedHash, actualHash)
	}

	if err := os.Chmod(tmpPath, 0o755); err != nil {
		return m.Status(ctx), fmt.Errorf("chmod %s: %w", asset, err)
	}

	if m.goos == "darwin" {
		_ = exec.CommandContext(ctx, "xattr", "-d", "com.apple.quarantine", tmpPath).Run()
	}

	version := strings.TrimSpace(m.versionProbe(ctx, tmpPath))
	if err := ctx.Err(); err != nil {
		return m.Status(ctx), err
	}
	if version == "" {
		return m.Status(ctx), errors.New("the downloaded yt-dlp could not run on this computer")
	}
	destPath := m.ManagedPath()
	if err := os.Rename(tmpPath, destPath); err != nil {
		return m.Status(ctx), fmt.Errorf("install binary: %w", err)
	}
	cleanup = false
	if info, err := os.Stat(destPath); err == nil {
		m.mu.Lock()
		m.verPath = destPath
		m.verMtime = info.ModTime().UnixNano()
		m.verSize = info.Size()
		m.verValue = version
		m.mu.Unlock()
	}

	return ToolStatus{
		Installed:  true,
		Managed:    true,
		Installing: false,
		Path:       destPath,
		Version:    version,
	}, nil
}

func (m *Manager) fetchExpectedSHA256(ctx context.Context, sumsURL, asset string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "wzyrm/0.1 (+https://github.com/user1303836/wzyrm)")

	resp, err := m.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch SHA2-256SUMS: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch SHA2-256SUMS: HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return "", err
	}
	return ParseSHA256Sums(raw, asset)
}

func ParseSHA256Sums(raw []byte, asset string) (string, error) {
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(fields[0])
		if len(digest) != 64 || !isHexDigest(digest) {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name == asset {
			return digest, nil
		}
	}
	return "", fmt.Errorf("asset %q not found in SHA2-256SUMS", asset)
}

func defaultProbeVersion(ctx context.Context, binPath string) string {
	// PyInstaller standalone binaries (e.g. yt-dlp_macos) can take a few seconds on first unpack.
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(pctx, binPath, "--version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func isExecutableFile(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return st.Mode()&0o111 != 0
}

func isHexDigest(s string) bool {
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return len(s) == 64
}
