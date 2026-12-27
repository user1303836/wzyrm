package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
)

func setTestFFmpegState(t *testing.T, w *Worker, available bool) {
	t.Helper()
	if available {
		binDir := filepath.Join(w.cfg.DataDir, "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(binDir, "ffmpeg"), []byte("#!/bin/sh\necho 'ffmpeg version test'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(binDir, "ffprobe"), []byte("#!/bin/sh\necho 'ffprobe version test'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		w.cfg.Media.FFmpegPath = filepath.Join(binDir, "ffmpeg")
		w.cfg.Media.FFprobePath = filepath.Join(binDir, "ffprobe")
	} else {
		missingDir := t.TempDir()
		w.cfg.Media.FFmpegPath = filepath.Join(missingDir, "missing-ffmpeg")
		w.cfg.Media.FFprobePath = filepath.Join(missingDir, "missing-ffprobe")
	}
	w.media.ReloadFFmpeg(w.cfg)
	if w.media.HasFFmpeg() != available {
		t.Fatalf("HasFFmpeg() = %v, want %v", w.media.HasFFmpeg(), available)
	}
}

func flagValue(args []string, flag string) (string, bool) {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag {
			return args[i+1], true
		}
	}
	return "", false
}

func TestBuildYtdlpArgsForX(t *testing.T) {
	link := MediaLink{
		Platform:     "x",
		ItemID:       "2136062419533533480",
		CanonicalURL: "https://x.com/We_KiiiKiii/status/2136062419533533480",
	}

	t.Run("with FFmpeg", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		setTestFFmpegState(t, w, true)

		args := w.buildYtdlpArgs(link, "/tmp/out", 500*1024*1024)
		joined := strings.Join(args, " ")

		if got, ok := flagValue(args, "-f"); !ok || got != "bv*+ba/b/bv*" {
			t.Fatalf("-f = %q (ok=%v), want %q in %v", got, ok, "bv*+ba/b/bv*", args)
		}
		if got, ok := flagValue(args, "-S"); !ok || got != "res,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a" {
			t.Fatalf("-S = %q (ok=%v), want X sort spec in %v", got, ok, args)
		}
		if got, ok := flagValue(args, "--merge-output-format"); !ok || got != "mp4" {
			t.Fatalf("--merge-output-format = %q (ok=%v), want mp4 in %v", got, ok, args)
		}
		if got, ok := flagValue(args, "--max-filesize"); !ok || got != "500M" {
			t.Fatalf("--max-filesize = %q (ok=%v), want 500M", got, ok)
		}
		for _, forbidden := range []string{"height<=1080", "ba[ext=m4a]", "filesize_approx", "--recode-video"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("X args must not contain %q: %v", forbidden, args)
			}
		}
	})

	t.Run("without FFmpeg", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		setTestFFmpegState(t, w, false)

		args := w.buildYtdlpArgs(link, "/tmp/out", 500*1024*1024)
		joined := strings.Join(args, " ")

		if got, ok := flagValue(args, "-f"); !ok || got != "b[ext=mp4]/b/bv*/best" {
			t.Fatalf("-f = %q (ok=%v), want %q in %v", got, ok, "b[ext=mp4]/b/bv*/best", args)
		}
		if got, ok := flagValue(args, "-S"); !ok || got != "res,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a" {
			t.Fatalf("-S = %q (ok=%v), want X sort spec in %v", got, ok, args)
		}
		if slices.Contains(args, "--merge-output-format") {
			t.Fatalf("unexpected --merge-output-format without FFmpeg: %v", args)
		}
		for _, forbidden := range []string{"height<=1080", "ba[ext=m4a]", "filesize_approx", "--recode-video"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("X args without FFmpeg must not contain %q: %v", forbidden, args)
			}
		}
	})

	t.Run("step-down maxRes", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		setTestFFmpegState(t, w, true)

		for _, res := range []int{1080, 720, 480} {
			args := w.buildYtdlpArgsWithMaxRes(link, "/tmp/out", 10*1024*1024, res)
			wantS := fmt.Sprintf("res:%d,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a", res)
			if got, ok := flagValue(args, "-S"); !ok || got != wantS {
				t.Fatalf("maxRes=%d: -S = %q, want %q", res, got, wantS)
			}
			if strings.Contains(strings.Join(args, " "), "filesize_approx") {
				t.Fatalf("step-down args must not use filesize_approx: %v", args)
			}
		}
	})
}

