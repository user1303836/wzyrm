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
	"sort"
	"sync"
)

type ReconnectResult struct {
	Available     bool     `json:"available"`
	VolumeID      string   `json:"volume_id,omitempty"`
	VolumeLabel   string   `json:"volume_label,omitempty"`
	OfflineReason string   `json:"offline_reason,omitempty"`
	FlushedCount  int64    `json:"flushed_count"`
	FlushedBytes  int64    `json:"flushed_bytes"`
	FlushedHashes []string `json:"-"`
	SpooledCount  int64    `json:"spooled_count"`
	SpooledBytes  int64    `json:"spooled_bytes"`
}

// SpoolingStore wraps an external/guarded LocalStore with a local SSD spool directory.
// When the external volume is offline, writes transparently go to the spool and reads check spool first.
type SpoolingStore struct {
	primary *LocalStore
	spool   *LocalStore
	guard   *VolumeGuard
	tempDir string
	flushMu sync.Mutex
}

func NewSpoolingStore(primary, spool *LocalStore, guard *VolumeGuard, tempDir string) *SpoolingStore {
	return &SpoolingStore{
		primary: primary,
		spool:   spool,
		guard:   guard,
		tempDir: tempDir,
	}
}

func (s *SpoolingStore) BackendName() string { return "local" }

func (s *SpoolingStore) Put(ctx context.Context, r io.Reader) (string, int64, error) {
	tmp, err := os.CreateTemp(s.tempDir, "blob-*")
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

	if ok, _ := s.guard.Check(); ok {
		if err := s.primary.commitPreparedTemp(tmpPath, hashHex); err == nil {
			cleanup = false
			return hashHex, n, nil
		} else if !errors.Is(err, ErrVolumeOffline) {
			// If external volume vanished mid-write, re-check and fall through to spool safely.
			if stillOK, _ := s.guard.Check(); stillOK {
				return "", 0, err
			}
		}
	}

	if err := s.spool.commitPreparedTemp(tmpPath, hashHex); err != nil {
		return "", 0, err
	}
	cleanup = false
	return hashHex, n, nil
}

func (s *SpoolingStore) PutFromFile(ctx context.Context, srcPath string, allowCoW bool) (string, int64, string, error) {
	if ok, _ := s.guard.Check(); ok {
		hash, size, mode, err := s.primary.PutFromFile(ctx, srcPath, allowCoW)
		if err == nil {
			return hash, size, mode, nil
		}
		if !errors.Is(err, ErrVolumeOffline) {
			if stillOK, _ := s.guard.Check(); stillOK {
				return "", 0, "", err
			}
		}
	}
	return s.spool.PutFromFile(ctx, srcPath, false)
}

func (s *SpoolingStore) CommitTempFile(ctx context.Context, tempPath string) (string, int64, error) {
	if ok, _ := s.guard.Check(); ok {
		hash, size, err := s.primary.CommitTempFile(tempPath)
		if err == nil {
			return hash, size, nil
		}
		if !errors.Is(err, ErrVolumeOffline) {
			if stillOK, _ := s.guard.Check(); stillOK {
				return "", 0, err
			}
		}
	}
	return s.spool.CommitTempFile(tempPath)
}

func (s *SpoolingStore) Open(ctx context.Context, hash string) (ReadSeekCloser, int64, error) {
	if rsc, size, err := s.spool.Open(ctx, hash); err == nil {
		return rsc, size, nil
	}
	if ok, _ := s.guard.Check(); !ok {
		return nil, 0, ErrVolumeOffline
	}
	return s.primary.Open(ctx, hash)
}

func (s *SpoolingStore) Stat(ctx context.Context, hash string) (int64, error) {
	if size, err := s.spool.Stat(ctx, hash); err == nil {
		return size, nil
	}
	if ok, _ := s.guard.Check(); !ok {
		return 0, ErrVolumeOffline
	}
	return s.primary.Stat(ctx, hash)
}

func (s *SpoolingStore) LocalPath(hash string) (string, bool) {
	if p, ok := s.spool.LocalPath(hash); ok {
		return p, true
	}
	if ok, _ := s.guard.Check(); !ok {
		return "", false
	}
	return s.primary.LocalPath(hash)
}

func (s *SpoolingStore) Delete(ctx context.Context, hash string) error {
	_ = s.spool.Delete(ctx, hash)
	if ok, _ := s.guard.Check(); !ok {
		return nil
	}
	return s.primary.Delete(ctx, hash)
}

