package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/tools"
	"github.com/user1303836/wzyrm/internal/xdl"
)

func buildTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMediaToolsInstallUnifiedCoalescingAndStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}

	s := withoutMediaTools(t)
	// Isolate JS runtime detection to <dataDir>/bin so host node/deno doesn't mask test behavior.
	s.deno = tools.NewDenoInstaller()
	s.deno.SetDetectFunc(func(dataDir string) []tools.JSRuntime {
		p := filepath.Join(dataDir, "bin", tools.DenoBinaryName(runtime.GOOS))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return []tools.JSRuntime{{Name: "deno", Path: p, Managed: true}}
		}
		return nil
	})

	// Mock yt-dlp release
	ytScript := []byte("#!/bin/sh\necho 2026.06.01\n")
	ytSum := sha256.Sum256(ytScript)
	ytAsset := tools.AssetName(runtime.GOOS, runtime.GOARCH)
	var ytDownloads atomic.Int32
	tm := tools.NewManager(s.cfg.DataDir, filepath.Join(s.cfg.DataDir, "missing-ytdlp"))
	tm.SetReleaseBaseURL("https://mock.releases/yt-dlp")
	tm.SetHTTPClient(&http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/SHA2-256SUMS") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(hex.EncodeToString(ytSum[:]) + "  " + ytAsset + "\n")),
				}, nil
			}
			ytDownloads.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(ytScript)),
			}, nil
		}),
	})
	s.SetToolsManager(tm)

	// Mock ffmpeg + ffprobe release
	ffZip := buildTestZip(t, map[string]string{
		"ffmpeg":  "#!/bin/sh\necho 'ffmpeg version test'\n",
		"ffprobe": "#!/bin/sh\necho 'ffprobe version test'\n",
	})
	ffRelease := make(chan struct{})
	ffStarted := make(chan struct{}, 1)
	var ffDownloads atomic.Int32
	s.ffmpeg = tools.NewFFmpegInstaller()
	s.ffmpeg.Archives = []tools.FFmpegArchive{{
		URL:    "https://test.invalid/ffmpeg.zip",
		SHA256: fmt.Sprintf("%x", sha256.Sum256(ffZip)),
	}}
	s.ffmpeg.Client = &http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			ffDownloads.Add(1)
			select {
			case ffStarted <- struct{}{}:
			default:
			}
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-ffRelease:
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(ffZip))}, nil
		}),
	}

	// Mock Deno release
	denoZip := buildTestZip(t, map[string]string{
		"deno": "#!/bin/sh\necho 'deno 2.9.9 (stable)'\n",
	})
	var denoDownloads atomic.Int32
	s.deno.Archive = &tools.DenoArchive{
		URL:    "https://test.invalid/deno.zip",
		SHA256: fmt.Sprintf("%x", sha256.Sum256(denoZip)),
	}
	s.deno.Client = &http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			denoDownloads.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(denoZip))}, nil
		}),
	}

	xdlW := xdl.NewWorker(s.cfg, s.db, s.store, s.bus, s.media)
	xdlW.SetToolsManager(tm)
	s.SetXDownloader(xdlW)
	h := s.Handler()

	// 1. Initial status: nothing ready, nothing installing
	getStatus := func() model.HubStatus {
		t.Helper()
		rec := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/status %d: %s", rec.Code, rec.Body.String())
		}
		var st model.SystemStatus
		if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		return st.Hub
	}
	before := getStatus()
	if before.MediaToolsReady || before.MediaToolsInstalling || before.JSRuntimeEnabled || before.YtdlpEnabled || before.FFmpegEnabled {
		t.Fatalf("unexpected initial status: %+v", before)
	}

	// 2. Non-owner token gets 403
	token := createTokenForTest(t, h, "ordinary", []string{"channels:read", "prefs:write", "channels:write"})
	if rec := doReq(h, http.MethodPost, "/api/v1/tools/media/install", nil, map[string]string{"Authorization": "Bearer " + token}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner token, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Concurrent API install + internal EnsureMediaTools coalesce cleanly
	sub := s.bus.Subscribe(nil, 32)
	defer s.bus.Unsubscribe(sub)

	apiRespCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		apiRespCh <- doReq(h, http.MethodPost, "/api/v1/tools/media/install", bytes.NewBufferString(`{}`), map[string]string{"Content-Type": "application/json"})
	}()

	<-ffStarted
	if mid := getStatus(); !mid.MediaToolsInstalling {
		t.Fatalf("expected media_tools_installing=true while in flight, got %+v", mid)
	}

	var wg sync.WaitGroup
	var bgRes MediaToolsResult
	var bgErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		bgRes, bgErr = s.EnsureMediaTools(t.Context(), EnsureMediaToolsOptions{Actor: "system:xdl"})
	}()

	// Give the second caller a moment to attach to the in-flight job.
	time.Sleep(25 * time.Millisecond)
	close(ffRelease)

	rec := <-apiRespCh
	wg.Wait()

	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/tools/media/install %d: %s", rec.Code, rec.Body.String())
	}
	if bgErr != nil || !bgRes.Ready {
		t.Fatalf("coalesced EnsureMediaTools failed: res=%+v err=%v", bgRes, bgErr)
	}
	if ytDownloads.Load() != 1 || ffDownloads.Load() != 1 || denoDownloads.Load() != 1 {
		t.Fatalf("expected exactly 1 download per tool, got ytdlp=%d ffmpeg=%d deno=%d",
			ytDownloads.Load(), ffDownloads.Load(), denoDownloads.Load())
	}

	after := getStatus()
	if !after.MediaToolsReady || after.MediaToolsInstalling ||
		!after.YtdlpEnabled || !after.YtdlpManaged ||
		!after.FFmpegEnabled || !after.FFmpegManaged ||
		!after.JSRuntimeEnabled || after.JSRuntimeName != "deno" || !after.JSRuntimeManaged {
		t.Fatalf("unexpected final status: %+v", after)
	}

	// Verify status.updated events were emitted (both installing and completed).
	sawInstalling, sawReady := false, false
