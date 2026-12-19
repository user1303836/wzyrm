package xdl

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/tools"
)

func TestBuildYtdlpArgsForYouTube(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	proc := media.NewProcessor(cfg, database, storeMgr, events.NewBus())
	w := NewWorker(cfg, database, storeMgr, events.NewBus(), proc)

	link := MediaLink{
		Platform:     "youtube",
		ItemID:       "dQw4w9WgXcQ",
		CanonicalURL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	}
	args := w.buildYtdlpArgs(link, "/tmp/out", 500*1024*1024)
	joined := strings.Join(args, " ")

	for _, want := range []string{
		"--write-info-json",
		"--max-filesize 500M",
		"--remote-components ejs:github",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("buildYtdlpArgs missing %q in %v", want, args)
		}
	}
	// Subtitles must run in a separate best-effort pass so YouTube timedtext HTTP 429s never abort video downloads.
	for _, forbidden := range []string{"--write-subs", "--write-auto-subs", "--sub-langs"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("buildYtdlpArgs must not pass %q on primary video download: %v", forbidden, args)
		}
	}
	if proc.HasFFmpeg() {
		if !strings.Contains(joined, "vcodec^=avc1") || !strings.Contains(joined, "--merge-output-format mp4") {
			t.Fatalf("expected H.264/MP4 <=1080p format selector when ffmpeg present, got %v", args)
		}
	}
	if len(findJSRuntimes()) > 0 && !strings.Contains(joined, "--js-runtimes") {
		t.Fatalf("expected --js-runtimes when JS runtime installed, got %v", args)
	}

	subArgs := w.buildYtdlpSubtitleArgs(link, "/tmp/subs")
	subJoined := strings.Join(subArgs, " ")
	for _, want := range []string{
		"--skip-download",
		"--ignore-errors",
		"--write-subs",
		"--write-auto-subs",
		"--sub-langs en",
		"--sub-format vtt/srt/best",
		"--remote-components ejs:github",
	} {
		if !strings.Contains(subJoined, want) {
			t.Fatalf("buildYtdlpSubtitleArgs missing %q in %v", want, subArgs)
		}
	}
}

func TestExtractYtdlpErrorLine(t *testing.T) {
	stderr := strings.Join([]string{
		"WARNING: [youtube] Some warning",
		"ERROR: [youtube] Y1X3PSzrKIE: Video unavailable",
		"  details ignored",
	}, "\n")
	if got := extractYtdlpErrorLine(stderr); got != "[youtube] Y1X3PSzrKIE: Video unavailable" {
		t.Fatalf("extractYtdlpErrorLine = %q", got)
	}
	if got := extractYtdlpErrorLine("plain stderr message"); got != "plain stderr message" {
		t.Fatalf("extractYtdlpErrorLine fallback = %q", got)
	}
}

