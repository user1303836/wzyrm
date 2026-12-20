package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"math"

	"golang.org/x/image/draw"
)

var ErrImageTooLarge = errors.New("image exceeds the preview decode limit")

// IsAVIF checks the major and compatible brands within the file type box.
func IsAVIF(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	boxSize := int(binary.BigEndian.Uint32(head[0:4]))
	if boxSize < 12 {
		return false
	}
	if boxSize > len(head) {
		boxSize = len(head)
	}
	major := string(head[8:12])
	if major == "avif" || major == "avis" {
		return true
	}
	for off := 16; off+4 <= boxSize; off += 4 {
		brand := string(head[off : off+4])
		if brand == "avif" || brand == "avis" {
			return true
		}
	}
	return false
}

type imageReader struct {
	ctx context.Context
	io.Reader
}

func (r imageReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func decodeImage(ctx context.Context, r io.Reader) (image.Image, string, error) {
	img, format, err := image.Decode(imageReader{ctx, r})
	// Some codecs wrap an interrupted read as a corrupt image.
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	return img, format, err
}

func imageConfig(r io.ReadSeeker) (image.Config, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return cfg, err
	}
	// Include square 8K artwork, but bound allocations before the first full decode.
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 65535 || cfg.Height > 65535 || cfg.Width > (8192*8192)/cfg.Height {
		return cfg, ErrImageTooLarge
	}
	_, err = r.Seek(0, io.SeekStart)
	return cfg, err
}

// Read only container headers. Go's still-image decoders discard orientation
// and can silently return just the default frame of an animated PNG.
func imageProperties(r io.ReadSeeker) (orientation int, animated bool) {
	defer r.Seek(0, io.SeekStart)
	var b [12]byte
	read := func(pos int64, dst []byte) bool {
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return false
		}
		_, err := io.ReadFull(r, dst)
		return err == nil
	}
	if !read(0, b[:]) {
		return
	}
	const jpegStart, pngStart, webpStart = 2, 8, 12
	var start int64
	switch {
	case b[0] == 0xff && b[1] == 0xd8:
		start = jpegStart
	case string(b[:8]) == "\x89PNG\r\n\x1a\n":
		start = pngStart
	case string(b[:4]) == "RIFF" && string(b[8:]) == "WEBP":
		start = webpStart
	default:
		return
	}
	pos := start
	for i := 0; i < 256; i++ {
		var data, length int64
		switch start {
		case jpegStart:
			if !read(pos, b[:4]) || b[0] != 0xff || b[1] == 0xda || b[1] == 0xd9 {
				return
			}
			if b[1] == 0xff {
				pos++
				continue
			}
			length = int64(binary.BigEndian.Uint16(b[2:])) - 2
			if length < 0 {
				return
			}
			data = pos + 4
			pos = data + length
			if b[1] != 0xe1 {
				continue
			}
		case pngStart:
			if !read(pos, b[:8]) {
				return
			}
			length = int64(binary.BigEndian.Uint32(b[:4]))
			data = pos + 8
			pos = data + length + 4
			switch string(b[4:8]) {
			case "acTL":
				return orientation, true
			case "IDAT", "IEND":
				return
			case "eXIf":
			default:
				continue
			}
		case webpStart:
			if !read(pos, b[:9]) {
				return
			}
			length = int64(binary.LittleEndian.Uint32(b[4:8]))
			data = pos + 8
			pos = data + length + length%2
			switch string(b[:4]) {
			case "VP8X":
				if b[8]&2 != 0 {
					return orientation, true
				}
				continue
			case "ANIM", "ANMF":
				return orientation, true
			case "EXIF":
			default:
				continue
			}
		}
		exif := make([]byte, min(length, 65536))
		if read(data, exif) {
			if n := exifOrientation(exif); n != 0 {
				orientation = n
			}
		}
	}
	return
}

func exifOrientation(data []byte) int {
	data = bytes.TrimPrefix(data, []byte("Exif\x00\x00"))
	if len(data) < 8 {
		return 0
	}
	var order binary.ByteOrder
	switch string(data[:4]) {
	case "II\x2a\x00":
		order = binary.LittleEndian
	case "MM\x00\x2a":
		order = binary.BigEndian
	default:
		return 0
	}
	offset := order.Uint32(data[4:])
	if offset > uint32(len(data)-2) {
		return 0
	}
	ifd := data[offset:]
	count := int(order.Uint16(ifd))
	for i, p := 0, 2; i < count && p+12 <= len(ifd); i, p = i+1, p+12 {
		tag := ifd[p:]
		if order.Uint16(tag) == 0x112 && order.Uint16(tag[2:]) == 3 && order.Uint32(tag[4:]) == 1 {
			if n := order.Uint16(tag[8:]); n >= 1 && n <= 8 {
				return int(n)
			}
		}
	}
	return 0
}

func oriented(src *image.RGBA, orientation int) *image.RGBA {
	if orientation < 2 || orientation > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if orientation >= 5 {
		w, h = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			sx, sy := x, y
			if orientation == 2 || orientation == 3 || orientation == 6 || orientation == 7 {
				sx = w - 1 - x
			}
			if orientation == 3 || orientation == 4 || orientation == 7 || orientation == 8 {
				sy = h - 1 - y
			}
			if orientation >= 5 {
				sx, sy = sy, sx
			}
			dst.SetRGBA(x, y, src.RGBAAt(sx+src.Rect.Min.X, sy+src.Rect.Min.Y))
		}
	}
	return dst
}

func resizeImage(src image.Image, edge int) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if max(w, h) <= edge {
		if rgba, ok := src.(*image.RGBA); ok {
			return rgba
		}
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), src, src.Bounds().Min, draw.Src)
		return dst
	}
	ratio := float64(edge) / float64(max(w, h))
	width := max(1, int(math.Round(float64(w)*ratio)))
	height := max(1, int(math.Round(float64(h)*ratio)))
	// Halve in stages to antialias without the kernel scaler's 32 bytes per
	// destination column per source row of scratch space.
	for {
		w, h = max(width, w/2), max(height, h/2)
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
		if w == width && h == height {
			return dst
		}
		src = dst
	}
}
