package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// HydrateOfflineBlobs copies and SHA-256-verifies the specified blob hashes into <data_dir>/offline_cache
// so pinned items remain readable, playable, and draggable even when external storage is offline.
func (m *Manager) HydrateOfflineBlobs(ctx context.Context, hashes []string) (int, error) {
	if m == nil || m.OfflineCache == nil {
		return 0, nil
	}
	hydrated := 0
	var firstErr error
	for _, rawHash := range hashes {
		if ctx.Err() != nil {
			return hydrated, ctx.Err()
		}
		hash := strings.ToLower(strings.TrimSpace(rawHash))
		if len(hash) != 64 || !isHexString(hash) {
			continue
		}
		if existing, ok := m.OfflineCache.LocalPath(hash); ok {
			if actual, err := hashFileSHA256(existing); err == nil && actual == hash {
				continue
			}
		}
		// The read router would return the damaged pin we are trying to replace.
		m.mu.RLock()
		store := m.activeStore
		m.mu.RUnlock()
		rsc, _, err := store.Open(ctx, hash)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		tmp, err := os.CreateTemp(m.TempDir, "offline-*")
		if err != nil {
			rsc.Close()
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		tmpPath := tmp.Name()
		h := sha256.New()
		_, copyErr := io.Copy(io.MultiWriter(tmp, h), rsc)
		closeErr := tmp.Close()
		rsc.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tmpPath)
			if firstErr == nil {
				if copyErr != nil {
					firstErr = copyErr
				} else {
					firstErr = closeErr
				}
			}
			continue
		}
		actual := hex.EncodeToString(h.Sum(nil))
		if actual != hash {
			_ = os.Remove(tmpPath)
			if firstErr == nil {
				firstErr = fmt.Errorf("offline cache checksum mismatch for %s", hash[:12])
			}
			continue
		}
		if err := m.OfflineCache.commitPreparedTemp(tmpPath, hash); err != nil {
			_ = os.Remove(tmpPath)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		hydrated++
	}
	return hydrated, firstErr
}

// PruneOfflineCache deletes any cached blobs in offline_cache that are no longer pinned.
func (m *Manager) PruneOfflineCache(keep map[string]bool) int {
	if m == nil || m.OfflineCache == nil {
		return 0
	}
	removed := 0
	_ = filepath.WalkDir(m.OfflineCache.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := strings.ToLower(d.Name())
		if len(name) != 64 || !isHexString(name) {
			return nil
		}
		if !keep[name] {
			if os.Remove(path) == nil {
				removed++
			}
		}
		return nil
	})
	if removed > 0 {
		m.OfflineCache.statsDirty.Store(true)
		pruneEmptySubdirs(m.OfflineCache.Root)
	}
	return removed
}

func (m *Manager) OfflineCacheStats(refresh bool) (blobs, bytes int64) {
	if m == nil || m.OfflineCache == nil {
		return 0, 0
	}
	b, n, _ := m.OfflineCache.CachedStats(refresh)
	return b, n
}
