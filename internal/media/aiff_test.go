package media

import (
	"bytes"
	"encoding/binary"
	"io"
	"testing"
)

func TestAIFFPreviewRanges(t *testing.T) {
	be := binary.BigEndian
	chunk := func(name string, b []byte) []byte {
		raw := be.AppendUint32([]byte(name), uint32(len(b)))
		raw = append(raw, b...)
		if len(b)%2 != 0 {
			raw = append(raw, 0)
		}
		return raw
	}
	build := func(width int, codec string, sound []byte) []byte {
		kind := "AIFF"
		if codec != "" {
			kind = "AIFC"
		}
		comm := be.AppendUint32([]byte{0, 1}, uint32(len(sound)/width))
		comm = be.AppendUint16(comm, uint16(width*8))
		comm = append(comm, []byte("\x40\x0e\xbb\x80\x00\x00\x00\x00\x00\x00"+codec)...)
		data := append([]byte(kind), chunk("COMM", comm)...)
		data = append(data, chunk("NAME", []byte("kit"))...)
		// Two bytes of alignment padding before the first sample.
		ssnd := append([]byte{0, 0, 0, 2, 0, 0, 0, 0, 0, 0}, sound...)
		return chunk("FORM", append(data, chunk("SSND", ssnd)...))
	}
	for _, tc := range []struct {
		width            int
		codec, src, want string
	}{
		{1, "", "\x80\x00\x7f", "\x00\x80\xff\x00"},
		{2, "sowt", "1234", "1234"},
		{3, "NONE", "ABCDEF", "CBAFED"},
		{4, "twos", "12345678", "43218765"},
	} {
		b := build(tc.width, tc.codec, []byte(tc.src))
		r, err := AIFFPreview(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Fatal(err)
		}
		wav, err := io.ReadAll(r)
		if err != nil || len(wav) != 44+len(tc.want) || string(wav[44:]) != tc.want || binary.LittleEndian.Uint32(wav[24:]) != 48000 {
			t.Fatalf("width %d, wav %x, err %v", tc.width, wav, err)
		}
		for i := 42; i < len(wav); i++ {
			if _, err := r.Seek(int64(i), io.SeekStart); err != nil {
				t.Fatal(err)
			}
			var sample [1]byte
			if _, err := io.ReadFull(r, sample[:]); err != nil || sample[0] != wav[i] {
				t.Fatalf("byte %d: %x (%v)", i, sample, err)
			}
		}
	}
	bad := build(2, "", []byte("1234"))
	be.PutUint32(bad[22:], 0xffffffff)
	for _, b := range [][]byte{nil, bad, bad[:30], build(2, "fl32", []byte("1234")), build(5, "", []byte("12345"))} {
		if _, err := AIFFPreview(bytes.NewReader(b), int64(len(b))); err == nil {
			t.Fatal("invalid or compressed AIFF accepted")
		}
	}
}
