package importer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
)

func (m *Manager) RollbackBatch(ctx context.Context, batchID, actorID string) (*BatchView, error) {
	m.mu.Lock()
	if len(m.runs) > 0 || len(m.rollingBack) > 0 || m.previewing[batchID] > 0 {
		m.mu.Unlock()
		return nil, ErrBatchRunning
	}
	m.rollingBack[batchID] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.rollingBack, batchID)
		m.mu.Unlock()
	}()

	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	if b.Status == "running" {
		return nil, ErrBatchRunning
	}

	unlockRemoval := m.store.BeginRemoval()
	defer unlockRemoval()

	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	defer cancel()

	res, err := m.db.RollbackImportBatch(ctx, batchID)
	if err != nil {
		// Clean up blobs/derived files orphaned by any chunks committed before the error.
		m.cleanupRollbackMedia(cleanupCtx, &res)
		return nil, err
	}

	m.cleanupRollbackMedia(cleanupCtx, &res)

	// Remove ephemeral staging DB & unreferenced staged archive copies (if any remain).
	m.closeAndRemoveStaging(batchID)
	src := decodeBatchSourceSummary(b.SourceSummaryJSON)
	if src.ArchiveID != "" {
		m.deleteArchiveIfUnreferenced(cleanupCtx, src.ArchiveID, batchID)
	}

	updated, err := m.db.GetImportBatch(cleanupCtx, batchID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	delete(m.rollingBack, batchID)
	m.mu.Unlock()

	view := m.buildBatchView(updated, &res)

	if strings.TrimSpace(actorID) == "" {
		actorID = "import:" + updated.Provider
	}
	if ev, evErr := m.db.AppendEvent(cleanupCtx, "import.rolled_back", actorID, view); evErr == nil && m.bus != nil {
		m.bus.Publish(ev)
	}
	return view, nil
}

func (m *Manager) cleanupUncommittedAttachments(ctx context.Context, attachments [][]db.ImportAttachmentInput) {
	candidates := make(map[string]struct{})
	for _, group := range attachments {
		for _, att := range group {
			if att.StorageMode != "linked" && att.BlobHash != "" {
				candidates[att.BlobHash] = struct{}{}
			}
		}
	}
	if len(candidates) == 0 {
		return
	}
	defer m.store.BeginRemoval()()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	orphans, err := m.db.CollectOrphanImportBlobs(ctx, candidates)
	if err != nil {
		return
	}
	for _, hash := range orphans {
		_ = m.store.Store.Delete(ctx, hash)
	}
}

func (m *Manager) cleanupRollbackMedia(ctx context.Context, res *db.ImportRollbackResult) {
	if res == nil {
		return
	}
	if m.store != nil && m.store.DerivedDir != "" {
		if absDerived, absErr := filepath.Abs(m.store.DerivedDir); absErr == nil {
			for _, p := range res.DerivedPaths {
				if isWithinDir(absDerived, p) {
					_ = os.Remove(p)
				}
			}
			suffixes := append([]string{".jpg", media.SpriteFilenameSuffix}, media.LegacySpriteFilenameSuffixes...)
			for _, attID := range res.DeletedAttachments {
				if filepath.Base(attID) != attID {
					continue
				}
				for _, suffix := range suffixes {
					_ = os.Remove(filepath.Join(absDerived, attID+suffix))
				}
			}
		}
	}

	orphanSet := make(map[string]struct{}, len(res.OrphanBlobHashes))
	for _, hash := range res.OrphanBlobHashes {
		orphanSet[hash] = struct{}{}
		if m.media != nil {
			_ = m.media.RemoveDisplayPreview(hash)
		}
		if m.store != nil && m.store.Store != nil {
			_ = m.store.Store.Delete(ctx, hash)
		}
	}

	if m.store != nil && m.store.ViewsEnabled() && m.store.ViewsDir != "" {
		if len(res.RemovedChannelIDs) > 0 {
			if chs, listErr := m.db.ListChannels(ctx); listErr == nil {
				liveSlugs := make([]string, len(chs))
				for i, ch := range chs {
					liveSlugs[i] = ch.Slug
				}
				m.store.PruneOrphanViewDirs(liveSlugs)
			}
		}
		m.reconcileDeletedRollbackViews(ctx, res.DeletedViews)
		if len(orphanSet) > 0 {
			pruneBrokenViewSymlinks(m.store.ViewsDir)
		}
	}
}

func (m *Manager) reconcileDeletedRollbackViews(ctx context.Context, deleted []db.ViewAttachmentInfo) {
	if m.store == nil || !m.store.ViewsEnabled() || m.store.ViewsDir == "" || len(deleted) == 0 {
		return
	}
	paths := make(map[string]bool)
	hashes := make([]string, 0, len(deleted))
	seenHash := make(map[string]struct{}, len(deleted))
	for _, a := range deleted {
		if a.BlobHash != "" {
			if _, dup := seenHash[a.BlobHash]; !dup {
				seenHash[a.BlobHash] = struct{}{}
				hashes = append(hashes, a.BlobHash)
			}
		}
		if p := m.store.FindViewSymlink(a); p != "" {
			paths[p] = true
		}
	}
	if len(paths) == 0 {
		return
	}
	if len(hashes) > 0 {
		const chunkSize = 500
		for i := 0; i < len(hashes); i += chunkSize {
			end := min(i+chunkSize, len(hashes))
			live, err := m.db.ListLiveViewsForHashes(ctx, hashes[i:end])
			if err != nil {
				return
			}
			for _, a := range live {
				if p := m.store.FindViewSymlink(a); p != "" {
					delete(paths, p)
				}
			}
		}
	}
	for name := range paths {
		if _, err := os.Readlink(name); err == nil {
			_ = os.Remove(name)
		}
	}
}

func isWithinDir(absDir, target string) bool {
	if strings.TrimSpace(target) == "" {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absTarget)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func pruneBrokenViewSymlinks(viewsDir string) {
	entries, err := os.ReadDir(viewsDir)
	if err != nil {
		return
	}
	for _, chDir := range entries {
		if !chDir.IsDir() || strings.HasPrefix(chDir.Name(), ".") {
			continue
		}
		subPath := filepath.Join(viewsDir, chDir.Name())
		files, err := os.ReadDir(subPath)
		if err != nil {
			continue
		}
		for _, f := range files {
			full := filepath.Join(subPath, f.Name())
			linfo, err := os.Lstat(full)
			if err != nil || linfo.Mode()&os.ModeSymlink == 0 {
				continue
			}
			if _, statErr := os.Stat(full); os.IsNotExist(statErr) {
				_ = os.Remove(full)
			}
		}
	}
}