drain:
	for {
		select {
		case ev := <-sub.C:
			if ev.Type == "status.updated" {
				if st, ok := ev.Payload.(model.SystemStatus); ok {
					if st.Hub.MediaToolsInstalling {
						sawInstalling = true
					}
					if st.Hub.MediaToolsReady && !st.Hub.MediaToolsInstalling {
						sawReady = true
					}
				}
			}
		default:
			break drain
		}
	}
	if !sawInstalling || !sawReady {
		t.Fatalf("expected status.updated installing=%v ready=%v", sawInstalling, sawReady)
	}
}

func TestMediaToolsInstallSkipsDenoWhenSystemJSRuntimePresentAndDownloadAlias(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	s := withoutMediaTools(t)

	// Fake working system Node v22
	nodePath := filepath.Join(s.cfg.DataDir, "sys-node")
	if err := os.WriteFile(nodePath, []byte("#!/bin/sh\necho 'v22.10.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var denoDownloads atomic.Int32
	s.deno = tools.NewDenoInstaller()
	s.deno.SetDetectFunc(func(string) []tools.JSRuntime {
		return []tools.JSRuntime{{Name: "node", Path: nodePath, Managed: false}}
	})
	s.deno.Archive = &tools.DenoArchive{URL: "https://test.invalid/deno.zip", SHA256: strings.Repeat("a", 64)}
	s.deno.Client = &http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			denoDownloads.Add(1)
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: http.NoBody}, nil
		}),
	}

	// Mock yt-dlp & ffmpeg
	ytScript := []byte("#!/bin/sh\necho 2026.06.01\n")
	ytSum := sha256.Sum256(ytScript)
	ytAsset := tools.AssetName(runtime.GOOS, runtime.GOARCH)
	tm := tools.NewManager(s.cfg.DataDir, filepath.Join(s.cfg.DataDir, "missing-ytdlp"))
	tm.SetReleaseBaseURL("https://mock.releases/yt-dlp")
	tm.SetHTTPClient(&http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/SHA2-256SUMS") {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(hex.EncodeToString(ytSum[:]) + "  " + ytAsset + "\n"))}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(ytScript))}, nil
		}),
	})
	s.SetToolsManager(tm)

	ffZip := buildTestZip(t, map[string]string{
		"ffmpeg":  "#!/bin/sh\necho 'ffmpeg version test'\n",
		"ffprobe": "#!/bin/sh\necho 'ffprobe version test'\n",
	})
	s.ffmpeg = tools.NewFFmpegInstaller()
	s.ffmpeg.Archives = []tools.FFmpegArchive{{URL: "https://test.invalid/ffmpeg.zip", SHA256: fmt.Sprintf("%x", sha256.Sum256(ffZip))}}
	s.ffmpeg.Client = &http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(ffZip))}, nil
		}),
	}

	h := s.Handler()
	postRec := doReq(h, http.MethodPost, "/api/v1/channels/general/items",
		bytes.NewBufferString(`{"body":"https://www.youtube.com/watch?v=dQw4w9WgXcQ"}`),
		map[string]string{"Content-Type": "application/json"})
	if postRec.Code != http.StatusCreated {
		t.Fatalf("create item %d: %s", postRec.Code, postRec.Body.String())
	}
	var item model.Item
	_ = json.Unmarshal(postRec.Body.Bytes(), &item)

	rec := doReq(h, http.MethodPost, "/api/v1/tools/media/install",
		bytes.NewBufferString(`{"item_id":"`+item.ID+`"}`),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/tools/media/install %d: %s", rec.Code, rec.Body.String())
	}
	if denoDownloads.Load() != 0 {
		t.Fatalf("expected 0 Deno downloads when Node 22 exists, got %d", denoDownloads.Load())
	}

	stRec := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	var st model.SystemStatus
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if !st.Hub.MediaToolsReady || !st.Hub.JSRuntimeEnabled || st.Hub.JSRuntimeName != "node" || st.Hub.JSRuntimeManaged {
		t.Fatalf("unexpected status with system node: %+v", st.Hub)
	}

	// Verify /api/v1/items/{id}/download-media alias works identically to /retry-media
	dlRec := doReq(h, http.MethodPost, "/api/v1/items/"+item.ID+"/download-media", nil, nil)
	if dlRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/items/{id}/download-media %d: %s", dlRec.Code, dlRec.Body.String())
	}
}