func TestBuildYtdlpArgsVerticalPlatformsAndYouTubeCompat(t *testing.T) {
	verticalPlatforms := []MediaLink{
		{Platform: "instagram", ItemID: "abc", CanonicalURL: "https://www.instagram.com/reel/abc/"},
		{Platform: "tiktok", ItemID: "123", CanonicalURL: "https://www.tiktok.com/@u/video/123"},
		{Platform: "bluesky", ItemID: "3kxy", CanonicalURL: "https://bsky.app/profile/a.bsky.social/post/3kxy"},
		{Platform: "reddit", ItemID: "1ab", CanonicalURL: "https://www.reddit.com/r/v/comments/1ab"},
		{Platform: "vimeo", ItemID: "987", CanonicalURL: "https://vimeo.com/987"},
	}

	for _, hasFF := range []bool{true, false} {
		for _, link := range verticalPlatforms {
			name := fmt.Sprintf("%s/ffmpeg=%v", link.Platform, hasFF)
			t.Run(name, func(t *testing.T) {
				w, _, _, _ := newTestWorkerEnv(t)
				setTestFFmpegState(t, w, hasFF)

				args := w.buildYtdlpArgs(link, "/tmp/out", 500*1024*1024)
				joined := strings.Join(args, " ")

				for _, forbidden := range []string{"height<=1080", "ba[ext=m4a]", "filesize_approx", "--recode-video"} {
					if strings.Contains(joined, forbidden) {
						t.Fatalf("%s args must not contain %q: %v", name, forbidden, args)
					}
				}
				wantS := "res:1080,fps,vcodec:h264,acodec:aac,ext:mp4:m4a,tbr"
				if got, ok := flagValue(args, "-S"); !ok || got != wantS {
					t.Fatalf("%s: -S = %q, want %q", name, got, wantS)
				}
				if hasFF {
					if got, _ := flagValue(args, "-f"); got != "bv*+ba/b/bv*" {
						t.Fatalf("%s: -f = %q, want bv*+ba/b/bv*", name, got)
					}
					if got, _ := flagValue(args, "--merge-output-format"); got != "mp4" {
						t.Fatalf("%s: --merge-output-format = %q, want mp4", name, got)
					}
				} else {
					if got, _ := flagValue(args, "-f"); got != "b[ext=mp4]/b/bv*/best" {
						t.Fatalf("%s: -f = %q, want b[ext=mp4]/b/bv*/best", name, got)
					}
				}
			})
		}
	}

	t.Run("youtube compatibility preserved", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		setTestFFmpegState(t, w, true)

		yt := MediaLink{Platform: "youtube", ItemID: "dQw4w9WgXcQ", CanonicalURL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"}
		args := w.buildYtdlpArgs(yt, "/tmp/out", 500*1024*1024)
		f, _ := flagValue(args, "-f")
		if !strings.Contains(f, "height<=1080") || !strings.Contains(f, "vcodec^=avc1") || !strings.Contains(f, "ba[ext=m4a]") {
			t.Fatalf("YouTube primary selector changed unexpectedly: %q", f)
		}
		if got, _ := flagValue(args, "--merge-output-format"); got != "mp4" {
			t.Fatalf("YouTube missing --merge-output-format mp4: %v", args)
		}

		stepArgs := w.buildYtdlpArgsWithMaxRes(yt, "/tmp/out", 500*1024*1024, 720)
		sf, _ := flagValue(stepArgs, "-f")
		if !strings.Contains(sf, "height<=720") || strings.Contains(sf, "height<=1080") {
			t.Fatalf("YouTube step-down selector = %q, want height<=720", sf)
		}
	})
}

