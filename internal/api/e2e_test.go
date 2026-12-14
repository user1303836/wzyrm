package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func TestEmbeddedPWAAndMediaProcessor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmp := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Media.EnableProcessing = true
	cfg.Media.EnableUnfurl = false
	cfg.Normalize()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)
	mediaProc.Start(ctx)

	unfurlW := unfurl.NewWorker(false, database, storeMgr, bus)
	pluginMgr := plugins.NewManager(cfg.PluginsDir(), bus)
	srv := NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlW, pluginMgr, nil)
	h := srv.Handler()

	// 1. Verify embedded Svelte 5 PWA UI serves cleanly
	idxRec := doReq(h, http.MethodGet, "/", nil, nil)
	if idxRec.Code != http.StatusOK || !strings.Contains(idxRec.Body.String(), "<title>wzyrm</title>") {
		t.Fatalf("expected embedded index.html, got %d: %s", idxRec.Code, idxRec.Body.String())
	}

	manRec := doReq(h, http.MethodGet, "/manifest.webmanifest", nil, nil)
	if manRec.Code != http.StatusOK || !strings.Contains(manRec.Body.String(), `"share_target"`) {
		t.Fatalf("expected PWA manifest with share_target, got %d", manRec.Code)
	}
	for _, path := range []string{"/icon.svg", "/favicon-32.png", "/apple-touch-icon.png"} {
		if !strings.Contains(idxRec.Body.String(), `href="`+path+`"`) {
			t.Errorf("missing icon link to %s", path)
		}
	}
	favicon := doReq(h, http.MethodGet, "/favicon.ico", nil, nil)
	if favicon.Code != http.StatusOK || !bytes.HasPrefix(favicon.Body.Bytes(), []byte{0, 0, 1, 0}) {
		t.Errorf("expected an ICO file at /favicon.ico, got %d %q", favicon.Code, favicon.Header().Get("Content-Type"))
	}
	for path, size := range map[string]int{
		"/favicon-32.png":        32,
		"/apple-touch-icon.png":  180,
		"/icon-192.png":          192,
		"/icon-512.png":          512,
		"/icon-maskable-512.png": 512,
	} {
		icon := doReq(h, http.MethodGet, path, nil, nil)
		if icon.Code != http.StatusOK || icon.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("%s: got %d %q", path, icon.Code, icon.Header().Get("Content-Type"))
		}
		img, err := png.Decode(icon.Body)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if img.Bounds() != image.Rect(0, 0, size, size) {
			t.Errorf("%s: expected %dx%d, got %v", path, size, size, img.Bounds())
		}
	}

	// 2. Verify async pure-Go image thumbnail + dimension extraction
	imgPath := filepath.Join(tmp, "sample.png")
	rgba := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	for y := 0; y < 800; y++ {
		for x := 0; x < 1200; x++ {
			rgba.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
		}
	}
	f, _ := os.Create(imgPath)
	_ = png.Encode(f, rgba)
	f.Close()

	body, _ := json.Marshal(map[string]any{
		"body":        "generated gradient #art",
		"local_paths": []string{imgPath},
	})
	postRec := doReq(h, http.MethodPost, "/api/v1/channels/inspo/items", bytes.NewReader(body), map[string]string{
		"Content-Type": "application/json",
	})
	if postRec.Code != http.StatusCreated {
		t.Fatalf("post image item %d: %s", postRec.Code, postRec.Body.String())
	}
	var item model.Item
	_ = json.Unmarshal(postRec.Body.Bytes(), &item)
	if len(item.Attachments) != 1 {
		t.Fatalf("expected 1 attachment")
	}

	// Wait briefly for async media worker to produce thumbnail & dimensions
	deadline := time.Now().Add(5 * time.Second)
	var ready model.Item
	for time.Now().Before(deadline) {
		getRec := doReq(h, http.MethodGet, "/api/v1/items/"+item.ID, nil, nil)
		_ = json.Unmarshal(getRec.Body.Bytes(), &ready)
		if len(ready.Attachments) == 1 && ready.Attachments[0].ThumbURL != "" && ready.Attachments[0].Width != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(ready.Attachments) != 1 || ready.Attachments[0].ThumbURL == "" || *ready.Attachments[0].Width != 1200 {
		t.Fatalf("expected processed image thumbnail & 1200px width, got %+v", ready.Attachments)
	}

	thumbRec := doReq(h, http.MethodGet, ready.Attachments[0].ThumbURL, nil, nil)
	if thumbRec.Code != http.StatusOK || thumbRec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("expected 200 image/jpeg thumb, got %d (%s)", thumbRec.Code, thumbRec.Header().Get("Content-Type"))
	}

	// 3. If ffmpeg is installed, verify real audio waveform peak extraction
	if mediaProc.HasFFmpeg() {
		wavPath := filepath.Join(tmp, "sine.wav")
		cmd := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-ar", "48000", wavPath)
		if err := cmd.Run(); err == nil {
			ab, _ := json.Marshal(map[string]any{
				"body":        "440hz test tone #dsp",
				"local_paths": []string{wavPath},
			})
			ap := doReq(h, http.MethodPost, "/api/v1/channels/audio/items", bytes.NewReader(ab), map[string]string{
				"Content-Type": "application/json",
			})
			var aitem model.Item
			_ = json.Unmarshal(ap.Body.Bytes(), &aitem)

			ad := time.Now().Add(5 * time.Second)
			var aready model.Item
			for time.Now().Before(ad) {
				gr := doReq(h, http.MethodGet, "/api/v1/items/"+aitem.ID, nil, nil)
				_ = json.Unmarshal(gr.Body.Bytes(), &aready)
				if len(aready.Attachments) == 1 && len(aready.Attachments[0].Waveform) > 0 {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if len(aready.Attachments) != 1 || len(aready.Attachments[0].Waveform) == 0 {
				t.Fatalf("expected non-empty ffmpeg waveform peaks, got %+v", aready.Attachments)
			}
			if aready.Attachments[0].SampleRate == nil || *aready.Attachments[0].SampleRate != 48000 {
				t.Fatalf("expected 48000Hz sample rate, got %v", aready.Attachments[0].SampleRate)
			}
		}
	}
}