func TestMediaToolsInstallOfflineErrorAndForceUpdate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	s := withoutMediaTools(t)
	s.deno = tools.NewDenoInstaller()
	s.deno.SetDetectFunc(func(dataDir string) []tools.JSRuntime {
		p := filepath.Join(dataDir, "bin", tools.DenoBinaryName(runtime.GOOS))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return []tools.JSRuntime{{Name: "deno", Path: p, Managed: true}}
		}
		return nil
	})
	offlineTransport := apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("offline: %s", req.URL.Host)
	})
	tm := tools.NewManager(s.cfg.DataDir, filepath.Join(s.cfg.DataDir, "missing-ytdlp"))
	tm.SetReleaseBaseURL("https://mock.releases/yt-dlp")
	tm.SetHTTPClient(&http.Client{Transport: offlineTransport})
	s.SetToolsManager(tm)
	s.ffmpeg = tools.NewFFmpegInstaller()
	s.ffmpeg.Archives = []tools.FFmpegArchive{{URL: "https://test.invalid/ffmpeg.zip", SHA256: strings.Repeat("a", 64)}}
	s.ffmpeg.Client = &http.Client{Transport: offlineTransport}
	s.deno.Archive = &tools.DenoArchive{URL: "https://test.invalid/deno.zip", SHA256: strings.Repeat("b", 64)}
	s.deno.Client = &http.Client{Transport: offlineTransport}

	h := s.Handler()
	rec := doReq(h, http.MethodPost, "/api/v1/tools/media/install", bytes.NewBufferString(`{}`), map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 when offline, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	errMsg, _ := resp["error"].(string)
	if resp["ok"] != false || resp["ready"] != false || errMsg == "" || strings.Contains(strings.ToLower(errMsg), "yt-dlp") {
		t.Fatalf("expected calm offline error response, got %+v", resp)
	}

	// Now verify explicit "Update" (POST /api/v1/tools/media/install with {}) refreshes yt-dlp when all tools are already ready.
	binDir := filepath.Join(s.cfg.DataDir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "ffmpeg"), []byte("#!/bin/sh\necho 'ffmpeg version test'\n"), 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "ffprobe"), []byte("#!/bin/sh\necho 'ffprobe version test'\n"), 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "deno"), []byte("#!/bin/sh\necho 'deno 2.9.9'\n"), 0o755)
	_ = os.WriteFile(tm.ManagedPath(), []byte("#!/bin/sh\necho 2026.05.01\n"), 0o755)
	s.media.ReloadFFmpeg(s.cfg)

	newScript := []byte("#!/bin/sh\necho 2026.07.15\n")
	newSum := sha256.Sum256(newScript)
	asset := tools.AssetName(runtime.GOOS, runtime.GOARCH)
	var ytUpdateHits atomic.Int32
	tm.SetHTTPClient(&http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/SHA2-256SUMS") {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(hex.EncodeToString(newSum[:]) + "  " + asset + "\n"))}, nil
			}
			ytUpdateHits.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(newScript))}, nil
		}),
	})

	if !s.MediaToolsReady(t.Context()) {
		t.Fatal("expected MediaToolsReady=true before explicit update")
	}
	updRec := doReq(h, http.MethodPost, "/api/v1/tools/media/install", bytes.NewBufferString(`{}`), map[string]string{"Content-Type": "application/json"})
	if updRec.Code != http.StatusOK || ytUpdateHits.Load() != 1 {
		t.Fatalf("expected explicit update to refresh yt-dlp once: code=%d hits=%d body=%s", updRec.Code, ytUpdateHits.Load(), updRec.Body.String())
	}
	if st := s.ytdlpStatus(t.Context()); st.Version != "2026.07.15" {
		t.Fatalf("expected updated yt-dlp version 2026.07.15, got %+v", st)
	}
}