func TestYouTubeDownloadTranscriptAndErrorEvent(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	sub := bus.Subscribe(nil, 32)
	defer bus.Unsubscribe(sub)

	w := NewWorker(cfg, database, storeMgr, bus, nil)
	w.ytdlpPath = "/fake/yt-dlp"

	ctx := context.Background()
	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Successful YouTube download with auto-captions -> ExtractedText populated + xdl.finished status=ok
	ytURL := "https://www.youtube.com/watch?v=abc12345678"
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      ytURL,
	})
	if err != nil {
		t.Fatal(err)
	}

	w.runYtdlp = func(ctx context.Context, ytdlpBin, url, outDir string) error {
		if err := os.WriteFile(filepath.Join(outDir, "abc12345678_1.mp4"), []byte("fake-mp4-video-bytes"), 0o644); err != nil {
			return err
		}
		vtt := "WEBVTT\n\n00:00:00.000 --> 00:00:02.000\nWelcome to the breakbeat tutorial.\n\n00:00:02.000 --> 00:00:04.000\nSlice the amen break at 172 BPM.\n"
		if err := os.WriteFile(filepath.Join(outDir, "abc12345678_1.en.vtt"), []byte(vtt), 0o644); err != nil {
			return err
		}
		info := `{"title":"Amen Break Tutorial","uploader":"DrumLab","description":"Clean yt-dlp description."}`
		return os.WriteFile(filepath.Join(outDir, "abc12345678_1.info.json"), []byte(info), 0o644)
	}

	w.ProcessItem(ctx, item.ID)

	updated, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Attachments) != 1 {
		t.Fatalf("expected 1 video attachment, got %d", len(updated.Attachments))
	}
	if !strings.Contains(updated.Attachments[0].ExtractedText, "Slice the amen break at 172 BPM.") {
		t.Fatalf("expected VTT caption transcript in ExtractedText, got %q", updated.Attachments[0].ExtractedText)
	}
	if len(updated.Links) != 1 || updated.Links[0].Title != "Amen Break Tutorial" {
		t.Fatalf("expected link enriched from info.json, got %+v", updated.Links)
	}

	// 2. Failed YouTube download -> xdl.finished status=failed with clean error
	failURL := "https://www.youtube.com/watch?v=deadbeef123"
	failItem, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      failURL,
	})
	if err != nil {
		t.Fatal(err)
	}
	w.runYtdlp = func(ctx context.Context, ytdlpBin, url, outDir string) error {
		return errors.New("[youtube] deadbeef123: Video unavailable")
	}
	w.ProcessItem(ctx, failItem.ID)

	var foundFail *model.Event
	deadline := time.After(500 * time.Millisecond)
	for foundFail == nil {
		select {
		case ev := <-sub.C:
			if ev.Type == "xdl.finished" && ev.ItemID == failItem.ID {
				copyEv := ev
				foundFail = &copyEv
			}
		case <-deadline:
			t.Fatalf("timed out waiting for xdl.finished failed event")
		}
	}
	payload, _ := foundFail.Payload.(map[string]any)
	if payload["status"] != "failed" || !strings.Contains(payload["error"].(string), "Video unavailable") {
		t.Fatalf("unexpected xdl.finished payload: %+v", payload)
	}
}

func TestYouTubeArgsIncludeManagedDenoAndWindowsPath(t *testing.T) {
	w, _, _, _ := newTestWorkerEnv(t)
	w.jsRuntimesFn = func(string) []tools.JSRuntime {
		return []tools.JSRuntime{
			{Name: "deno", Path: `C:\Users\Alice\.wzyrm\bin\deno.exe`, Managed: true},
		}
	}
	link := MediaLink{
		Platform:     "youtube",
		ItemID:       "dQw4w9WgXcQ",
		CanonicalURL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
	}
	args := w.buildYtdlpArgs(link, "/tmp/out", 500*1024*1024)
	if !slices.Contains(args, "--remote-components") || !slices.Contains(args, "ejs:github") {
		t.Fatalf("expected --remote-components ejs:github in args: %v", args)
	}
	if !slices.Contains(args, "--js-runtimes") || !slices.Contains(args, `deno:C:\Users\Alice\.wzyrm\bin\deno.exe`) {
		t.Fatalf("expected Windows deno path in --js-runtimes: %v", args)
	}

	subArgs := w.buildYtdlpSubtitleArgs(link, "/tmp/subs")
	if !slices.Contains(subArgs, "--remote-components") || !slices.Contains(subArgs, `deno:C:\Users\Alice\.wzyrm\bin\deno.exe`) {
		t.Fatalf("expected remote-components + deno runtime in subtitle args: %v", subArgs)
	}

	// Verify prependBinDirEnv handles mixed-case Windows Path without creating a duplicate entry.
	env := prependBinDirEnv([]string{"HOME=/tmp", `Path=C:\Windows\System32`}, `C:\Users\Alice\.wzyrm\bin`)
	pathCount := 0
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if strings.EqualFold(k, "PATH") {
			pathCount++
			if !strings.HasPrefix(v, `C:\Users\Alice\.wzyrm\bin`+string(os.PathListSeparator)) {
				t.Fatalf("expected binDir prepended to Path, got %q", kv)
			}
		}
	}
	if pathCount != 1 {
		t.Fatalf("expected exactly 1 PATH entry, got %d in %v", pathCount, env)
	}
}

