package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// LocalStore stores content-addressed blobs under <root>/<h[0:2]>/<h[2:4]>/<hash>.
type LocalStore struct {
	Root    string
	TempDir string
	guard   *VolumeGuard

	statsMu      sync.Mutex
	statsDirty   atomic.Bool
	statsAt      time.Time
	blobs, bytes int64
}

func NewLocalStore(root, tempDir string) (*LocalStore, error) {
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return nil, err
	}
	return &LocalStore{Root: root, TempDir: tempDir}, nil
}

// NewLocalStoreGuarded creates a LocalStore backed by a VolumeGuard without creating root if external.
func NewLocalStoreGuarded(root, tempDir string, guard *VolumeGuard) (*LocalStore, error) {
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return nil, err
	}
	if guard == nil || !guard.IsExternal() {
		if err := os.MkdirAll(root, 0o755); err != nil {
			return nil, err
		}
	}
	return &LocalStore{Root: root, TempDir: tempDir, guard: guard}, nil
}

func (l *LocalStore) BackendName() string { return "local" }

func (l *LocalStore) BlobPath(hash string) (string, error) {
	hash = strings.ToLower(strings.TrimSpace(hash))
	if len(hash) != 64 {
		return "", fmt.Errorf("invalid sha256 hash")
	}
	for _, r := range hash {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return "", fmt.Errorf("invalid sha256 hex char")
		}
	}
	return filepath.Join(l.Root, hash[0:2], hash[2:4], hash), nil
}

func (l *LocalStore) LocalPath(hash string) (string, bool) {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return "", false
		}
	}
	p, err := l.BlobPath(hash)
	if err != nil {
		return "", false
	}
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	return p, true
}

func (l *LocalStore) Put(ctx context.Context, r io.Reader) (string, int64, error) {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return "", 0, ErrVolumeOffline
		}
	}
	tmp, err := os.CreateTemp(l.TempDir, "blob-*")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		tmp.Close()
		return "", 0, err
	}
	if err := tmp.Close(); err != nil {
		return "", 0, err
	}

	hashHex := hex.EncodeToString(h.Sum(nil))
	if err := l.commitPreparedTemp(tmpPath, hashHex); err != nil {
		return "", 0, err
	}
	cleanup = false
	return hashHex, n, nil
}

// PutFromFile ingests an existing local file, preferring zero-copy OS CoW clone when allowCoW is true.
func (l *LocalStore) PutFromFile(ctx context.Context, srcPath string, allowCoW bool) (string, int64, string, error) {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return "", 0, "", ErrVolumeOffline
		}
	}
	f, err := os.Open(srcPath)
	if err != nil {
		return "", 0, "", err
	}
	h := sha256.New()
	size, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return "", 0, "", err
	}

	hashHex := hex.EncodeToString(h.Sum(nil))
	dst, err := l.BlobPath(hashHex)
	if err != nil {
		return "", 0, "", err
	}

	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return "", 0, "", ErrVolumeOffline
		}
	}
	if actual, err := hashFileSHA256(dst); err == nil && actual == hashHex {
		// Already stored & deduped
		mode := "managed"
		if allowCoW {
			mode = "cow_clone"
		}
		return hashHex, size, mode, nil
	}

	defer l.statsDirty.Store(true)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", 0, "", err
	}

	if allowCoW {
		if err := cloneFileCoW(srcPath, dst); err == nil {
			return hashHex, size, "cow_clone", nil
		}
	}

	if err := copyFileAtomic(srcPath, dst); err != nil {
		return "", 0, "", err
	}
	return hashHex, size, "managed", nil
}

// CommitTempFile moves a completed upload session temp file into the blob store using its already-known or computed SHA-256.
func (l *LocalStore) CommitTempFile(tempPath string) (string, int64, error) {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return "", 0, ErrVolumeOffline
		}
	}
	f, err := os.Open(tempPath)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	size, err := io.Copy(h, f)
	f.Close()
	if err != nil {
		return "", 0, err
	}
	hashHex := hex.EncodeToString(h.Sum(nil))
	if err := l.commitPreparedTemp(tempPath, hashHex); err != nil {
		return "", 0, err
	}
	return hashHex, size, nil
}

func (l *LocalStore) Open(ctx context.Context, hash string) (ReadSeekCloser, int64, error) {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return nil, 0, ErrVolumeOffline
		}
	}
	p, err := l.BlobPath(hash)
	if err != nil {
		return nil, 0, ErrBlobNotFound
	}
	f, err := os.Open(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, ErrBlobNotFound
		}
		return nil, 0, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

func (l *LocalStore) Stat(ctx context.Context, hash string) (int64, error) {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return 0, ErrVolumeOffline
		}
	}
	p, err := l.BlobPath(hash)
	if err != nil {
		return 0, ErrBlobNotFound
	}
	st, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, ErrBlobNotFound
		}
		return 0, err
	}
	return st.Size(), nil
}

func (l *LocalStore) Delete(ctx context.Context, hash string) error {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return ErrVolumeOffline
		}
	}
	p, err := l.BlobPath(hash)
	if err != nil {
		return nil
	}
	err = os.Remove(p)
	if err == nil {
		l.statsDirty.Store(true)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Stats walks the local blob directory and counts content-addressed blobs and total bytes on disk.
func (l *LocalStore) Stats() (totalBlobs int64, totalBytes int64, err error) {
	return l.CachedStats(true)
}

// CachedStats coalesces status probes. The expiry also picks up out-of-process changes.
func (l *LocalStore) CachedStats(refresh bool) (totalBlobs int64, totalBytes int64, err error) {
	if l == nil || l.Root == "" {
		return 0, 0, nil
	}
	l.statsMu.Lock()
	defer l.statsMu.Unlock()
	if !refresh && !l.statsDirty.Load() && time.Since(l.statsAt) < 3*time.Second {
		return l.blobs, l.bytes, nil
	}
	// A concurrent write during the walk must invalidate its result.
	l.statsDirty.Store(false)
	err = filepath.WalkDir(l.Root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if len(name) != 64 || !isHexString(name) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		totalBlobs++
		totalBytes += info.Size()
		return nil
	})
	if err == nil {
		l.statsAt, l.blobs, l.bytes = time.Now(), totalBlobs, totalBytes
	} else {
		l.statsDirty.Store(true)
	}
	return totalBlobs, totalBytes, err
}

func isHexString(s string) bool {
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

func copyFileAtomic(src, dst string) error {
	sf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sf.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".copy-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, sf); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
