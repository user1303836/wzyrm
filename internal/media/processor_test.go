package media

import (
	"context"
	"image"
	_ "image/jpeg"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestFindBinaryRejectsNonexistentConfiguredPath(t *testing.T) {
	if got := FindBinary("/nonexistent/path/to/ffmpeg-missing", "ffmpeg"); got != "" {
		t.Fatalf("FindBinary nonexistent configured path = %q, want empty", got)
	}
	dir := t.TempDir()
	if got := FindBinary(dir, "ffmpeg"); got != "" {
		t.Fatalf("FindBinary directory configured path = %q, want empty", got)
	}
	bin := filepath.Join(dir, "fake-ffmpeg")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindBinary(bin, "ffmpeg"); got != bin {
		t.Fatalf("FindBinary existing configured path = %q, want %q", got, bin)
	}
}

func TestGenerateVideoSpritePreservesAspectRatioAndUpgradesLegacy(t *testing.T) {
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
	proc := NewProcessor(cfg, database, storeMgr, events.NewBus())
	if !proc.HasFFmpeg() {
		t.Skip("ffmpeg/ffprobe not installed")
	}

	ctx := context.Background()
	tmp := t.TempDir()

	cases := []struct {
		name      string
		size      string
		wantRatio float64
	}{
		{"landscape_16_9", "640x360", 16.0 / 9.0},
		{"portrait_9_16", "360x640", 9.0 / 16.0},
		{"square_1_1", "480x480", 1.0},
	}

	dur := int64(2000)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vidPath := filepath.Join(tmp, tc.name+".mp4")
			if out, err := exec.Command(proc.FFmpegPath(), "-y", "-v", "error", "-f", "lavfi", "-i", "color=c=blue:s="+tc.size+":d=2", vidPath).CombinedOutput(); err != nil {
				t.Fatalf("gen video %s: %v %s", tc.name, err, string(out))
			}
			sp, frames := proc.generateVideoSprite(ctx, tc.name, vidPath, &dur)
			if sp == "" || frames != SpriteFrameCount || !strings.HasSuffix(sp, SpriteFilenameSuffix) {
				t.Fatalf("unexpected sprite result: path=%q frames=%d", sp, frames)
			}

			f, err := os.Open(sp)
			if err != nil {
				t.Fatal(err)
			}
			cfgImg, _, err := image.DecodeConfig(f)
			f.Close()
			if err != nil {
				t.Fatalf("decode sprite jpeg: %v", err)
			}
			frameW := float64(cfgImg.Width) / float64(frames)
			gotRatio := frameW / float64(cfgImg.Height)
			if math.Abs(gotRatio-tc.wantRatio) > 0.03 {
				t.Fatalf("%s sprite frame ratio = %.4f (%dx%d / %d cols), want %.4f", tc.name, gotRatio, cfgImg.Width, cfgImg.Height, frames, tc.wantRatio)
			}
		})
	}

	// Verify EnsureVideoSprite upgrades a legacy _sprite.jpg attachment to _sprite_v2.jpg.
	portPath := filepath.Join(tmp, "portrait_9_16.mp4")
	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	legacyPath := filepath.Join(storeMgr.DerivedDir, "legacy_sprite.jpg")
	_ = os.WriteFile(legacyPath, []byte("old-v1"), 0o644)

	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Attachments: []db.CreateAttachmentInput{
			{
				Kind:        "video",
				StorageMode: "linked",
				LinkedPath:  portPath,
				Filename:    "portrait.mp4",
				MimeType:    "video/mp4",
				SpritePath:  legacyPath,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	att := item.Attachments[0]
	newPath, frames, err := proc.EnsureVideoSprite(ctx, &att)
	if err != nil {
		t.Fatalf("EnsureVideoSprite: %v", err)
	}
	if !strings.HasSuffix(newPath, SpriteFilenameSuffix) || frames != SpriteFrameCount {
		t.Fatalf("expected upgraded v2 sprite path, got %q (%d frames)", newPath, frames)
	}
	reloaded, err := database.GetAttachment(ctx, att.ID)
	if err != nil || reloaded.SpritePath != newPath || !strings.HasSuffix(reloaded.SpriteURL, "?v=2") {
		t.Fatalf("expected DB updated to v2 sprite, got %+v err=%v", reloaded, err)
	}
}

func TestWaveformFromPCM(t *testing.T) {
	// Pairs of -1, +/-0.5, silence, then half-amplitude and silence.
	raw := []byte{0, 128, 0, 128, 0, 64, 0, 192, 0, 0, 0, 0, 0, 64, 0, 0, 123}
	if got := waveformFromPCM(raw, 4); !slices.Equal(got, []float32{1, .5, .06, .354}) {
		t.Fatalf("unexpected waveform: %v", got)
	}
	if got := waveformFromPCM(make([]byte, 480), 0); got != nil {
		t.Fatalf("expected no waveform for silence, got %v", got)
	}
	if got := waveformFromPCM(raw, 9); got != nil {
		t.Fatalf("expected no waveform for short PCM input, got %v", got)
	}
}
