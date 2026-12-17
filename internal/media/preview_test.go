package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

type countingStore struct {
	storage.BlobStore
	opens atomic.Int32
}

func (s *countingStore) Open(ctx context.Context, hash string) (storage.ReadSeekCloser, int64, error) {
	s.opens.Add(1)
	return s.BlobStore.Open(ctx, hash)
}

func previewProcessor(t *testing.T) (*Processor, *countingStore) {
	t.Helper()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	store, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	counted := &countingStore{BlobStore: store.Store}
	store.Store = counted
	return NewProcessor(cfg, nil, store, nil), counted
}

func putImage(t *testing.T, p *Processor, r io.Reader, mime string) *model.Attachment {
	t.Helper()
	hash, size, err := p.store.Store.Put(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	return &model.Attachment{ID: "proof", Kind: "image", BlobHash: hash, SizeBytes: size, StorageMode: "managed", MimeType: mime}
}

func TestDisplaySingleflightAndCache(t *testing.T) {
	p, store := previewProcessor(t)
	f, err := os.CreateTemp(t.TempDir(), "*.png")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(f, image.NewGray(image.Rect(0, 0, 6000, 3000))); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	a := putImage(t, p, f, "image/png")
	a.SetMediaURLs()
	if a.PreviewURL == "" || a.ThumbURL == "" {
		t.Fatal("a large pending image must not fall back to content")
	}

	const n = 12
	var wg sync.WaitGroup
	var paths [n]string
	for i := range n {
		wg.Go(func() {
			file := *a
			file.ID += string(rune('a' + i))
			path, err := p.DisplayPreview(t.Context(), &file)
			if err != nil {
				t.Error(err)
				return
			}
			paths[i] = path
		})
	}
	wg.Wait()
	path := paths[0]
	for _, got := range paths {
		if got != path || !strings.HasSuffix(got, a.BlobHash+".jpg") {
			t.Fatalf("expected a single content-addressed file: %v", paths)
		}
	}
	if entries, err := os.ReadDir(filepath.Dir(path)); err != nil || len(entries) != 1 {
		t.Fatalf("partial files: %v %v", entries, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds() != image.Rect(0, 0, 2400, 1200) {
		t.Fatalf("invalid display JPEG: %v", err)
	}
	if cached, err := p.DisplayPreview(t.Context(), a); err != nil || cached != path || store.opens.Load() != 1 {
		t.Fatalf("cache miss: %s, %v, %d opens", cached, err, store.opens.Load())
	}
	if err := p.RemoveDisplayPreview(a.BlobHash); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("preview left after purge: %v", err)
	}
}

func TestImageJobLimitsAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := NewProcessor(config.Default(), nil, nil, nil)
		held := make(chan struct{})
		var started atomic.Int32
		var wg sync.WaitGroup
		ctx, cancel := context.WithCancel(t.Context())
		for _, key := range []string{"a", "b", "c"} {
			wg.Go(func() {
				jobCtx := t.Context()
				if key == "c" {
					jobCtx = ctx
				}
				_, err := p.imageJob(jobCtx, key, func() (string, error) {
					started.Add(1)
					<-held
					return "", nil
				})
				if !errors.Is(err, jobCtx.Err()) {
					t.Errorf("%s: %v", key, err)
				}
			})
			synctest.Wait()
		}
		if started.Load() != 2 {
			t.Error("expected exactly two concurrent decodes")
		}
		cancel()
		synctest.Wait()
		close(held)
		wg.Wait()
		if started.Load() != 2 {
			t.Error("canceled queued request ran")
		}
	})
}

func TestSharedPreviewSurvivesCanceledLeader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := NewProcessor(config.Default(), nil, nil, nil)
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			_, err := p.imageJob(ctx, "same", func() (string, error) {
				<-ctx.Done()
				return "", ctx.Err()
			})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("leader: %v", err)
			}
		}()
		synctest.Wait()
		go func() {
			got, err := p.imageJob(t.Context(), "same", func() (string, error) {
				if ctx.Err() == nil {
					t.Error("two jobs ran for one hash")
				}
				return "ready", nil
			})
			if got != "ready" || err != nil {
				t.Errorf("waiter: %q, %v", got, err)
			}
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
	})
}

func TestImageDecodeLimitBeforeAllocation(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	header := buf.Bytes()
	for _, width := range []uint32{8192, 8193} {
		binary.BigEndian.PutUint32(header[16:], width)
		binary.BigEndian.PutUint32(header[20:], 8192)
		binary.BigEndian.PutUint32(header[29:], crc32.ChecksumIEEE(header[12:29]))
		_, err := imageConfig(bytes.NewReader(header))
		if width == 8192 && err != nil || width > 8192 && !errors.Is(err, ErrImageTooLarge) {
			t.Fatalf("width %d: %v", width, err)
		}
	}
}

func TestCanceledImageRead(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	src := strings.NewReader("unread")
	if _, _, err := decodeImage(ctx, src); !errors.Is(err, context.Canceled) || src.Len() != 6 {
		t.Fatalf("canceled read: %v, %d bytes remaining", err, src.Len())
	}
}

