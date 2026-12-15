package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/tools"
)

const installMediaURL = "/api/v1/tools/ffmpeg/install"

func withoutMediaTools(t *testing.T) *Server {
	t.Helper()
	s, _ := newTestServer(t)
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus { return model.TailscaleStatus{} })
	missing := filepath.Join(s.cfg.DataDir, "missing")
	s.tools = tools.NewManager(s.cfg.DataDir, missing)
	s.cfg.Media.FFmpegPath = missing
	s.cfg.Media.FFprobePath = missing
	s.cfg.Media.EnableProcessing = true
	s.media = media.NewProcessor(s.cfg, s.db, s.store, s.bus)
	s.media.Start(t.Context())
	return s
}

func TestFFmpegInstallOwnerOnlyAndFailure(t *testing.T) {
	s := withoutMediaTools(t)
	h := s.Handler()
	s.ffmpeg = &tools.FFmpegInstaller{}
	token := createTokenForTest(t, h, "ordinary", []string{"channels:read", "prefs:write", "channels:write"})
	if rec := doReq(h, "POST", installMediaURL, nil, map[string]string{"Authorization": "Bearer " + token}); rec.Code != 403 {
		t.Fatal(rec.Code, rec.Body)
	}
	if rec := doReq(h, "POST", installMediaURL, nil, nil); rec.Code != 501 {
		t.Fatal(rec.Code, rec.Body)
	}
	s.ffmpeg = tools.NewFFmpegInstaller()
	s.ffmpeg.Archives = []tools.FFmpegArchive{{URL: "https://test.invalid/tools.zip"}}
	s.ffmpeg.Client = &http.Client{Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})}
	if rec := doReq(h, "POST", installMediaURL, nil, nil); rec.Code != 502 {
		t.Fatal(rec.Code, rec.Body)
	}
	if paths, installing := s.ffmpegStatus(); installing || paths.Available() || paths.Managed {
		t.Fatalf("failed installation changed status: %+v, %v", paths, installing)
	}
}

