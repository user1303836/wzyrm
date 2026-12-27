package media

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestFriendlyFileTypeMapping(t *testing.T) {
	cases := []struct {
		ext, mime, want string
	}{
		{"xrns", "application/octet-stream", "Renoise Song"},
		{".ALS", "application/octet-stream", "Ableton Live Set"},
		{"rpp", "", "REAPER Project"},
		{"flp", "", "FL Studio Project"},
		{"logicx", "", "Logic Pro Project"},
		{"psd", "", "Adobe Photoshop Document"},
		{"ai", "", "Adobe Illustrator"},
		{"blend", "", "Blender Scene"},
		{"fig", "", "Figma Design"},
		{"sketch", "", "Sketch Document"},
		{"vst3", "", "VST3 Plugin"},
		{"component", "", "Audio Unit Plugin"},
		{"sf2", "", "SoundFont Bank"},
		{"mid", "", "MIDI Sequence"},
		{"pdf", "application/pdf", "PDF Document"},
		{"xyz99", "application/octet-stream", "XYZ99 File"},
		{"", "audio/wav", "Audio"},
	}
	for _, tc := range cases {
		if got := FriendlyFileType(tc.ext, tc.mime); got != tc.want {
			t.Errorf("FriendlyFileType(%q, %q) = %q, want %q", tc.ext, tc.mime, got, tc.want)
		}
	}
}

func TestPhonePhotoMetadataWithoutDecoder(t *testing.T) {
	for _, ext := range []string{"heic", "heif"} {
		meta := buildImageMetadata(ext, "image/"+ext, "", nil)
		if meta["format"] != strings.ToUpper(ext) || meta["friendly_type"] != strings.ToUpper(ext)+" Image" {
			t.Fatalf("missing phone image information: %+v", meta)
		}
	}
}

func TestProbeMusicTags(t *testing.T) {
	var m probedMedia
	m.readMusicTags(map[string]string{"bpm": "NaN", "KEY": "not a key", "TBPM": "1000"})
	if m.BPM != 0 || m.MusicalKey != "" {
		t.Fatal(m)
	}
	m.readMusicTags(map[string]string{"BpM": " 120.5 BPM", "initialkey": " F#m "})
	if m.BPM != 120.5 || m.MusicalKey != "F#m" {
		t.Fatal(m)
	}
	m.readMusicTags(map[string]string{"TBPM": "95", "tKeY": "Bb minor"})
	meta := buildAudioMetadata("mp3", "audio/mpeg", m)
	if meta["bpm"] != float64(95) || meta["key"] != "Bb minor" {
		t.Fatal(meta)
	}
}

func TestExtractDominantColorsAndImageMetadata(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 120, 90))
	bands := []color.RGBA{
		{R: 220, G: 30, B: 40, A: 255},
		{R: 30, G: 180, B: 75, A: 255},
		{R: 35, G: 90, B: 230, A: 255},
		{R: 240, G: 210, B: 40, A: 255},
	}
	for y := 0; y < 90; y++ {
		for x := 0; x < 120; x++ {
			img.SetRGBA(x, y, bands[(x/30)%len(bands)])
		}
	}

	colors := extractDominantColors(img)
	if len(colors) < 3 || len(colors) > 5 {
		t.Fatalf("expected 3-5 dominant colors, got %d: %v", len(colors), colors)
	}
	hexRe := regexp.MustCompile(`^#[0-9a-f]{6}$`)
	for _, c := range colors {
		if !hexRe.MatchString(c) {
			t.Fatalf("invalid hex swatch %q", c)
		}
	}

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

	pngPath := filepath.Join(t.TempDir(), "palette.png")
	f, err := os.Create(pngPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	att := &model.Attachment{
		ID:          "att_img",
		Kind:        "image",
		StorageMode: "linked",
		LinkedPath:  pngPath,
		Filename:    "palette.png",
		MimeType:    "image/png",
	}
	meta, upd := proc.ExtractAttachmentMetadata(context.Background(), att)
	if hash, ok := meta["dhash"].(string); !ok || len(hash) != 16 {
		t.Errorf("missing 64-bit image hash: %v", meta)
	}
	if meta["format"] != "PNG" || meta["friendly_type"] != "PNG Image" || meta["extension"] != "png" {
		t.Fatalf("unexpected image metadata: %+v", meta)
	}
	if upd.Width == nil || *upd.Width != 120 || upd.Height == nil || *upd.Height != 90 {
		t.Fatalf("expected dimensions 120x90, got %v x %v", upd.Width, upd.Height)
	}
	swatches, _ := meta["dominant_colors"].([]string)
	if len(swatches) < 3 {
		t.Fatalf("expected >=3 dominant_colors, got %+v", meta["dominant_colors"])
	}
}