func TestDisplayAlphaAndLinkedFreshness(t *testing.T) {
	p, _ := previewProcessor(t)
	img := image.NewNRGBA(image.Rect(0, 0, 3200, 2000))
	img.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 128})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	a := putImage(t, p, bytes.NewReader(buf.Bytes()), "image/png")
	path, err := p.DisplayPreview(t.Context(), a)
	if err != nil || !strings.HasSuffix(path, ".png") {
		t.Fatalf("alpha preview %q: %v", path, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := png.Decode(bytes.NewReader(data))
	if err != nil || result.Bounds() != image.Rect(0, 0, 2400, 1500) {
		t.Fatalf("decode alpha preview: %v", err)
	}
	if _, _, _, alpha := result.At(500, 500).RGBA(); alpha != 0 {
		t.Fatal("transparent area flattened")
	}
	if _, _, _, alpha := result.At(0, 0).RGBA(); alpha == 0 || alpha == 65535 {
		t.Fatal("partial alpha lost")
	}

	a.StorageMode = "linked"
	a.LinkedPath = filepath.Join(t.TempDir(), "linked.png")
	if err := os.WriteFile(a.LinkedPath, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	tmp, err := p.DisplayPreview(t.Context(), a)
	if err != nil || tmp == path || filepath.Dir(tmp) != p.store.TempDir {
		t.Fatalf("linked %q: %v", tmp, err)
	}
	if err := os.Remove(a.LinkedPath); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DisplayPreview(t.Context(), a); !errors.Is(err, storage.ErrSourceOffline) {
		t.Fatalf("linked went offline: %v", err)
	}
}

func TestAnimatedImagesBypassDisplay(t *testing.T) {
	p, _ := previewProcessor(t)
	for mime, header := range map[string]string{
		"image/png":     "\x89PNG\r\n\x1a\n\x00\x00\x00\x08acTL",
		"image/webp":    "RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x02",
		"image/gif":     "GIF89a",
		"image/svg+xml": "<svg/>",
	} {
		a := putImage(t, p, io.MultiReader(strings.NewReader(header), bytes.NewReader(make([]byte, 2<<20))), mime)
		if path, err := p.DisplayPreview(t.Context(), a); err != nil || path != "" {
			t.Errorf("%s: %q %v", mime, path, err)
		}
	}
}

func TestImageOrientation(t *testing.T) {
	exif := []byte("Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	for _, header := range [][]byte{
		{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)},
		append([]byte("\x89PNG\r\n\x1a\n"), 0, 0, 0, byte(len(exif)), 'e', 'X', 'I', 'f'),
		append([]byte("RIFF\x00\x00\x00\x00WEBPEXIF"), byte(len(exif)), 0, 0, 0),
	} {
		r := bytes.NewReader(append(header, exif...))
		if o, animated := imageProperties(r); o != 6 || animated {
			t.Errorf("orientation %d, animated=%v", o, animated)
		}
		if pos, _ := r.Seek(0, io.SeekCurrent); pos != 0 {
			t.Error("not rewound")
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for i := range 6 {
		img.Pix[4*i] = byte('a' + i)
	}
	for i, want := range []string{"abcdef", "cbafed", "fedcba", "defabc", "adbecf", "daebfc", "fcebda", "cfbead"} {
		out := oriented(img, i+1)
		var got []byte
		for j := range 6 {
			got = append(got, out.Pix[j*4])
		}
		if string(got) != want {
			t.Errorf("orientation %d: got %s, want %s", i+1, got, want)
		}
	}
	binary.LittleEndian.PutUint32(exif[10:], 0xffffffff)
	if exifOrientation(exif) != 0 {
		t.Fatal("invalid EXIF offset accepted")
	}
}

func TestDisplayRotatesJPEG(t *testing.T) {
	p, _ := previewProcessor(t)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 3000, 2000)), nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	header := append([]byte{0xff, 0xd8, 0xff, 0xe1, 0, byte(len(exif) + 2)}, exif...)
	a := putImage(t, p, io.MultiReader(bytes.NewReader(header), bytes.NewReader(buf.Bytes()[2:])), "image/jpeg")
	path, err := p.DisplayPreview(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cfg, err := jpeg.DecodeConfig(f)
	if err != nil || cfg.Width != 1600 || cfg.Height != 2400 {
		t.Fatalf("expected portrait preview: %+v %v", cfg, err)
	}
}

func TestDisplayCacheBudget(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.jpg", "b.png", "c.jpg", ".preview-pending.jpg"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("1234"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(dir, "c.jpg")
	pruneDisplays(dir, keep, 8, 10)
	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Fatalf("byte limit: %v", entries)
	}
	pruneDisplays(dir, keep, 100, 1)
	if entries, _ := os.ReadDir(dir); len(entries) != 2 || !previewExists(keep) || !previewExists(filepath.Join(dir, ".preview-pending.jpg")) {
		t.Fatalf("file limit: %v", entries)
	}
}