func TestYouTubeJITPrepareThenDownload(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)

	// Start with NO yt-dlp, NO ffmpeg, NO JS runtime.
	w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
	w.tools = tools.NewManager(w.cfg.DataDir, w.cfg.Media.YtdlpPath)
	w.cfg.Media.FFmpegPath = filepath.Join(t.TempDir(), "missing-ffmpeg")
	w.cfg.Media.FFprobePath = filepath.Join(t.TempDir(), "missing-ffprobe")
	w.media.ReloadFFmpeg(w.cfg)

	hasDeno := false
	w.jsRuntimesFn = func(dataDir string) []tools.JSRuntime {
		if hasDeno {
			return []tools.JSRuntime{{Name: "deno", Path: filepath.Join(dataDir, "bin", "deno"), Managed: true}}
		}
		return nil
	}

	ensureCalls := 0
	w.SetEnsureTools(func(ctx context.Context) error {
		ensureCalls++
		binDir := filepath.Join(w.cfg.DataDir, "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(w.tools.ManagedPath(), []byte("#!/bin/sh\necho 2026.06.01\n"), 0o755); err != nil {
			return err
		}
		hasDeno = true
		return nil
	})

	var capturedArgs []string
	w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
		capturedArgs = append([]string(nil), args...)
		return os.WriteFile(filepath.Join(outDir, "abc12345678_1.mp4"), []byte("video-bytes"), 0o644)
	}

	sub := bus.Subscribe(nil, 32)
	defer bus.Unsubscribe(sub)

	ch, _ := database.GetChannel(ctx, "general")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://www.youtube.com/watch?v=abc12345678",
	})
	if err != nil {
		t.Fatal(err)
	}

	w.ProcessItem(ctx, item.ID)

	if ensureCalls != 1 {
		t.Fatalf("expected 1 EnsureTools call, got %d", ensureCalls)
	}
	if !slices.Contains(capturedArgs, "--remote-components") || !slices.Contains(capturedArgs, "ejs:github") {
		t.Fatalf("expected --remote-components ejs:github after JIT install, got %v", capturedArgs)
	}
	if !slices.Contains(capturedArgs, "--js-runtimes") {
		t.Fatalf("expected --js-runtimes after JIT install, got %v", capturedArgs)
	}

	var phases []string
	var finishedStatus string
	var sawMissingTool bool
drain:
	for {
		select {
		case ev := <-sub.C:
			switch ev.Type {
			case "xdl.missing_tool":
				sawMissingTool = true
			case "xdl.started":
				p, _ := ev.Payload.(map[string]any)
				phase, _ := p["phase"].(string)
				phases = append(phases, phase)
			case "xdl.finished":
				p, _ := ev.Payload.(map[string]any)
				finishedStatus, _ = p["status"].(string)
			}
		default:
			break drain
		}
	}
	if sawMissingTool {
		t.Fatal("must not emit xdl.missing_tool when EnsureTools hook is wired")
	}
	if !slices.Equal(phases, []string{"preparing", "downloading"}) {
		t.Fatalf("expected phases [preparing downloading], got %v", phases)
	}
	if finishedStatus != "ok" {
		t.Fatalf("expected xdl.finished status=ok, got %q", finishedStatus)
	}
	updated, _ := database.GetItem(ctx, item.ID)
	if len(updated.Attachments) != 1 {
		t.Fatalf("expected 1 video attachment after JIT setup, got %d", len(updated.Attachments))
	}
}