func TestRunYtdlpCommandMaxFilesizeSubprocessDetection(t *testing.T) {
	switch os.Getenv("WZYRM_TEST_MAX_FILESIZE_MODE") {
	case "abort_rc0":
		fmt.Fprintln(os.Stdout, "[download] File is larger than max-filesize (18511864 > 10485760). Aborting.")
		os.Exit(0)
	case "oversized_fast_exit":
		dir := os.Args[len(os.Args)-1]
		if err := os.WriteFile(filepath.Join(dir, "clip_1.mp4"), []byte("0123456789abcdef"), 0o600); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("rc=0 max-filesize abort with zero files", func(t *testing.T) {
		t.Setenv("WZYRM_TEST_MAX_FILESIZE_MODE", "abort_rc0")
		w, _, _, _ := newTestWorkerEnv(t)
		dir := t.TempDir()
		err := w.runYtdlpCommand(t.Context(), exe, []string{"-test.run=^TestRunYtdlpCommandMaxFilesizeSubprocessDetection$"}, dir, 10*1024*1024)
		if !errors.Is(err, errDownloadLimit) || !isYtdlpSizeLimitError(err) {
			t.Fatalf("expected errDownloadLimit for rc=0 max-filesize abort, got %v", err)
		}
	})

	t.Run("fast exit with oversized file", func(t *testing.T) {
		t.Setenv("WZYRM_TEST_MAX_FILESIZE_MODE", "oversized_fast_exit")
		w, _, _, _ := newTestWorkerEnv(t)
		dir := t.TempDir()
		err := w.runYtdlpCommand(t.Context(), exe, []string{"-test.run=^TestRunYtdlpCommandMaxFilesizeSubprocessDetection$", "--", dir}, dir, 8)
		if !errors.Is(err, errDownloadLimit) || !isYtdlpSizeLimitError(err) {
			t.Fatalf("expected errDownloadLimit for fast-exit oversized file, got %v", err)
		}
	})
}

func TestYtdlpSizeCapStepDownOnlyOnRetry(t *testing.T) {
	ctx := context.Background()

	t.Run("X steps down primary -> 1080 -> 720 on size limit", func(t *testing.T) {
		w, database, _, _ := newTestWorkerEnv(t)
		setTestFFmpegState(t, w, true)
		w.ytdlpPath = "/mock/yt-dlp"
		w.maxDownloadBytes = 10 * 1024 * 1024

		fxSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(rw).Encode(map[string]any{
				"code": 200,
				"tweet": map[string]any{
					"id": "2136062419533533480",
					"media": map[string]any{
						"videos": []map[string]any{
							{"type": "video", "url": "https://video.twimg.com/vid/2160x3840/hi.mp4"},
						},
					},
				},
			})
		}))
		defer fxSrv.Close()
		w.fxAPIBase = fxSrv.URL

		var sortArgs []string
		w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
			s, _ := flagValue(args, "-S")
			sortArgs = append(sortArgs, s)
			switch len(sortArgs) {
			case 1:
				return fmt.Errorf("%w (10 MB)", errDownloadLimit)
			case 2:
				return errDownloadLimit
			default:
				return os.WriteFile(filepath.Join(outDir, "2136062419533533480_1.mp4"), []byte("720p-video-bytes"), 0o644)
			}
		}

		ch, _ := database.GetChannel(ctx, "general")
		item, _, err := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      "https://x.com/We_KiiiKiii/status/2136062419533533480",
		})
		if err != nil {
			t.Fatal(err)
		}

		w.ProcessItem(ctx, item.ID)

		wantSorts := []string{
			"res,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a",
			"res:1080,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a",
			"res:720,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a",
		}
		if !slices.Equal(sortArgs, wantSorts) {
			t.Fatalf("step-down sort args = %v, want %v", sortArgs, wantSorts)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 || updated.Attachments[0].Kind != "video" {
			t.Fatalf("expected 1 video attachment after step-down, got %+v", updated.Attachments)
		}
	})

	t.Run("Instagram skips redundant 1080 and steps directly to 720", func(t *testing.T) {
		w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/reel/C8xYz12345/" {
				t.Errorf("unexpected direct download %s", r.URL.Path)
			}
			serveBytes(rw, "application/json", `{"media_type":2,"video_url":"https://cdn.example/reel.mp4"}`)
		})
		database := w.db
		setTestFFmpegState(t, w, true)
		w.ytdlpPath = "/mock/yt-dlp"
		w.maxDownloadBytes = 10 * 1024 * 1024

		var sortArgs []string
		w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
			items, _ := flagValue(args, "--playlist-items")
			if _, ok := flagValue(args, "--proxy"); !ok || items != "1" || !slices.Contains(args, "--yes-playlist") {
				t.Error("Instagram lost its proxy or playlist selection during step-down")
			}
			s, _ := flagValue(args, "-S")
			sortArgs = append(sortArgs, s)
			if len(sortArgs) == 1 {
				return errDownloadLimit
			}
			return os.WriteFile(filepath.Join(outDir, "reel_1.mp4"), []byte(sampleMP4+"ig-720p"), 0o644)
		}

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      "https://www.instagram.com/reel/C8xYz12345/",
		})
		w.ProcessItem(ctx, item.ID)

		wantSorts := []string{
			"res:1080,fps,vcodec:h264,acodec:aac,ext:mp4:m4a,tbr",
			"res:720,fps,vcodec:h264,acodec:aac,ext:mp4:m4a,tbr",
		}
		if !slices.Equal(sortArgs, wantSorts) {
			t.Fatalf("instagram step-down sorts = %v, want %v", sortArgs, wantSorts)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 {
			t.Fatalf("expected 1 attachment, got %d", len(updated.Attachments))
		}
	})

	t.Run("X falls back to ranked FxTwitter MP4 after all yt-dlp tiers exceed maxBytes", func(t *testing.T) {
		w, database, _, _ := newTestWorkerEnv(t)
		setTestFFmpegState(t, w, true)
		w.ytdlpPath = "/mock/yt-dlp"
		w.maxDownloadBytes = 20

		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/alice/status/1900000000000000101":
				_ = json.NewEncoder(rw).Encode(map[string]any{
					"code": 200,
					"tweet": map[string]any{
						"id": "1900000000000000101",
						"media": map[string]any{
							"videos": []map[string]any{
								{
									"type": "video",
									"url":  srv.URL + "/vid/480x852/low.mp4",
									"variants": []map[string]any{
										{"bitrate": 25128000, "content_type": "video/mp4", "url": srv.URL + "/vid/2160x3840/4k.mp4"},
										{"bitrate": 950000, "content_type": "video/mp4", "url": srv.URL + "/vid/480x852/low.mp4"},
									},
								},
							},
						},
					},
				})
			case "/vid/2160x3840/4k.mp4":
				rw.Header().Set("Content-Type", "video/mp4")
				_, _ = rw.Write([]byte("this-4k-payload-is-way-over-20-bytes"))
			case "/vid/480x852/low.mp4":
				rw.Header().Set("Content-Type", "video/mp4")
				_, _ = rw.Write([]byte("small-480p-ok"))
			default:
				http.NotFound(rw, r)
			}
		}))
		defer srv.Close()
		w.fxAPIBase = srv.URL

		ytAttempts := 0
		w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
			ytAttempts++
			return errDownloadLimit
		}

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      "https://x.com/alice/status/1900000000000000101",
		})
		w.ProcessItem(ctx, item.ID)

		if ytAttempts != 4 {
			t.Fatalf("expected 4 bounded yt-dlp attempts (primary + 1080/720/480), got %d", ytAttempts)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 || updated.Attachments[0].SizeBytes != int64(len("small-480p-ok")) {
			t.Fatalf("expected fallback 480p video attachment, got %+v", updated.Attachments)
		}
	})
}

