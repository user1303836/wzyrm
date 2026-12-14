package media

import (
	"image"
	"image/color"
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
