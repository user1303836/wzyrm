package storage

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
)

func TestLinkedSnapshotReadsOnlyVerifiedBytes(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, base)
	}
	path := filepath.Join(base, "linked.txt")
	if err := os.WriteFile(path, []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	hash, err := HashLinkedFile(ctx, path, 6)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := OpenLinkedSnapshot(ctx, path, 6, hash)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("secret"), 0600); err != nil {
		verified.Close()
		t.Fatal(err)
	}
	got, err := io.ReadAll(verified)
	if closeErr := verified.Close(); err != nil || closeErr != nil || string(got) != "public" {
		t.Fatal(string(got), err, closeErr)
	}
	if file, err := OpenLinkedSnapshot(ctx, path, 6, hash); err != ErrBlobNotFound || file != nil {
		t.Fatal("source changed", file, err)
	}
	if files, err := os.ReadDir(base); err != nil || len(files) != 1 || files[0].Name() != "linked.txt" {
		t.Fatal("snapshot left temporary data", files, err)
	}
}

func TestFileImportHashesTheBytesItActuallyStores(t *testing.T) {
	// A pipe makes the source change between reads deterministically.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	source := "/dev/fd/" + strconv.FormatUint(uint64(r.Fd()), 10)
	if _, err := os.Stat(source); err != nil {
		w.Close()
		t.Skip("file descriptors are not exposed as paths")
	}
	if _, err := w.WriteString("first take"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	mgr := migrationStore(t)
	hash, size, _, err := mgr.Store.PutFromFile(t.Context(), source, false)
	if err != nil {
		t.Fatal(err)
	}
	path, _ := mgr.Store.LocalPath(hash)
	actual, err := hashFileSHA256(path)
	if err != nil || actual != hash || size != 10 {
		t.Fatalf("published %s as %s (%d bytes): %v", actual, hash, size, err)
	}
}

func TestReingestRepairsCorruptBlobInsteadOfDeduplicatingIt(t *testing.T) {
	mgr := migrationStore(t)
	payload := []byte("fresh take")
	ctx := t.Context()
	hash, _, err := mgr.Store.Put(ctx, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	path, _ := mgr.Store.LocalPath(hash)
	for _, method := range []string{"stream", "upload", "file", "clone"} {
		t.Run(method, func(t *testing.T) {
			if err := os.WriteFile(path, []byte("broken mix"), 0o600); err != nil {
				t.Fatal(err)
			}
			src := filepath.Join(t.TempDir(), "take.wav")
			if err := os.WriteFile(src, payload, 0o600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch method {
			case "stream":
				_, _, err = mgr.Store.Put(ctx, bytes.NewReader(payload))
			case "upload":
				_, _, err = mgr.CommitTempFile(ctx, src)
			default:
				_, _, _, err = mgr.Store.PutFromFile(ctx, src, method == "clone")
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("reported success but stored %q (%v)", got, err)
			}
		})
	}
}

func TestLocalStoreDedupCoWAndViews(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Normalize()

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	payload := []byte("hello wzyrm uncompressed lossless audio test payload")
	h1, sz1, err := mgr.Store.Put(ctx, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Put 1: %v", err)
	}
	h2, sz2, err := mgr.Store.Put(ctx, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Put 2: %v", err)
	}
	if h1 != h2 || sz1 != sz2 || sz1 != int64(len(payload)) {
		t.Fatalf("expected identical dedup hash/size, got %s/%d vs %s/%d", h1, sz1, h2, sz2)
	}

	// Test PutFromFile with CoW on local filesystem
	srcFile := filepath.Join(tmp, "raw_clip.wav")
	srcContent := []byte("RIFF....WAVEfmt test local file for cow clone")
	if err := os.WriteFile(srcFile, srcContent, 0o644); err != nil {
		t.Fatalf("write srcFile: %v", err)
	}
	hc, szc, mode, err := mgr.Store.PutFromFile(ctx, srcFile, true)
	if err != nil {
		t.Fatalf("PutFromFile: %v", err)
	}
	if szc != int64(len(srcContent)) || (mode != "cow_clone" && mode != "managed") {
		t.Fatalf("unexpected PutFromFile result: hash=%s size=%d mode=%s", hc, szc, mode)
	}

	// Remove original file and verify blob still reads cleanly (CoW safety!)
	if err := os.Remove(srcFile); err != nil {
		t.Fatalf("remove srcFile: %v", err)
	}
	rsc, szRead, err := mgr.Store.Open(ctx, hc)
	if err != nil {
		t.Fatalf("Open after removing original: %v", err)
	}
	got, _ := io.ReadAll(rsc)
	rsc.Close()
	if szRead != int64(len(srcContent)) || !bytes.Equal(got, srcContent) {
		t.Fatalf("blob mismatch after removing original")
	}

	if err := mgr.EnsureViewSymlink("audio", mode, hc, "", "synth bounce.wav", time.Now()); err != nil {
		t.Fatal(err)
	}
	if mgr.ViewsEnabled() {
		entries, err := os.ReadDir(filepath.Join(cfg.ViewsDir(), "audio"))
		if err != nil || len(entries) != 1 || entries[0].Type()&os.ModeSymlink == 0 {
			t.Fatalf("expected 1 symlink in views/audio, got err=%v entries=%v", err, entries)
		}
	}

	// Test linked offline detection
	if mgr.CheckLinkedOnline(filepath.Join(tmp, "does-not-exist.mov")) {
		t.Fatalf("expected missing linked path to be offline")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestS3StoreRoundTripAndReadThroughCache(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	objects := make(map[string][]byte)

	mockTransport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		resp := &http.Response{Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(nil))}
		if r.Header.Get("Authorization") == "" || r.Header.Get("x-amz-date") == "" {
			resp.StatusCode = http.StatusForbidden
			return resp, nil
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = b
			resp.StatusCode = http.StatusOK
		case http.MethodHead:
			b, ok := objects[r.URL.Path]
			if !ok {
				resp.StatusCode = http.StatusNotFound
				return resp, nil
			}
			resp.Header.Set("Content-Length", strconv.Itoa(len(b)))
			resp.StatusCode = http.StatusOK
		case http.MethodGet:
			b, ok := objects[r.URL.Path]
			if !ok {
				resp.StatusCode = http.StatusNotFound
				return resp, nil
			}
			resp.StatusCode = http.StatusOK
			resp.Body = io.NopCloser(bytes.NewReader(b))
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			resp.StatusCode = http.StatusNoContent
		}
		return resp, nil
	})

	tmp := t.TempDir()
	localCache, err := NewLocalStore(filepath.Join(tmp, "blobs"), filepath.Join(tmp, "tmp"))
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	s3Store, err := NewS3Store(config.S3Config{
		Endpoint:        "https://r2.example.invalid",
		Region:          "auto",
		Bucket:          "wzyrm-test",
		Prefix:          "blobs/",
		AccessKeyID:     "test-ak",
		SecretAccessKey: "test-sk",
		ForcePathStyle:  true,
	}, localCache)
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	s3Store.client = &http.Client{Transport: mockTransport}

	data := []byte("remote r2 durable payload")
	hash, sz, err := s3Store.Put(ctx, bytes.NewReader(data))
	if err != nil || sz != int64(len(data)) {
		t.Fatalf("S3 Put: %v (sz=%d)", err, sz)
	}

	// Evict from local cache and verify S3Store transparently fetches back from remote
	if err := localCache.Delete(ctx, hash); err != nil {
		t.Fatalf("evict local cache: %v", err)
	}
	rsc, gotSize, err := s3Store.Open(ctx, hash)
	if err != nil {
		t.Fatalf("S3 Open read-through: %v", err)
	}
	got, _ := io.ReadAll(rsc)
	rsc.Close()
	if gotSize != int64(len(data)) || !bytes.Equal(got, data) {
		t.Fatalf("read-through mismatch: got %q", string(got))
	}

	t.Run("truncated remote", func(t *testing.T) {
		for key := range objects {
			objects[key] = data[:3]
		}
		if err := localCache.Delete(ctx, hash); err != nil {
			t.Fatal(err)
		}
		if file, _, err := s3Store.Open(ctx, hash); err == nil {
			file.Close()
			t.Fatal("accepted a truncated object")
		}
		if n, size, err := localCache.Stats(); err != nil || n != 0 {
			t.Errorf("cached damaged response: %d blobs, %d bytes, %v", n, size, err)
		}
		if _, _, err := s3Store.Put(ctx, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		for _, remote := range objects {
			if !bytes.Equal(remote, data) {
				t.Errorf("re-upload left truncated object on remote: %q", remote)
			}
		}
	})

	mu.Lock()
	for key := range objects {
		objects[key] = bytes.Repeat([]byte{'?'}, len(data))
	}
	mu.Unlock()
	staged := filepath.Join(tmp, "recovered")
	if err := os.WriteFile(staged, data, 0600); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{activeStore: s3Store, Local: localCache}
	if err := manager.RestoreOriginal(ctx, staged, hash, sz); err != nil {
		t.Fatal(err)
	}
	if err := localCache.Delete(ctx, hash); err != nil {
		t.Fatal(err)
	}
	original, _, err := s3Store.Open(ctx, hash)
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := io.ReadAll(original)
	original.Close()
	if err != nil || !bytes.Equal(recovered, data) {
		t.Fatal("recovery trusted a damaged remote object")
	}
}

func TestLocalStatsInvalidation(t *testing.T) {
	root := t.TempDir()
	store, err := NewLocalStore(filepath.Join(root, "blobs"), filepath.Join(root, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(refresh bool, n, size int64) {
		t.Helper()
		count, total, err := store.CachedStats(refresh)
		if err != nil || count != n || total != size {
			t.Fatalf("got %d blobs, %d bytes, %v, want %d blobs, %d bytes", count, total, err, n, size)
		}
	}
	check(false, 0, 0)
	ctx := context.Background()
	hash, _, err := store.Put(ctx, bytes.NewBufferString("one"))
	if err != nil {
		t.Fatal(err)
	}
	check(false, 1, 3)
	if _, _, err := store.Put(ctx, bytes.NewBufferString("one")); err != nil {
		t.Fatal(err)
	}
	check(false, 1, 3)
	src := filepath.Join(root, "source")
	if err := os.WriteFile(src, []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.PutFromFile(ctx, src, true); err != nil {
		t.Fatal(err)
	}
	check(false, 2, 6)
	if err := os.WriteFile(src, []byte("three"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CommitTempFile(src); err != nil {
		t.Fatal(err)
	}
	check(false, 3, 11)
	if err := store.Delete(ctx, hash); err != nil {
		t.Fatal(err)
	}
	check(false, 2, 8)

	external, _ := store.BlobPath(hash)
	if err := os.WriteFile(external, []byte("one"), 0600); err != nil {
		t.Fatal(err)
	}
	check(false, 2, 8)
	check(true, 3, 11)
	if err := os.Remove(external); err != nil {
		t.Fatal(err)
	}
	store.statsAt = time.Now().Add(-time.Minute)
	check(false, 2, 8)
}

func TestRetryRemoteUploadAfterTemporaryFailure(t *testing.T) {
	dir := t.TempDir()
	cache, err := NewLocalStore(filepath.Join(dir, "cache"), filepath.Join(dir, "tmp"))
	if err != nil {
		t.Fatal(err)
	}
	remote, err := NewS3Store(config.S3Config{Endpoint: "https://remote.invalid", Bucket: "test", AccessKeyID: "test", SecretAccessKey: "test"}, cache)
	if err != nil {
		t.Fatal(err)
	}
	mgr := &Manager{activeStore: remote}
	attempts := 0
	remote.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		code := http.StatusNotFound
		if r.Method == http.MethodPut {
			attempts++
			code = http.StatusServiceUnavailable
			if attempts > 1 {
				code = http.StatusOK
			}
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: http.NoBody}, nil
	})}
	source := filepath.Join(dir, "upload")
	data := []byte("retry my uploaded file")
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.CommitTempFile(t.Context(), source); err == nil {
		t.Fatal("expected remote error")
	}
	if b, err := os.ReadFile(source); err != nil || !bytes.Equal(b, data) {
		t.Fatalf("lost upload before retry: %v", err)
	}
	hash, size, err := mgr.CommitTempFile(t.Context(), source)
	if err != nil || hash == "" || size != int64(len(data)) || attempts != 2 {
		t.Fatalf("retry failed: %v %d %q %d", err, attempts, hash, size)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatal("did not release completed temp file", err)
	}
}
