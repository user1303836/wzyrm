package media

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestVideoClipStreamSelectionAndCleanup(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	store, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	p := NewProcessor(cfg, d, store, events.NewBus())
	if !p.HasFFmpeg() {
		t.Skip("requires ffmpeg and ffprobe")
	}
	ctx := t.Context()
	render := func(args ...string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "source.mp4")
		args = append([]string{"-nostdin", "-v", "error"}, args...)
		if out, err := exec.CommandContext(ctx, p.FFmpegPath(), append(args, path)...).CombinedOutput(); err != nil {
			t.Fatalf("create fixture: %v: %s", err, out)
		}
		return path
	}
	t.Run("silent odd dimensions", func(t *testing.T) {
		video := render("-f", "lavfi", "-i", "testsrc=size=127x95:rate=25:duration=0.2", "-c:v", "libx264", "-pix_fmt", "yuv444p")
		clip, err := p.StageVideoClip(ctx, video, "odd.mov", 160, 600)
		if err != nil {
			t.Fatal(err)
		}
		defer os.Remove(clip.Path)
		meta := p.probeMedia(ctx, clip.Path)
		if clip.EndMs != 200 || !meta.HasVideo || meta.HasAudio || *clip.Width != 128 || *clip.Height != 96 || *clip.DurationMs != 40 {
			t.Fatalf("unexpected last frame: %+v, %+v", clip, meta)
		}
		if _, err := p.StageVideoClip(ctx, video, "odd.mov", 200, 600); !errors.Is(err, ErrInvalidSliceRange) {
			t.Fatalf("expected invalid range: %v", err)
		}
	})
	t.Run("album cover", func(t *testing.T) {
		audio := render("-f", "lavfi", "-i", "sine=frequency=400:duration=1", "-f", "lavfi", "-i", "color=red:s=80x60:d=0.04",
			"-map", "0:a", "-map", "1:v", "-c:a", "aac", "-c:v", "mjpeg", "-disposition:v", "attached_pic")
		if meta := p.probeMedia(ctx, audio); !meta.HasAudio || meta.HasVideo || meta.Width != nil {
			t.Errorf("cover treated as a video track: %+v", meta)
		}
		if _, err := p.StageVideoClip(ctx, audio, "album.mp4", 0, 500); !errors.Is(err, ErrUnprocessableMedia) {
			t.Errorf("expected no video track: %v", err)
		}
		ch, err := d.GetChannel(ctx, "general")
		if err != nil {
			t.Fatal(err)
		}
		item, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{{
			StorageMode: "linked", Filename: "album.mp4", Kind: "video", MimeType: "video/mp4", LinkedPath: audio,
		}}})
		if err != nil {
			t.Fatal(err)
		}
		id := item.Attachments[0].ID
		p.ProcessAttachment(ctx, id)
		att, err := d.GetAttachment(ctx, id)
		if err != nil || att.Kind != "audio" || att.MimeType != "audio/mp4" || att.Metadata["friendly_type"] != "MP4 Audio" || len(att.Waveform) == 0 || needsMediaPreview(att) {
			t.Fatalf("expected complete audio preview, got %+v, %v", att, err)
		}
	})
	if files, err := os.ReadDir(store.TempDir); err != nil || len(files) != 0 {
		t.Fatalf("clip leftovers: %v, %v", files, err)
	}
}

func TestClipFilename(t *testing.T) {
	for raw, want := range map[string]string{
		"../../design v2.mov":         "design v2",
		"C:\\samples\\kick:<one>.mp4": "kick__one_",
		"..":                          "video",
		"demo\r\n.mkv":                "demo__",
	} {
		if got := clipFilename(raw, 120, 230); got != want+"_clip_120-230.mp4" {
			t.Errorf("%q -> %q", raw, got)
		}
	}
}