func TestDifferenceHashUsesAll64BitsAndResistsScaling(t *testing.T) {
	for _, scale := range []int{1, 2, 16} {
		img := image.NewGray(image.Rect(5, 9, 5+9*scale, 9+8*scale))
		for y := 0; y < 8*scale; y++ {
			for x := 0; x < 9*scale; x++ {
				level := x / scale * 25
				if y/scale%2 == 0 {
					level = 255 - level
				}
				img.SetGray(x+5, y+9, color.Gray{Y: uint8(level)})
			}
		}
		if got := differenceHash(img); got != 0xff00ff00ff00ff00 {
			t.Fatalf("scale=%d, hash=%016x", scale, got)
		}
	}
	if got := differenceHash(image.NewGray(image.Rect(0, 0, 1, 1))); got != 0 {
		t.Fatalf("uniform dHash: %016x", got)
	}
}

func TestImageSignatureCopiesCachedPalette(t *testing.T) {
	for _, colors := range []any{[]string{"#112233", "#abcdef"}, []any{"#112233", "#abcdef"}} {
		att := model.Attachment{BlobHash: "photo", Metadata: map[string]any{
			"dhash": "0123456789abcdef", "dominant_colors": colors,
		}}
		var p Processor
		sig := p.ImageSignature(t.Context(), &att)
		if sig.BlobHash != att.BlobHash || sig.DHash != "0123456789abcdef" || !slices.Equal(sig.Colors, []string{"#112233", "#abcdef"}) {
			t.Fatal(sig)
		}
		sig.Colors[0] = "changed"
		if p.ImageSignature(t.Context(), &att).Colors[0] != "#112233" {
			t.Fatal("signature modified the attachment palette")
		}
	}
}

func TestDifferenceHashMatchesGenericPixels(t *testing.T) {
	bounds := image.Rect(-17, 5, 90, 72)
	alpha := image.NewNRGBA(bounds)
	photo := image.NewYCbCr(bounds, image.YCbCrSubsampleRatio420)
	for _, plane := range [][]byte{alpha.Pix, photo.Y, photo.Cb, photo.Cr} {
		for i := range plane {
			plane[i] = byte(37*i + i/23)
		}
	}
	for _, img := range []image.Image{alpha, photo} {
		want := differenceHash(struct{ image.Image }{img})
		if got := differenceHash(img); got != want {
			t.Fatalf("%T: got %016x, want %016x", img, got, want)
		}
	}
}

