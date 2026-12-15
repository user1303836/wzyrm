package media

import (
	"image"
	"image/color"
	"os/exec"
	"path/filepath"
	"testing"
)

func BenchmarkPalette(b *testing.B) {
	bounds := image.Rect(0, 0, 1920, 1080)
	rgba := image.NewRGBA(bounds)
	photo := image.NewYCbCr(bounds, image.YCbCrSubsampleRatio420)
	for y := range bounds.Dy() {
		for x := range bounds.Dx() {
			c := color.RGBA{R: byte(x / 8), G: byte(y / 5), B: byte(x + y), A: 255}
			rgba.SetRGBA(x, y, c)
			l, cb, cr := color.RGBToYCbCr(c.R, c.G, c.B)
			photo.Y[photo.YOffset(x, y)] = l
			i := photo.COffset(x, y)
			photo.Cb[i], photo.Cr[i] = cb, cr
		}
	}
	for _, tc := range []struct {
		name string
		img  image.Image
	}{{"RGBA", rgba}, {"YCbCr", photo}, {"Solid", image.NewGray(bounds)}} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				extractDominantColors(tc.img)
			}
		})
	}
}

func BenchmarkWaveform(b *testing.B) {
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		b.Skip("ffmpeg unavailable")
	}
	input := filepath.Join(b.TempDir(), "tone.wav")
	if err := exec.CommandContext(b.Context(), path, "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=8000:duration=300", input).Run(); err != nil {
		b.Fatal(err)
	}
	p := Processor{tools: FFmpegPaths{FFmpeg: path}}
	ctx := b.Context()
	durationMs := int64(300000)
	b.ReportAllocs()
	for b.Loop() {
		if len(p.computeAudioWaveform(ctx, input, 120, &durationMs)) != 120 {
			b.Fatal("missing waveform")
		}
	}
}

func BenchmarkPCM(b *testing.B) {
	raw := make([]byte, 300*8000*2)
	for i := range raw {
		raw[i] = byte(i)
	}
	b.ReportAllocs()
	for b.Loop() {
		waveformFromPCM(raw, 120)
	}
}