func TestYouTubeJITFailureEmitsCalmRetryableError(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)

	w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
	w.tools = tools.NewManager(w.cfg.DataDir, w.cfg.Media.YtdlpPath)
	w.jsRuntimesFn = func(string) []tools.JSRuntime { return nil }
	w.SetEnsureTools(func(ctx context.Context) error {
		return errors.New("dial tcp: lookup github.com: no such host")
	})

	sub := bus.Subscribe(nil, 16)
	defer bus.Unsubscribe(sub)

	ch, _ := database.GetChannel(ctx, "general")
	item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://www.youtube.com/watch?v=offline1234",
	})
	w.ProcessItem(ctx, item.ID)

	var startedPhases []string
	var finished map[string]any
	var sawMissingTool bool
drain:
	for {
		select {
		case ev := <-sub.C:
			switch ev.Type {
			case "xdl.missing_tool":
				sawMissingTool = true
			case "xdl.started":
				p, _ := ev.Payload.(map[string]any)
				startedPhases = append(startedPhases, p["phase"].(string))
			case "xdl.finished":
				finished, _ = ev.Payload.(map[string]any)
			}
		default:
			break drain
		}
	}
	if sawMissingTool {
		t.Fatal("must not emit xdl.missing_tool when EnsureTools fails offline")
	}
	if !slices.Equal(startedPhases, []string{"preparing"}) {
		t.Fatalf("expected [preparing], got %v", startedPhases)
	}
	errMsg, _ := finished["error"].(string)
	if finished["status"] != "failed" || finished["retryable"] != true || errMsg == "" {
		t.Fatalf("unexpected finished payload: %+v", finished)
	}
	lower := strings.ToLower(errMsg)
	for _, jargon := range []string{"yt-dlp", "ffmpeg", "deno", "dial tcp"} {
		if strings.Contains(lower, jargon) {
			t.Fatalf("expected plain-English error without %q, got %q", jargon, errMsg)
		}
	}
}