func TestMediaToolsOldNode18ReportsNotReadyAndInstallsManagedDeno(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	s := withoutMediaTools(t)

	// Pre-install working yt-dlp and ffmpeg/ffprobe, plus an unsupported Node v18 binary.
	binDir := filepath.Join(s.cfg.DataDir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "ffmpeg"), []byte("#!/bin/sh\necho 'ffmpeg version test'\n"), 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "ffprobe"), []byte("#!/bin/sh\necho 'ffprobe version test'\n"), 0o755)
	tm := tools.NewManager(s.cfg.DataDir, filepath.Join(s.cfg.DataDir, "missing-ytdlp"))
	_ = os.WriteFile(tm.ManagedPath(), []byte("#!/bin/sh\necho 2026.06.01\n"), 0o755)
	s.SetToolsManager(tm)
	s.media.ReloadFFmpeg(s.cfg)

	node18 := filepath.Join(s.cfg.DataDir, "node18")
	if err := os.WriteFile(node18, []byte("#!/bin/sh\necho 'v18.19.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	denoZip := buildTestZip(t, map[string]string{
		"deno": "#!/bin/sh\necho 'deno 2.9.9 (stable)'\n",
	})
	var denoDownloads atomic.Int32
	s.deno = tools.NewDenoInstaller()
	s.deno.SetDetectFunc(func(dataDir string) []tools.JSRuntime {
		var rts []tools.JSRuntime
		managed := filepath.Join(dataDir, "bin", tools.DenoBinaryName(runtime.GOOS))
		if st, err := os.Stat(managed); err == nil && !st.IsDir() {
			rts = append(rts, tools.JSRuntime{Name: "deno", Path: managed, Managed: true})
		}
		rts = append(rts, tools.JSRuntime{Name: "node", Path: node18, Managed: false})
		return rts
	})
	s.deno.Archive = &tools.DenoArchive{
		URL:    "https://test.invalid/deno.zip",
		SHA256: fmt.Sprintf("%x", sha256.Sum256(denoZip)),
	}
	s.deno.Client = &http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			denoDownloads.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(denoZip))}, nil
		}),
	}

	// Ensure yt-dlp and ffmpeg are NOT re-downloaded during EnsureMediaTools.
	failTransport := apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected network call to %s", req.URL)
		return nil, nil
	})
	tm.SetHTTPClient(&http.Client{Transport: failTransport})
	s.ffmpeg = tools.NewFFmpegInstaller()
	s.ffmpeg.Client = &http.Client{Transport: failTransport}

	h := s.Handler()
	if s.MediaToolsReady(t.Context()) {
		t.Fatal("expected MediaToolsReady=false when only unsupported Node v18 is present")
	}
	stRec := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	var before model.SystemStatus
	_ = json.Unmarshal(stRec.Body.Bytes(), &before)
	if before.Hub.MediaToolsReady || before.Hub.JSRuntimeEnabled {
		t.Fatalf("expected status to reject Node v18, got %+v", before.Hub)
	}

	res, err := s.EnsureMediaTools(t.Context(), EnsureMediaToolsOptions{Actor: "system:startup"})
	if err != nil || !res.Ready || denoDownloads.Load() != 1 {
		t.Fatalf("EnsureMediaTools with Node v18: res=%+v err=%v denoDownloads=%d", res, err, denoDownloads.Load())
	}

	stRec = doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	var after model.SystemStatus
	_ = json.Unmarshal(stRec.Body.Bytes(), &after)
	if !after.Hub.MediaToolsReady || !after.Hub.JSRuntimeEnabled || after.Hub.JSRuntimeName != "deno" || !after.Hub.JSRuntimeManaged {
		t.Fatalf("expected managed Deno ready after startup ensure, got %+v", after.Hub)
	}
}
