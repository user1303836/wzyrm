package media

import (
	"encoding/binary"
	"io"
	"math"
	"slices"
)

// AIFFPreview exposes integer PCM as a seekable WAV for browsers without AIFF
// playback. Byte ranges only read the requested samples from the original.
func AIFFPreview(src io.ReaderAt, size int64) (io.ReadSeeker, error) {
	be := binary.BigEndian
	var form [12]byte
	if _, err := src.ReadAt(form[:], 0); err != nil || string(form[:4]) != "FORM" {
		return nil, ErrUnprocessableMedia
	}
	format := string(form[8:])
	end := 8 + int64(be.Uint32(form[4:]))
	if end > size || (format != "AIFF" && format != "AIFC") {
		return nil, ErrUnprocessableMedia
	}
	var channels, frames, bits, rate, data, length int64
	little := false
	var chunk [8]byte
	for pos, count := int64(12), 0; pos < end; count++ {
		if pos+8 > end || count >= 1024 {
			return nil, ErrUnprocessableMedia
		}
		if _, err := src.ReadAt(chunk[:], pos); err != nil {
			return nil, err
		}
		pos += 8
		n := int64(be.Uint32(chunk[4:]))
		if pos+n+n%2 > end {
			return nil, ErrUnprocessableMedia
		}
		switch string(chunk[:4]) {
		case "COMM":
			var comm [22]byte
			if rate != 0 || n < 18 || format == "AIFC" && n < 22 {
				return nil, ErrUnprocessableMedia
			}
			if _, err := src.ReadAt(comm[:min(n, 22)], pos); err != nil {
				return nil, err
			}
			if format == "AIFC" {
				switch string(comm[18:]) {
				case "sowt":
					little = true
				case "NONE", "twos":
				default:
					return nil, ErrUnprocessableMedia
				}
			}
			channels = int64(be.Uint16(comm[:]))
			frames = int64(be.Uint32(comm[2:]))
			bits = int64(be.Uint16(comm[6:]))
			// AIFF rates use an 80-bit float with an explicit leading bit.
			if comm[10]&0x80 == 0 {
				return nil, ErrUnprocessableMedia
			}
			exponent := int(be.Uint16(comm[8:])) - 16383 - 63
			hz := math.Ldexp(float64(be.Uint64(comm[10:])), exponent)
			if hz < 1 || hz > 768000 || channels < 1 || channels > 8 || bits < 8 || bits > 32 || bits%8 != 0 {
				return nil, ErrUnprocessableMedia
			}
			rate = int64(math.Round(hz))
		case "SSND":
			var offset [4]byte
			if data != 0 || n < 8 {
				return nil, ErrUnprocessableMedia
			}
			if _, err := src.ReadAt(offset[:], pos); err != nil {
				return nil, err
			}
			skip := 8 + int64(be.Uint32(offset[:]))
			data, length = pos+skip, n-skip
		}
		pos += n + n%2
	}
	align := channels * (bits / 8)
	total := frames * align
	if total <= 0 || total > length || total > math.MaxUint32-37 {
		return nil, ErrUnprocessableMedia
	}
	w := &pcmWave{samples: io.NewSectionReader(src, data, total), width: int(bits / 8), little: little}
	le := binary.LittleEndian
	h := w.header[:]
	copy(h, "RIFF")
	le.PutUint32(h[4:], uint32(36+total+total%2))
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 16)
	le.PutUint16(h[20:], 1)
	le.PutUint16(h[22:], uint16(channels))
	le.PutUint32(h[24:], uint32(rate))
	le.PutUint32(h[28:], uint32(rate*align))
	le.PutUint16(h[32:], uint16(align))
	le.PutUint16(h[34:], uint16(bits))
	copy(h[36:], "data")
	le.PutUint32(h[40:], uint32(total))
	return io.NewSectionReader(w, 0, 44+total+total%2), nil
}

type pcmWave struct {
	header  [44]byte
	samples *io.SectionReader
	width   int
	little  bool
}

func (w *pcmWave) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, io.EOF
	}
	n := 0
	if off < 44 {
		n = copy(p, w.header[off:])
	}
	pos := off + int64(n) - 44
	// HTTP ranges may start or end inside a sample. Swap complete words
	// before copying the requested portion, including for 24-bit PCM.
	width := w.width
	buf := make([]byte, min(32<<10, len(p))+2*width)
	for n < len(p) && pos < w.samples.Size() {
		skip := int(pos % int64(width))
		start := pos - int64(skip)
		count := int(min(int64(len(p)-n), 32<<10, w.samples.Size()-pos))
		block := buf[:(skip+count+width-1)/width*width]
		if _, err := w.samples.ReadAt(block, start); err != nil {
			return n, err
		}
		if width == 1 {
			for i := range block {
				block[i] ^= 0x80
			}
		} else if !w.little {
			for i := 0; i < len(block); i += width {
				slices.Reverse(block[i : i+width])
			}
		}
		n += copy(p[n:n+count], block[skip:])
		pos += int64(count)
	}
	if n < len(p) && pos == w.samples.Size() && pos%2 != 0 {
		p[n] = 0
		n++
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}