func TestYouTubeFormatFallbackAndStaleManagedYtdlpAutoUpdate(t *testing.T) {
	ctx := context.Background()

	t.Run("fallback succeeds on format error", func(t *testing.T) {
		w, database, _, _ := newTestWorkerEnv(t)
		w.ytdlpPath = "/fake/yt-dlp"
		w.jsRuntimesFn = func(string) []tools.JSRuntime {
			return []tools.JSRuntime{{Name: "deno", Path: "/fake/deno", Managed: true}}
		}

		var calls [][]string
		w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
			calls = append(calls, append([]string(nil), args...))
			if len(calls) == 1 {
				return errors.New("[youtube] abc12345678: Requested format is not available. Use --list-formats for a list of available formats")
			}
			return os.WriteFile(filepath.Join(outDir, "abc12345678_1.mp4"), []byte("fallback-video"), 0o644)
		}

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      "https://www.youtube.com/watch?v=abc12345678",
		})
		w.ProcessItem(ctx, item.ID)

		if len(calls) != 2 {
			t.Fatalf("expected 2 yt-dlp invocations (primary + fallback), got %d", len(calls))
		}
		if !slices.Contains(calls[1], "--extractor-args") || !slices.Contains(calls[1], "youtube:player_client=android_vr,web") {
			t.Fatalf("expected fallback extractor-args on retry, got %v", calls[1])
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 {
			t.Fatalf("expected 1 attachment after fallback retry, got %d", len(updated.Attachments))
		}
	})

	t.Run("stale managed yt-dlp updates once and retries once", func(t *testing.T) {
		w, database, _, _ := newTestWorkerEnv(t)
		w.tools = tools.NewManager(w.cfg.DataDir, "")
		w.jsRuntimesFn = func(string) []tools.JSRuntime {
			return []tools.JSRuntime{{Name: "deno", Path: "/fake/deno", Managed: true}}
		}

		managed := w.tools.ManagedPath()
		if err := os.MkdirAll(filepath.Dir(managed), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(managed, []byte("#!/bin/sh\necho old\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		staleTime := time.Now().Add(-48 * time.Hour)
		if err := os.Chtimes(managed, staleTime, staleTime); err != nil {
			t.Fatal(err)
		}

		updateCalls := 0
		w.updateYtdlp = func(ctx context.Context) (tools.ToolStatus, error) {
			updateCalls++
			now := time.Now()
			_ = os.Chtimes(managed, now, now)
			return tools.ToolStatus{Installed: true, Managed: true, Path: managed, Version: "2026.06.02"}, nil
		}

		attempts := 0
		w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
			attempts++
			if attempts <= 2 {
				return errors.New("Requested format is not available. Use --list-formats for a list of available formats")
			}
			return os.WriteFile(filepath.Join(outDir, "stale123456_1.mp4"), []byte("updated-video"), 0o644)
		}

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      "https://www.youtube.com/watch?v=stale123456",
		})
		w.ProcessItem(ctx, item.ID)

		if updateCalls != 1 || attempts != 3 {
			t.Fatalf("expected 1 update and 3 attempts (primary, fallback, post-update retry), got updates=%d attempts=%d", updateCalls, attempts)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 {
			t.Fatalf("expected 1 attachment after managed yt-dlp update, got %d", len(updated.Attachments))
		}
	})

	t.Run("fresh managed yt-dlp does not auto-update", func(t *testing.T) {
		w, database, _, bus := newTestWorkerEnv(t)
		w.tools = tools.NewManager(w.cfg.DataDir, "")
		w.jsRuntimesFn = func(string) []tools.JSRuntime {
			return []tools.JSRuntime{{Name: "deno", Path: "/fake/deno", Managed: true}}
		}
		managed := w.tools.ManagedPath()
		_ = os.MkdirAll(filepath.Dir(managed), 0o755)
		_ = os.WriteFile(managed, []byte("#!/bin/sh\necho fresh\n"), 0o755)

		updateCalls := 0
		w.updateYtdlp = func(ctx context.Context) (tools.ToolStatus, error) {
			updateCalls++
			return tools.ToolStatus{Installed: true, Managed: true, Path: managed}, nil
		}
		w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
			return errors.New("Requested format is not available. Use --list-formats for a list of available formats")
		}

		sub := bus.Subscribe(nil, 16)
		defer bus.Unsubscribe(sub)

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      "https://www.youtube.com/watch?v=fresh123456",
		})
		w.ProcessItem(ctx, item.ID)

		if updateCalls != 0 {
			t.Fatalf("expected 0 updates for fresh managed yt-dlp, got %d", updateCalls)
		}
		// Verify finished error is sanitized (no --list-formats jargon!)
		var finishErr string
	drain:
		for {
			select {
			case ev := <-sub.C:
				if ev.Type == "xdl.finished" {
					p, _ := ev.Payload.(map[string]any)
					finishErr, _ = p["error"].(string)
				}
			default:
				break drain
			}
		}
		if finishErr == "" || strings.Contains(finishErr, "--list-formats") || strings.Contains(finishErr, "Requested format") {
			t.Fatalf("expected sanitized plain-English error, got %q", finishErr)
		}
	})
}