func TestRankFxVideoVariantsAndFallbackStepDown(t *testing.T) {
	t.Run("bitrate, WxH tiebreak, parameterized content_type, fallbackURL, and HLS flag", func(t *testing.T) {
		variants := []fxVideoVariant{
			{Bitrate: 0, ContentType: "application/x-mpegURL", URL: "https://video.twimg.com/pl/master.m3u8"},
			{Bitrate: 950000, ContentType: "video/mp4", URL: "https://video.twimg.com/vid/480x852/med.mp4"},
			{Bitrate: 25128000, ContentType: `VIDEO/MP4; codecs="avc1.640033, mp4a.40.2"`, URL: "https://video.twimg.com/vid/2160x3840/4k.mp4"},
			{Bitrate: 10368000, ContentType: "video/mp4; codecs=avc1", URL: "https://video.twimg.com/vid/720x1280/hd.mp4"},
			{Bitrate: 10368000, ContentType: "video/mp4", URL: "https://video.twimg.com/vid/1080x1920/fhd.mp4"},
		}
		ranked, hasHLS := rankFxVideoVariants("https://video.twimg.com/vid/320x568/tiny.mp4", variants)
		if !hasHLS {
			t.Fatal("expected hasHLS=true when m3u8 variant is present")
		}
		want := []string{
			"https://video.twimg.com/vid/2160x3840/4k.mp4",
			"https://video.twimg.com/vid/1080x1920/fhd.mp4",
			"https://video.twimg.com/vid/720x1280/hd.mp4",
			"https://video.twimg.com/vid/480x852/med.mp4",
			"https://video.twimg.com/vid/320x568/tiny.mp4",
		}
		if !slices.Equal(ranked, want) {
			t.Fatalf("rankFxVideoVariants() = %v, want %v", ranked, want)
		}

		// Zero-bitrate tie-break purely by W*H pixels
		zeroBitrate, hasHLS2 := rankFxVideoVariants("", []fxVideoVariant{
			{Bitrate: 0, ContentType: "video/mp4", URL: "https://cdn.test/vid/720x1280/a.mp4"},
			{Bitrate: 0, ContentType: "video/mp4", URL: "https://cdn.test/vid/2160x3840/b.mp4"},
			{Bitrate: 0, ContentType: "video/mp4", URL: "https://cdn.test/vid/1080x1920/c.mp4"},
		})
		if hasHLS2 {
			t.Fatal("expected hasHLS=false for mp4-only variants")
		}
		wantZero := []string{
			"https://cdn.test/vid/2160x3840/b.mp4",
			"https://cdn.test/vid/1080x1920/c.mp4",
			"https://cdn.test/vid/720x1280/a.mp4",
		}
		if !slices.Equal(zeroBitrate, wantZero) {
			t.Fatalf("zero-bitrate tiebreak = %v, want %v", zeroBitrate, wantZero)
		}
	})

	t.Run("media.all without variants merges richer media.videos variants without duplicating", func(t *testing.T) {
		var tweet fxTweet
		if err := json.Unmarshal([]byte(`{
			"id": "1900000000000000201",
			"author": {"screen_name": "alice"},
			"media": {
				"all": [{"type":"video","url":"https://cdn.test/vid/480x852/low.mp4"}],
				"videos": [{
					"type":"video",
					"url":"https://cdn.test/vid/480x852/low.mp4",
					"variants":[
						{"bitrate":632000,"content_type":"video/mp4","url":"https://cdn.test/vid/480x852/low.mp4"},
						{"bitrate":25128000,"content_type":"video/mp4; codecs=avc1","url":"https://cdn.test/vid/2160x3840/4k.mp4"},
						{"content_type":"application/x-mpegURL","url":"https://cdn.test/pl/master.m3u8"}
					]
				}]
			}
		}`), &tweet); err != nil {
			t.Fatal(err)
		}
		files := collectFxMedia(&tweet)
		if len(files) != 1 {
			t.Fatalf("expected 1 deduplicated video, got %d: %+v", len(files), files)
		}
		if files[0].URL != "https://cdn.test/vid/2160x3840/4k.mp4" || !files[0].hasHLS {
			t.Fatalf("expected upgraded 4K URL + hasHLS=true, got %+v", files[0])
		}
		wantCands := []string{
			"https://cdn.test/vid/2160x3840/4k.mp4",
			"https://cdn.test/vid/480x852/low.mp4",
		}
		if !slices.Equal(files[0].candidateURLs, wantCands) {
			t.Fatalf("candidateURLs = %v, want %v", files[0].candidateURLs, wantCands)
		}
	})

	t.Run("media.all m3u8 deduplicates against media.videos mp4 sharing m3u8 in variants", func(t *testing.T) {
		var tweet fxTweet
		if err := json.Unmarshal([]byte(`{
			"id": "1900000000000000203",
			"author": {"screen_name": "alice"},
			"media": {
				"all": [{"type":"video","url":"https://cdn.test/pl/master.m3u8","format":"m3u8"}],
				"videos": [{
					"type":"video",
					"url":"https://cdn.test/vid/2160x3840/4k.mp4",
					"variants":[
						{"content_type":"application/x-mpegURL","url":"https://cdn.test/pl/master.m3u8"},
						{"bitrate":25128000,"content_type":"video/mp4","url":"https://cdn.test/vid/2160x3840/4k.mp4"}
					]
				}]
			}
		}`), &tweet); err != nil {
			t.Fatal(err)
		}
		files := collectFxMedia(&tweet)
		if len(files) != 1 {
			t.Fatalf("expected 1 deduplicated video (no duplicate HLS item), got %d: %+v", len(files), files)
		}
		if files[0].URL != "https://cdn.test/vid/2160x3840/4k.mp4" || !files[0].hasHLS || files[0].requiresYtdlp() {
			t.Fatalf("unexpected merged video item: %+v", files[0])
		}
	})

	t.Run("direct HTTP fallback tries ranked candidates and steps down cleanly on errDownloadLimit", func(t *testing.T) {
		ctx := context.Background()
		w, database, _, _ := newTestWorkerEnv(t)
		w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
		w.maxDownloadBytes = 25

		var requested []string
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			requested = append(requested, r.URL.Path)
			switch r.URL.Path {
			case "/alice/status/1900000000000000202":
				_ = json.NewEncoder(rw).Encode(map[string]any{
					"code": 200,
					"tweet": map[string]any{
						"id": "1900000000000000202",
						"media": map[string]any{
							"videos": []map[string]any{
								{
									"type":   "video",
									"url":    srv.URL + "/vid/480x852/low.mp4",
									"width":  2160,
									"height": 3840,
									"variants": []map[string]any{
										{"bitrate": 950000, "content_type": "video/mp4", "url": srv.URL + "/vid/480x852/low.mp4"},
										{"bitrate": 25128000, "content_type": "video/mp4", "url": srv.URL + "/vid/2160x3840/4k.mp4"},
										{"bitrate": 10368000, "content_type": `video/mp4; codecs="avc1.64002a"`, "url": srv.URL + "/vid/1080x1920/fhd.mp4"},
									},
								},
							},
						},
					},
				})
			case "/vid/2160x3840/4k.mp4":
				rw.Header().Set("Content-Type", "video/mp4")
				_, _ = rw.Write([]byte(strings.Repeat("4", 40)))
			case "/vid/1080x1920/fhd.mp4":
				rw.Header().Set("Content-Type", "video/mp4")
				_, _ = rw.Write([]byte("full-hd-fits-25b"))
			case "/vid/480x852/low.mp4":
				t.Errorf("should not request 480p when 1080p fits")
				rw.Header().Set("Content-Type", "video/mp4")
				_, _ = rw.Write([]byte("low"))
			default:
				http.NotFound(rw, r)
			}
		}))
		defer srv.Close()
		w.fxAPIBase = srv.URL

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      "https://x.com/alice/status/1900000000000000202",
		})
		w.ProcessItem(ctx, item.ID)

		wantReqs := []string{"/alice/status/1900000000000000202", "/vid/2160x3840/4k.mp4", "/vid/1080x1920/fhd.mp4"}
		if !slices.Equal(requested, wantReqs) {
			t.Fatalf("requests = %v, want %v", requested, wantReqs)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 || updated.Attachments[0].SizeBytes != int64(len("full-hd-fits-25b")) {
			t.Fatalf("expected 1080p attachment, got %+v", updated.Attachments)
		}
		if updated.Attachments[0].Width == nil || *updated.Attachments[0].Width != 1080 ||
			updated.Attachments[0].Height == nil || *updated.Attachments[0].Height != 1920 {
			t.Fatalf("expected stepped-down dimensions 1080x1920, got %v x %v", updated.Attachments[0].Width, updated.Attachments[0].Height)
		}
	})

	t.Run("direct HTTP fallback does not silently downgrade on transient HTTP 503", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")

		var requested []string
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requested = append(requested, r.URL.Path)
			if r.URL.Host == "api.fxtwitter.com" {
				body := `{"tweet":{"id":"1900000000000000001","media":{"videos":[{"type":"video","url":"https://cdn.test/vid/480x852/low.mp4","variants":[{"bitrate":25128000,"content_type":"video/mp4","url":"https://cdn.test/vid/2160x3840/4k.mp4"},{"bitrate":950000,"content_type":"video/mp4","url":"https://cdn.test/vid/480x852/low.mp4"}]}]}}}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			if r.URL.Path == "/vid/2160x3840/4k.mp4" {
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			t.Fatalf("must not downgrade to %s on transient 503", r.URL)
			return nil, nil
		})

		item, _ := processPost(t, w, xPost, "failed")
		if len(item.Attachments) != 0 {
			t.Fatalf("expected 0 attachments on 503, got %d", len(item.Attachments))
		}
		if !slices.Equal(requested, []string{"/alice/status/1900000000000000001", "/vid/2160x3840/4k.mp4"}) {
			t.Fatalf("unexpected requests: %v", requested)
		}
	})

	t.Run("video fallback uses 5m download timeout beyond 60s client timeout", func(t *testing.T) {
		ctx := context.Background()
		w, database, _, _ := newTestWorkerEnv(t)
		w.client.Timeout = defaultMediaDLTimeout

		var videoDeadline time.Duration
		var photoDeadline time.Duration
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			dl, ok := r.Context().Deadline()
			if !ok {
				t.Fatalf("expected request context deadline for %s", r.URL)
			}
			rem := time.Until(dl)
			switch r.URL.Path {
			case "/clip.mp4":
				videoDeadline = rem
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(strings.NewReader("video"))}, nil
			case "/photo.jpg":
				photoDeadline = rem
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/jpeg"}}, Body: io.NopCloser(strings.NewReader("photo"))}, nil
			default:
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "timeout check"})
		hashes := map[string]bool{}
		if err := w.downloadAndAttachMedia(ctx, item, "x", "alice", "1", 1, fxMediaItem{Type: "video", URL: "https://cdn.test/clip.mp4"}, hashes, 1024); err != nil {
			t.Fatalf("video download failed: %v", err)
		}
		if err := w.downloadAndAttachMedia(ctx, item, "x", "alice", "1", 2, fxMediaItem{Type: "photo", URL: "https://cdn.test/photo.jpg"}, hashes, 1024); err != nil {
			t.Fatalf("photo download failed: %v", err)
		}
		if videoDeadline < 4*time.Minute {
			t.Fatalf("expected video download timeout >= 4m, got %v", videoDeadline)
		}
		if photoDeadline > 2*time.Minute {
			t.Fatalf("expected photo download timeout ~60s, got %v", photoDeadline)
		}
	})
}

func TestXQuotedAndArticleVideoPreservation(t *testing.T) {
	t.Run("preserves and downloads quoted tweet video when main yt-dlp returns only main video", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		w.ytdlpPath = "/mock/yt-dlp"
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				body := `{
					"code": 200,
					"tweet": {
						"id": "1900000000000000001",
						"author": {"screen_name": "alice"},
						"media": {"videos": [{"type":"video","url":"https://cdn.test/main.mp4"}]},
						"quote": {
							"id": "1900000000000000099",
							"author": {"screen_name": "bob"},
							"media": {"videos": [{"type":"video","url":"https://cdn.test/quote.mp4"}]}
						}
					}
				}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			t.Fatalf("unexpected direct HTTP fetch %s when yt-dlp handles both tweets", r.URL)
			return nil, nil
		})

		var ytdlpTargets []string
		w.runYtdlp = func(_ context.Context, _, target, outDir string) error {
			ytdlpTargets = append(ytdlpTargets, target)
			switch target {
			case xPost:
				return os.WriteFile(filepath.Join(outDir, "main_1.mp4"), []byte("main-video-bytes"), 0o644)
			case "https://x.com/bob/status/1900000000000000099":
				return os.WriteFile(filepath.Join(outDir, "quote_1.mp4"), []byte("quote-video-bytes"), 0o644)
			default:
				t.Fatalf("unexpected yt-dlp target %s", target)
				return nil
			}
		}

		item, _ := processPost(t, w, xPost, "ok")
		wantTargets := []string{xPost, "https://x.com/bob/status/1900000000000000099"}
		if !slices.Equal(ytdlpTargets, wantTargets) {
			t.Fatalf("yt-dlp targets = %v, want %v", ytdlpTargets, wantTargets)
		}
		if len(item.Attachments) != 2 {
			t.Fatalf("expected 2 video attachments (main + quoted), got %d: %+v", len(item.Attachments), item.Attachments)
		}
	})

	t.Run("does not duplicate quoted tweet video when main yt-dlp already downloads both", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		w.ytdlpPath = "/mock/yt-dlp"
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				body := `{
					"code": 200,
					"tweet": {
						"id": "1900000000000000001",
						"author": {"screen_name": "alice"},
						"media": {"videos": [{"type":"video","url":"https://cdn.test/main.mp4"}]},
						"quote": {
							"id": "1900000000000000099",
							"author": {"screen_name": "bob"},
							"media": {"videos": [{"type":"video","url":"https://cdn.test/quote.mp4"}]}
						}
					}
				}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			t.Fatalf("unexpected direct HTTP fetch %s", r.URL)
			return nil, nil
		})

		runs := 0
		w.runYtdlp = func(_ context.Context, _, target, outDir string) error {
			runs++
			if err := os.WriteFile(filepath.Join(outDir, "v_1.mp4"), []byte("main-video-bytes"), 0o644); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(outDir, "v_2.mp4"), []byte("quote-video-bytes"), 0o644)
		}

		item, _ := processPost(t, w, xPost, "ok")
		if runs != 1 {
			t.Fatalf("expected 1 yt-dlp run when main run already returned both videos, got %d", runs)
		}
		if len(item.Attachments) != 2 {
			t.Fatalf("expected 2 video attachments, got %d", len(item.Attachments))
		}
	})

	t.Run("preserves X Article embedded video after main tweet yt-dlp succeeds", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		w.ytdlpPath = "/mock/yt-dlp"
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				body := `{
					"code": 200,
					"tweet": {
						"id": "1900000000000000001",
						"author": {"screen_name": "alice"},
						"media": {"videos": [{"type":"video","url":"https://cdn.test/main.mp4"}]},
						"article": {
							"title": "Deep Dive",
							"media_entities": [{
								"media_info": {
									"video_info": {
										"variants": [
											{"bitrate": 632000, "content_type": "video/mp4", "url": "https://cdn.test/article-low.mp4"},
											{"bitrate": 10368000, "content_type": "video/mp4; codecs=\"avc1.64002a\"", "url": "https://cdn.test/article-high.mp4"}
										]
									}
								}
							}]
						}
					}
				}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			if r.URL.Path != "/article-high.mp4" {
				t.Fatalf("expected highest-bitrate article video download, got %s", r.URL)
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"video/mp4"}},
				Body:       io.NopCloser(strings.NewReader("article-high-video")),
			}, nil
		})

		w.runYtdlp = func(_ context.Context, _, _, outDir string) error {
			return os.WriteFile(filepath.Join(outDir, "main_1.mp4"), []byte("main-video"), 0o644)
		}

		item, _ := processPost(t, w, xPost, "ok")
		if len(item.Attachments) != 2 {
			t.Fatalf("expected 2 video attachments (main + article), got %d: %+v", len(item.Attachments), item.Attachments)
		}
	})

	t.Run("quoted tweet yt-dlp info.json does not clobber main tweet LinkEmbed", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		w.ytdlpPath = "/mock/yt-dlp"
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				body := `{
					"code": 200,
					"tweet": {
						"id": "1900000000000000001",
						"text": "Short main tweet note",
						"author": {"name": "Alice", "screen_name": "alice"},
						"media": {"videos": [{"type":"video","url":"https://cdn.test/main.mp4"}]},
						"quote": {
							"id": "1900000000000000099",
							"text": "Quoted summary",
							"author": {"name": "Bob", "screen_name": "bob"},
							"media": {"videos": [{"type":"video","url":"https://cdn.test/quote.mp4"}]}
						}
					}
				}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			t.Fatalf("unexpected direct HTTP fetch %s", r.URL)
			return nil, nil
		})

		longQuoteDesc := strings.Repeat("Quoted tweet verbose info.json description that must never overwrite the main tweet embed. ", 8)
		w.runYtdlp = func(_ context.Context, _, target, outDir string) error {
			switch target {
			case xPost:
				return os.WriteFile(filepath.Join(outDir, "main_1.mp4"), []byte("main-video-bytes"), 0o644)
			case "https://x.com/bob/status/1900000000000000099":
				infoJSON, _ := json.Marshal(map[string]any{
					"title":       "Bob Quoted Title",
					"uploader":    "Bob",
					"description": longQuoteDesc,
				})
				if err := os.WriteFile(filepath.Join(outDir, "quote_1.info.json"), infoJSON, 0o644); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(outDir, "quote_1.mp4"), []byte("quote-video-bytes"), 0o644)
			default:
				t.Fatalf("unexpected yt-dlp target %s", target)
				return nil
			}
		}

		item, _ := processPost(t, w, xPost, "ok")
		if len(item.Attachments) != 2 {
			t.Fatalf("expected 2 video attachments, got %d", len(item.Attachments))
		}
		if len(item.Links) != 1 {
			t.Fatalf("expected 1 link embed, got %+v", item.Links)
		}
		l := item.Links[0]
		if l.Title != "Alice (@alice)" || l.CanonicalURL != xPost || l.Description != "Short main tweet note" {
			t.Fatalf("main LinkEmbed was clobbered by quoted info.json: %+v", l)
		}
		if strings.Contains(l.ArticleText, "must never overwrite") || strings.Contains(l.ArticleMarkdown, "must never overwrite") {
			t.Fatalf("main LinkEmbed article text was clobbered by quoted info.json: %+v", l)
		}
	})

	t.Run("quoted tweet dedup ignores handle-case/i-status mismatch with main tweet ID", func(t *testing.T) {
		w, _, _, _ := newTestWorkerEnv(t)
		w.ytdlpPath = "/mock/yt-dlp"
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				body := `{
					"code": 200,
					"tweet": {
						"id": "1900000000000000001",
						"author": {"screen_name": "alice"},
						"media": {"videos": [{"type":"video","url":"https://cdn.test/main.mp4"}]},
						"quote": {
							"id": "1900000000000000001",
							"url": "https://x.com/i/status/1900000000000000001",
							"media": {"videos": [{"type":"video","url":"https://cdn.test/dup.mp4"}]}
						}
					}
				}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"video/mp4"}},
				Body:       io.NopCloser(strings.NewReader("fallback-dup")),
			}, nil
		})

		var ytdlpTargets []string
		w.runYtdlp = func(_ context.Context, _, target, outDir string) error {
			ytdlpTargets = append(ytdlpTargets, target)
			return os.WriteFile(filepath.Join(outDir, "main_1.mp4"), []byte("main-video-bytes"), 0o644)
		}

		processPost(t, w, xPost, "ok")
		if !slices.Equal(ytdlpTargets, []string{xPost}) {
			t.Fatalf("expected yt-dlp to run only once for main tweet ID, got targets=%v", ytdlpTargets)
		}
	})
}