func TestFFmpegInstallActivatesAndBackfillsPreviews(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	s := withoutMediaTools(t)
	h := s.Handler()
	ctx := t.Context()
	var zipData bytes.Buffer
	zw := zip.NewWriter(&zipData)
	for name, script := range map[string]string{
		"ffprobe": `#!/bin/sh
if [ "$1" = "-version" ]; then echo 'ffprobe version test'; exit; fi
echo '{"format":{"duration":"2"},"streams":[{"codec_type":"audio","codec_name":"pcm_s16le","sample_rate":"44100","channels":2,"bits_per_sample":16},{"codec_type":"video","codec_name":"h264","width":64,"height":32}]}'
`,
		"ffmpeg": `#!/bin/sh
if [ "$1" = "-version" ]; then echo 'ffmpeg version test'; exit; fi
for target do :; done
if [ "$target" = "-" ]; then printf '%0512d' 1; else printf 'generated' > "$target"; fi
`,
	} {
		f, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(f, script); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	var downloads atomic.Int32
	release := make(chan struct{}, 1)
	defer close(release)
	s.ffmpeg.Archives = []tools.FFmpegArchive{{URL: "https://test.invalid/pair.zip", SHA256: fmt.Sprintf("%x", sha256.Sum256(zipData.Bytes()))}}
	s.ffmpeg.Client = &http.Client{Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		downloads.Add(1)
		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-release:
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(zipData.Bytes()))}, nil
	})}
	ch, err := s.db.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	file := func(name string) string {
		path := filepath.Join(s.cfg.DataDir, name)
		if err := os.WriteFile(path, []byte("existing"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	poster := file("poster.jpg")
	original := file("tone.wav")
	audio := db.CreateAttachmentInput{Kind: "audio", StorageMode: "linked", LinkedPath: original, Filename: "tone.wav"}
	video := db.CreateAttachmentInput{Kind: "video", StorageMode: "linked", LinkedPath: file("film.mp4"), Filename: "film.mp4"}
	partial := video
	partial.Filename, partial.ThumbPath = "partial.mp4", poster
	item, _, err := s.db.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{audio, video, partial, audio, audio},
	})
	if err != nil {
		t.Fatal(err)
	}
	complete := item.Attachments[3].ID
	duration, channels, sampleRate := int64(2000), 2, 44100
	_, err = s.db.UpdateAttachmentMediaDetails(ctx, complete, db.MediaMetaUpdate{
		Waveform: []float32{0.1, 0.9}, DurationMs: &duration, SampleRate: &sampleRate, AudioChannels: &channels,
		Metadata: map[string]any{"audio_codec": "MP3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	incomplete := item.Attachments[4].ID
	_, err = s.db.UpdateAttachmentMediaDetails(ctx, incomplete, db.MediaMetaUpdate{
		Waveform: []float32{0.5, 0.8}, Metadata: map[string]any{"bpm": 123, "key": "C"},
	})
	if err != nil {
		t.Fatal(err)
	}
	status := func() model.HubStatus {
		rec := doReq(h, "GET", "/api/v1/status", nil, nil)
		var st model.SystemStatus
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &st) != nil {
			t.Fatal(rec.Code, rec.Body)
		}
		return st.Hub
	}
	slice := "/api/v1/attachments/" + item.Attachments[0].ID + "/slice?start_ms=0&end_ms=500"
	if rec := doReq(h, "GET", slice, nil, nil); rec.Code != 503 || status().FFmpegEnabled {
		t.Fatal(rec.Code, rec.Body)
	}
	sub := s.bus.Subscribe(nil, 16)
	defer s.bus.Unsubscribe(sub)
	next := func() model.Event {
		t.Helper()
		select {
		case ev := <-sub.C:
			return ev
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for media event")
			return model.Event{}
		}
	}
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() { response <- doReq(h, "POST", installMediaURL, nil, nil) }()
	if ev := next(); ev.Type != "status.updated" || !status().FFmpegInstalling {
		t.Fatal("no installing status", ev)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.installFFmpeg(cancelled, "second"); err != context.Canceled {
		t.Fatal(err)
	}
	release <- struct{}{}
	select {
	case rec := <-response:
		if rec.Code != 200 || !s.media.HasFFmpeg() || downloads.Load() != 1 {
			t.Fatal(rec.Code, rec.Body, downloads.Load())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("installation did not finish")
	}
	if ev := next(); ev.Type != "status.updated" || !ev.Payload.(model.SystemStatus).Hub.FFmpegEnabled {
		t.Fatal("no completion status", ev)
	}
	st := status()
	if !st.FFmpegEnabled || !st.FFmpegManaged || st.FFmpegInstalling ||
		st.FFmpegPath != filepath.Join(s.cfg.DataDir, "bin", "ffmpeg") || st.FFprobePath != filepath.Join(s.cfg.DataDir, "bin", "ffprobe") {
		t.Fatalf("incorrect status: %+v", st)
	}
	if rec := doReq(h, "GET", slice, nil, nil); rec.Code != 200 || rec.Body.String() != "generated" {
		t.Fatal("export after install", rec.Code, rec.Body)
	}
	ready := make(map[string]bool)
	for range 4 {
		ev := next()
		if ev.Type != "attachment.ready" || ev.ItemID != item.ID || ev.Seq == 0 {
			t.Fatalf("unexpected event: %+v", ev)
		}
		ready[ev.Payload.(map[string]any)["attachment_id"].(string)] = true
	}
	if len(ready) != 4 || ready[complete] {
		t.Fatalf("unexpected backfill set: %v", ready)
	}
	for id := range ready {
		a, err := s.db.GetAttachment(ctx, id)
		if err != nil || a.DurationMs == nil || *a.DurationMs != 2000 || a.SampleRate == nil || *a.SampleRate != 44100 {
			t.Fatalf("missing metadata: %+v, %v", a, err)
		}
		if id == incomplete && (len(a.Waveform) != 2 || a.Waveform[0] != 0.5 || a.Metadata["bpm"] != float64(123) || a.Metadata["key"] != "C") {
			t.Fatalf("replaced existing waveform or metadata: %+v", a)
		}
		if a.Kind == "audio" && ((id != incomplete && len(a.Waveform) != 120) || a.AudioChannels == nil || *a.AudioChannels != 2 || a.BitDepth == nil || *a.BitDepth != 16) {
			t.Fatalf("missing audio details: %+v", a)
		}
		if a.Kind == "video" && (a.ThumbURL == "" || a.SpriteURL == "" || a.SpriteFrames == nil || *a.SpriteFrames != media.SpriteFrameCount) {
			t.Fatalf("missing video details: %+v", a)
		}
		if a.Filename == "partial.mp4" && a.ThumbPath != poster {
			t.Fatal("replaced an existing poster")
		}
	}
}
