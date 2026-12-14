package xdl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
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