func TestLazyJITOnFallbackPlatformVideo(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)
	w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
	w.tools = tools.NewManager(w.cfg.DataDir, w.cfg.Media.YtdlpPath)

	w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body := `{"thread":{"post":{"embed":{"$type":"app.bsky.embed.video#view","playlist":"https://cdn.test/watch.m3u8"}}}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	ensureCalls := 0
	w.SetEnsureTools(func(ctx context.Context) error {
		ensureCalls++
		_ = os.MkdirAll(filepath.Dir(w.tools.ManagedPath()), 0o755)
		return os.WriteFile(w.tools.ManagedPath(), []byte("#!/bin/sh\n"), 0o755)
	})
	w.runYtdlp = func(ctx context.Context, ytdlpPath, mediaURL, outDir string) error {
		return os.WriteFile(filepath.Join(outDir, "bsky_clip.mp4"), []byte("video"), 0o644)
	}

	sub := bus.Subscribe(nil, 32)
	defer bus.Unsubscribe(sub)

	ch, _ := database.GetChannel(ctx, "general")
	item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://bsky.app/profile/alice.bsky.social/post/3kxy12345",
	})
	w.ProcessItem(ctx, item.ID)

	if ensureCalls != 1 {
		t.Fatalf("expected 1 lazy EnsureTools call for Bluesky video, got %d", ensureCalls)
	}
	updated, _ := database.GetItem(ctx, item.ID)
	if len(updated.Attachments) != 1 || updated.Attachments[0].Kind != "video" {
		t.Fatalf("expected 1 video attachment after lazy JIT setup, got %+v", updated.Attachments)
	}
}

func TestSanitizeXdlError(t *testing.T) {
	cases := []struct {
		raw       string
		forbid    []string
		mustMatch string
	}{
		{
			raw:       "[youtube] Y1X3PSzrKIE: Requested format is not available. Use --list-formats for a list of available formats",
			forbid:    []string{"--list-formats", "Requested format", "[youtube]"},
			mustMatch: "playable version",
		},
		{
			raw:       "WARNING: No supported JavaScript runtime could be found. Only deno is enabled by default; add --js-runtimes",
			forbid:    []string{"--js-runtimes", "deno", "JavaScript"},
			mustMatch: "prepare playback",
		},
		{
			raw:       "[youtube] abc123: Signature solving failed: n challenge solver failed",
			forbid:    []string{"Signature solving", "challenge solver", "[youtube]"},
			mustMatch: "prepare playback",
		},
		{
			raw:       "[youtube] deadbeef123: Video unavailable",
			forbid:    []string{"[youtube]", "deadbeef123"},
			mustMatch: "Video unavailable",
		},
		{
			raw:       "[youtube] bot123: Sign in to confirm you're not a bot",
			forbid:    []string{"[youtube]", "bot123"},
			mustMatch: "verification",
		},
		{
			raw:       "yt-dlp: error: no such option: --remote-components",
			forbid:    []string{"--remote-components", "no such option", "yt-dlp"},
			mustMatch: "prepare playback",
		},
		{
			raw:       "WARNING: [youtube] Unsupported version of node (v18.19.0)",
			forbid:    []string{"Unsupported version", "node", "v18.19.0"},
			mustMatch: "prepare playback",
		},
	}
	for _, tc := range cases {
		got := sanitizeXdlError(errors.New(tc.raw))
		if !strings.Contains(got, tc.mustMatch) {
			t.Errorf("sanitizeXdlError(%q) = %q, want substring %q", tc.raw, got, tc.mustMatch)
		}
		for _, bad := range tc.forbid {
			if strings.Contains(strings.ToLower(got), strings.ToLower(bad)) {
				t.Errorf("sanitizeXdlError(%q) = %q, must not contain %q", tc.raw, got, bad)
			}
		}
	}
}

func TestYouTubeOldManagedYtdlpUnknownOptionAutoUpdatesAndRetries(t *testing.T) {
	ctx := context.Background()
	w, database, _, _ := newTestWorkerEnv(t)
	w.tools = tools.NewManager(w.cfg.DataDir, "")
	w.jsRuntimesFn = func(string) []tools.JSRuntime {
		return []tools.JSRuntime{{Name: "deno", Path: "/fake/deno", Managed: true}}
	}

	// Simulate an existing managed yt-dlp binary that is <24h old on disk (e.g. recently restored)
	// but is a pre-2025.11 release that rejects --remote-components.
	managed := w.tools.ManagedPath()
	if err := os.MkdirAll(filepath.Dir(managed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(managed, []byte("#!/bin/sh\necho 2025.05.01\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	updateCalls := 0
	w.updateYtdlp = func(ctx context.Context) (tools.ToolStatus, error) {
		updateCalls++
		return tools.ToolStatus{Installed: true, Managed: true, Path: managed, Version: "2026.06.02"}, nil
	}

	attempts := 0
	w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
		attempts++
		if attempts == 1 {
			return errors.New("yt-dlp: error: no such option: --remote-components")
		}
		if slices.Contains(args, "--extractor-args") {
			t.Fatalf("expected direct retry with primary args after unknown-option update, got %v", args)
		}
		return os.WriteFile(filepath.Join(outDir, "oldopt12345_1.mp4"), []byte("updated-video"), 0o644)
	}

	ch, _ := database.GetChannel(ctx, "general")
	item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://www.youtube.com/watch?v=oldopt12345",
	})
	w.ProcessItem(ctx, item.ID)

	if updateCalls != 1 || attempts != 2 {
		t.Fatalf("expected 1 auto-update and 2 attempts (initial unknown option + updated retry), got updates=%d attempts=%d", updateCalls, attempts)
	}
	updated, _ := database.GetItem(ctx, item.ID)
	if len(updated.Attachments) != 1 {
		t.Fatalf("expected 1 attachment after unknown-option auto-update, got %d", len(updated.Attachments))
	}
}

func TestYouTubeLazyJITInstallsDenoOnUnsupportedNodeVersion(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)
	w.ytdlpPath = "/fake/yt-dlp"
	// Simulate host with ffmpeg + yt-dlp + old system Node v18 (no managed Deno yet).
	binDir := filepath.Join(w.cfg.DataDir, "bin")
	_ = os.MkdirAll(binDir, 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "ffmpeg"), []byte("#!/bin/sh\necho 'ffmpeg version test'\n"), 0o755)
	_ = os.WriteFile(filepath.Join(binDir, "ffprobe"), []byte("#!/bin/sh\necho 'ffprobe version test'\n"), 0o755)
	w.media.ReloadFFmpeg(w.cfg)

	hasManagedDeno := false
	w.jsRuntimesFn = func(dataDir string) []tools.JSRuntime {
		if hasManagedDeno {
			return []tools.JSRuntime{
				{Name: "deno", Path: filepath.Join(dataDir, "bin", "deno"), Managed: true},
				{Name: "node", Path: "/usr/local/bin/node", Managed: false},
			}
		}
		return []tools.JSRuntime{{Name: "node", Path: "/usr/local/bin/node", Managed: false}}
	}

	ensureCalls := 0
	w.SetEnsureTools(func(ctx context.Context) error {
		ensureCalls++
		hasManagedDeno = true
		return nil
	})

	attempts := 0
	w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
		attempts++
		if !slices.Contains(args, "deno:"+filepath.Join(w.cfg.DataDir, "bin", "deno")) {
			return errors.New("WARNING: [youtube] Unsupported version of node; no supported JavaScript runtime")
		}
		return os.WriteFile(filepath.Join(outDir, "node18fix12_1.mp4"), []byte("video-ok"), 0o644)
	}

	sub := bus.Subscribe(nil, 32)
	defer bus.Unsubscribe(sub)

	ch, _ := database.GetChannel(ctx, "general")
	item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://www.youtube.com/watch?v=node18fix12",
	})
	w.ProcessItem(ctx, item.ID)

	if ensureCalls != 1 {
		t.Fatalf("expected 1 lazy EnsureTools call to install managed Deno, got %d", ensureCalls)
	}
	updated, _ := database.GetItem(ctx, item.ID)
	if len(updated.Attachments) != 1 {
		t.Fatalf("expected 1 attachment after lazy Deno install, got %d (attempts=%d)", len(updated.Attachments), attempts)
	}
}