func TestXLazyEnsureToolsBehavior(t *testing.T) {
	const xVideoWithHLS = `{
		"code": 200,
		"tweet": {
			"id": "1900000000000000001",
			"media": {
				"videos": [{
					"type": "video",
					"url": "https://cdn.test/vid/480x852/low.mp4",
					"variants": [
						{"content_type": "application/x-mpegURL", "url": "https://cdn.test/pl/master.m3u8"},
						{"bitrate": 950000, "content_type": "video/mp4", "url": "https://cdn.test/vid/480x852/low.mp4"},
						{"bitrate": 25128000, "content_type": "video/mp4", "url": "https://cdn.test/vid/2160x3840/4k.mp4"}
					]
				}]
			}
		}
	}`

	t.Run("provisions yt-dlp on X video when ensureFn succeeds", func(t *testing.T) {
		ctx := context.Background()
		w, database, _, _ := newTestWorkerEnv(t)
		w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(xVideoWithHLS))}, nil
			}
			t.Fatalf("unexpected direct fallback %s when ensured yt-dlp succeeded", r.URL)
			return nil, nil
		})

		ensureCalls := 0
		w.SetEnsureTools(func(ctx context.Context) error {
			ensureCalls++
			if err := os.MkdirAll(filepath.Dir(w.tools.ManagedPath()), 0o755); err != nil {
				return err
			}
			return os.WriteFile(w.tools.ManagedPath(), []byte("#!/bin/sh\n"), 0o755)
		})
		w.runYtdlp = func(_ context.Context, _, _, outDir string) error {
			return os.WriteFile(filepath.Join(outDir, "clip_1.mp4"), []byte("ytdlp-4k"), 0o644)
		}

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: xPost})
		w.ProcessItem(ctx, item.ID)

		if ensureCalls != 1 {
			t.Fatalf("expected 1 ensureFn call, got %d", ensureCalls)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 || updated.Attachments[0].SizeBytes != int64(len("ytdlp-4k")) {
			t.Fatalf("expected yt-dlp attachment, got %+v", updated.Attachments)
		}
	})

	t.Run("provisions FFmpeg when yt-dlp exists but FFmpeg missing on HLS X video", func(t *testing.T) {
		ctx := context.Background()
		w, database, _, _ := newTestWorkerEnv(t)
		w.ytdlpPath = "/mock/yt-dlp"
		setTestFFmpegState(t, w, false)
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(xVideoWithHLS))}, nil
		})

		ensureCalls := 0
		w.SetEnsureTools(func(ctx context.Context) error {
			ensureCalls++
			setTestFFmpegState(t, w, true)
			return nil
		})
		var capturedArgs []string
		w.execCmd = func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
			capturedArgs = append([]string(nil), args...)
			return os.WriteFile(filepath.Join(outDir, "clip_1.mp4"), []byte("muxed-4k"), 0o644)
		}

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: xPost})
		w.ProcessItem(ctx, item.ID)

		if ensureCalls != 1 {
			t.Fatalf("expected 1 ensureFn call to provision FFmpeg, got %d", ensureCalls)
		}
		if got, ok := flagValue(capturedArgs, "--merge-output-format"); !ok || got != "mp4" {
			t.Fatalf("expected --merge-output-format mp4 after FFmpeg provisioning, got %v", capturedArgs)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 {
			t.Fatalf("expected 1 attachment, got %d", len(updated.Attachments))
		}
	})

	t.Run("falls back gracefully to highest-bitrate FxTwitter MP4 if ensureFn fails", func(t *testing.T) {
		ctx := context.Background()
		w, database, _, bus := newTestWorkerEnv(t)
		w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(xVideoWithHLS))}, nil
			}
			if r.URL.Path != "/vid/2160x3840/4k.mp4" {
				t.Fatalf("expected highest-bitrate 4K MP4 fallback, got %s", r.URL)
			}
			return &http.Response{
				StatusCode: 200,
				Header:     http.Header{"Content-Type": {"video/mp4"}},
				Body:       io.NopCloser(strings.NewReader("fx-4k-mp4")),
			}, nil
		})

		ensureCalls := 0
		w.SetEnsureTools(func(ctx context.Context) error {
			ensureCalls++
			return errors.New("offline")
		})

		sub := bus.Subscribe(nil, 32)
		defer bus.Unsubscribe(sub)

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: xPost})
		w.ProcessItem(ctx, item.ID)

		if ensureCalls != 1 {
			t.Fatalf("expected 1 ensureFn call, got %d", ensureCalls)
		}
		var status string
		var sawMissingTool bool
	drain:
		for {
			select {
			case ev := <-sub.C:
				if ev.Type == "xdl.missing_tool" {
					sawMissingTool = true
				}
				if ev.Type == "xdl.finished" {
					p, _ := ev.Payload.(map[string]any)
					status, _ = p["status"].(string)
				}
			default:
				break drain
			}
		}
		if sawMissingTool || status != "ok" {
			t.Fatalf("expected graceful ok fallback without missing_tool, got status=%q missingTool=%v", status, sawMissingTool)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 || updated.Attachments[0].SizeBytes != int64(len("fx-4k-mp4")) {
			t.Fatalf("expected 4K FxTwitter fallback attachment, got %+v", updated.Attachments)
		}
	})

	t.Run("HLS-only X video fails cleanly with setup error when ensureFn fails", func(t *testing.T) {
		ctx := context.Background()
		w, database, _, bus := newTestWorkerEnv(t)
		w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := `{"code":200,"tweet":{"id":"1900000000000000001","media":{"videos":[{"type":"video","url":"https://cdn.test/live.m3u8"}]}}}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})

		ensureCalls := 0
		w.SetEnsureTools(func(ctx context.Context) error {
			ensureCalls++
			return errors.New("dial tcp: no such host")
		})

		sub := bus.Subscribe(nil, 32)
		defer bus.Unsubscribe(sub)

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: xPost})
		w.ProcessItem(ctx, item.ID)

		if ensureCalls != 1 {
			t.Fatalf("expected 1 ensureFn call (no duplicate retry), got %d", ensureCalls)
		}
		var phases []string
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
					phases = append(phases, p["phase"].(string))
				case "xdl.finished":
					finished, _ = ev.Payload.(map[string]any)
				}
			default:
				break drain
			}
		}
		if sawMissingTool {
			t.Fatal("must not emit xdl.missing_tool when ensureFn failed")
		}
		if !slices.Equal(phases, []string{"downloading", "preparing"}) {
			t.Fatalf("expected phases [downloading preparing], got %v", phases)
		}
		if finished["status"] != "failed" || finished["retryable"] != true {
			t.Fatalf("unexpected finished payload: %+v", finished)
		}
	})

	t.Run("photo-only X tweet does not invoke ensureFn", func(t *testing.T) {
		ctx := context.Background()
		w, database, _, _ := newTestWorkerEnv(t)
		w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing-ytdlp")
		w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.fxtwitter.com" {
				body := `{"code":200,"tweet":{"id":"1900000000000000001","media":{"photos":[{"type":"photo","url":"https://cdn.test/photo.jpg"}]}}}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/jpeg"}}, Body: io.NopCloser(strings.NewReader("jpeg"))}, nil
		})

		ensureCalls := 0
		w.SetEnsureTools(func(ctx context.Context) error {
			ensureCalls++
			return nil
		})

		ch, _ := database.GetChannel(ctx, "general")
		item, _, _ := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: xPost})
		w.ProcessItem(ctx, item.ID)

		if ensureCalls != 0 {
			t.Fatalf("expected 0 ensureFn calls for photo-only tweet, got %d", ensureCalls)
		}
		updated, _ := database.GetItem(ctx, item.ID)
		if len(updated.Attachments) != 1 {
			t.Fatalf("expected 1 photo attachment, got %d", len(updated.Attachments))
		}
	})
}