func TestExtractAttachmentMetadataVideoAndAudioFFprobe(t *testing.T) {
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

	tmp := t.TempDir()
	vidPath := filepath.Join(tmp, "clip.mp4")
	if out, err := exec.Command(proc.FFmpegPath(), "-y", "-v", "error",
		"-f", "lavfi", "-i", "color=c=red:s=320x240:r=30:d=1",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", vidPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("gen mp4: %v %s", err, string(out))
	}

	vMeta, vUpd := proc.ExtractAttachmentMetadata(context.Background(), &model.Attachment{
		ID:          "att_vid",
		Kind:        "video",
		StorageMode: "linked",
		LinkedPath:  vidPath,
		Filename:    "clip.mp4",
		MimeType:    "video/mp4",
	})
	if vMeta["video_codec"] != "H.264" || vMeta["container"] != "MP4" || vMeta["audio_codec"] != "AAC" {
		t.Fatalf("unexpected video metadata: %+v", vMeta)
	}
	if fps, _ := vMeta["fps"].(float64); fps < 29 || fps > 31 {
		t.Fatalf("unexpected fps: %+v", vMeta["fps"])
	}
	if rate, _ := vMeta["frame_rate"].(string); rate != "30/1" {
		t.Fatalf("unexpected frame_rate: %+v", vMeta["frame_rate"])
	}
	if vUpd.Width == nil || *vUpd.Width != 320 || vUpd.Height == nil || *vUpd.Height != 240 {
		t.Fatalf("unexpected video dims: %v x %v", vUpd.Width, vUpd.Height)
	}

	for _, tc := range []struct {
		name     string
		rateArg  string
		wantRate string
		wantFPS  float64
	}{
		{"5fps", "5", "5/1", 5},
		{"24fps", "24", "24/1", 24},
		{"ntsc23976", "24000/1001", "24000/1001", 23.98},
		{"60fps", "60", "60/1", 60},
	} {
		path := filepath.Join(tmp, tc.name+".mp4")
		if out, err := exec.Command(proc.FFmpegPath(), "-y", "-v", "error",
			"-f", "lavfi", "-i", "color=c=blue:s=64x64:r="+tc.rateArg+":d=1",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", path,
		).CombinedOutput(); err != nil {
			t.Fatalf("gen %s: %v %s", tc.name, err, string(out))
		}
		meta, _ := proc.ExtractAttachmentMetadata(context.Background(), &model.Attachment{
			ID: "att_" + tc.name, Kind: "video", StorageMode: "linked",
			LinkedPath: path, Filename: tc.name + ".mp4", MimeType: "video/mp4",
		})
		if gotFPS, _ := meta["fps"].(float64); gotFPS != tc.wantFPS {
			t.Errorf("%s fps = %v, want %v (meta=%+v)", tc.name, gotFPS, tc.wantFPS, meta)
		}
		if gotRate, _ := meta["frame_rate"].(string); gotRate != tc.wantRate {
			t.Errorf("%s frame_rate = %q, want %q (meta=%+v)", tc.name, gotRate, tc.wantRate, meta)
		}
	}

	wavPath := filepath.Join(tmp, "loop.wav")
	if out, err := exec.Command(proc.FFmpegPath(), "-y", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100:duration=1",
		"-ac", "2", "-c:a", "pcm_s16le", wavPath,
	).CombinedOutput(); err != nil {
		t.Fatalf("gen wav: %v %s", err, string(out))
	}

	aMeta, aUpd := proc.ExtractAttachmentMetadata(context.Background(), &model.Attachment{
		ID:          "att_wav",
		Kind:        "audio",
		StorageMode: "linked",
		LinkedPath:  wavPath,
		Filename:    "loop.wav",
		MimeType:    "audio/wav",
	})
	if aMeta["friendly_type"] != "WAV Audio" || aMeta["container"] != "WAV" || aMeta["sample_rate"] != 44100 || aMeta["channels"] != 2 {
		t.Fatalf("unexpected audio metadata: %+v", aMeta)
	}
	if aUpd.SampleRate == nil || *aUpd.SampleRate != 44100 {
		t.Fatalf("expected SampleRate=44100 in update, got %+v", aUpd.SampleRate)
	}
}

func TestPaletteSamplingAndSeparation(t *testing.T) {
	img := image.NewNRGBA(image.Rect(-20, 5, 75, 100))
	if colors := extractDominantColors(img); colors != nil {
		t.Fatalf("transparent image: %v", colors)
	}
	for y := 5; y < 100; y++ {
		for x := -20; x < 75; x++ {
			var c color.NRGBA
			switch {
			case x < 10:
				c = color.NRGBA{R: 255, A: 255}
			case x < 35:
				c = color.NRGBA{R: 224, A: 255}
			case x < 55:
				c = color.NRGBA{G: 255, A: 255}
			case x < 70:
				c = color.NRGBA{B: 255, A: 128}
			default:
				c = color.NRGBA{R: 255, G: 255, A: 127}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	want := []string{"#ff0000", "#00ff00", "#000080"}
	for _, src := range []image.Image{img, struct{ image.Image }{img}} {
		if got := extractDominantColors(src); !slices.Equal(got, want) {
			t.Fatalf("swatches for %T: got %v, want %v", src, got, want)
		}
	}
}

func TestPaletteUsesLastBucket(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 65))
	for k := range 4096 {
		img.SetRGBA(k%64, k/64, color.RGBA{R: byte(k>>8) << 4, G: byte(k>>4) << 4, B: byte(k) << 4, A: 255})
	}
	for x := range 64 {
		img.SetRGBA(x, 64, color.RGBA{R: 240, G: 240, B: 240, A: 255})
	}
	if got := extractDominantColors(img); len(got) != 5 || got[0] != "#f0f0f0" {
		t.Fatalf("full histogram: %v", got)
	}
}