func (s *SpoolingStore) SpoolStats(refresh bool) (count, bytes int64) {
	if s == nil || s.spool == nil {
		return 0, 0
	}
	c, b, _ := s.spool.CachedStats(refresh)
	return c, b
}

// FlushSpool verifies the external volume marker and flushes every spooled blob to primary
// with full post-write SHA-256 verification before removing the spool copy.
func (s *SpoolingStore) FlushSpool(ctx context.Context) ReconnectResult {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()

	vid, label, avail, reason := s.guard.Status(true)
	if !avail {
		sc, sb := s.SpoolStats(true)
		return ReconnectResult{
			Available:     false,
			VolumeID:      vid,
			VolumeLabel:   label,
			OfflineReason: reason,
			SpooledCount:  sc,
			SpooledBytes:  sb,
		}
	}

	type spooledBlob struct {
		path string
		hash string
		size int64
	}
	var blobs []spooledBlob
	_ = filepath.WalkDir(s.spool.Root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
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
		blobs = append(blobs, spooledBlob{path: path, hash: name, size: info.Size()})
		return nil
	})
	sort.Slice(blobs, func(i, j int) bool { return blobs[i].hash < blobs[j].hash })

	var flushedHashes []string
	var flushedBytes int64
	for _, b := range blobs {
		if ctx.Err() != nil {
			break
		}
		if ok, r := s.guard.Check(); !ok {
			avail = false
			reason = r
			break
		}
		dst, err := s.primary.BlobPath(b.hash)
		if err != nil {
			continue
		}

		verified := false
		if _, err := os.Stat(dst); err == nil {
			if actual, herr := hashFileSHA256(dst); herr == nil && actual == b.hash {
				verified = true
			}
		}
		if !verified {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				if ok, r := s.guard.Check(); !ok {
					avail = false
					reason = r
					break
				}
				continue
			}
			if err := copyFileAtomic(b.path, dst); err != nil {
				if ok, r := s.guard.Check(); !ok {
					avail = false
					reason = r
					break
				}
				continue
			}
			actual, herr := hashFileSHA256(dst)
			if herr != nil || actual != b.hash {
				_ = os.Remove(dst)
				continue
			}
		}

		if err := os.Remove(b.path); err == nil {
			flushedHashes = append(flushedHashes, b.hash)
			flushedBytes += b.size
			s.primary.statsDirty.Store(true)
			s.spool.statsDirty.Store(true)
		}
	}

	if len(flushedHashes) > 0 {
		pruneEmptySubdirs(s.spool.Root)
	}
	sc, sb := s.SpoolStats(true)
	vid, label, avail, reason = s.guard.Status(false)
	return ReconnectResult{
		Available:     avail,
		VolumeID:      vid,
		VolumeLabel:   label,
		OfflineReason: reason,
		FlushedCount:  int64(len(flushedHashes)),
		FlushedHashes: flushedHashes,
		FlushedBytes:  flushedBytes,
		SpooledCount:  sc,
		SpooledBytes:  sb,
	}
}

type hashBuffer [32 * 1024]byte

var hashBuffers = sync.Pool{New: func() any { return new(hashBuffer) }}

func hashFileSHA256(path string) (string, error) {
	hash, _, err := hashFileWithSize(path)
	return hash, err
}

func hashFileWithSize(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	buf := hashBuffers.Get().(*hashBuffer)
	// Hide File.WriteTo so CopyBuffer uses the borrowed buffer.
	n, err := io.CopyBuffer(h, struct{ io.Reader }{f}, buf[:])
	hashBuffers.Put(buf)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func pruneEmptySubdirs(root string) {
	var dirs []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return nil
	})
	// Remove deepest directories first.
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i])
	}
}

func (l *LocalStore) commitPreparedTemp(tmpPath, hashHex string) error {
	if l.guard != nil {
		if ok, _ := l.guard.Check(); !ok {
			return ErrVolumeOffline
		}
	}
	dst, err := l.BlobPath(hashHex)
	if err != nil {
		return err
	}
	if actual, err := hashFileSHA256(dst); err == nil && actual == hashHex {
		_ = os.Remove(tmpPath)
		return nil
	}
	defer l.statsDirty.Store(true)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		if err := copyFileAtomic(tmpPath, dst); err != nil {
			return fmt.Errorf("commit blob: %w", err)
		}
		_ = os.Remove(tmpPath)
	}
	return nil
}
