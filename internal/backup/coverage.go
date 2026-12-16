package backup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

type Review struct {
	Coverage
	Host                string `json:"host"`
	LibraryID           string `json:"library_id"`
	LibraryName         string `json:"library_name"`
	EstimatedBytes      int64  `json:"estimated_bytes"`
	AvailableBytes      *int64 `json:"available_bytes,omitempty"`
	SameVolumeAsStorage bool   `json:"same_volume_as_storage"`
	SyncedFolder        bool   `json:"synced_folder"`
	Account             string `json:"account,omitempty"`
	Destination         string `json:"destination,omitempty"`
	ReviewID            string `json:"review_id,omitempty"`
	LegacyAvailable     bool   `json:"legacy_available"`
}

func (m *Manager) Review(ctx context.Context, req Setup) (Review, error) {
	view := Review{Host: hostName()}
	view.LibraryName = view.Host
	var err error
	view.LibraryID, err = m.db.LibraryID(ctx)
	if err != nil {
		return view, errState
	}
	if req.Provider == folder {
		path, err := m.checkFolder(req.Destination)
		if err != nil {
			return view, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return view, errFolder
		}
		view.Destination, view.ReviewID = path, randomID()
		m.mu.Lock()
		for id, review := range m.folders {
			if time.Now().After(review.expires) || len(m.folders) >= 64 {
				delete(m.folders, id)
			}
		}
		m.folders[view.ReviewID] = folderReview{info: info, expires: time.Now().Add(time.Hour)}
		m.mu.Unlock()
		_, err = readManifest(ResolveBackupRoot(path))
		view.LegacyAvailable = err == nil
		if n, ok := m.diskFree(path); ok {
			view.AvailableBytes = &n
		}
		view.SameVolumeAsStorage = m.sameVolume(path)
		view.SyncedFolder = req.SyncedFolder || syncedFolder(path)
	} else if req.ConnectionID != "" {
		cloud, err := m.oauth.connection(req.ConnectionID, req.Provider)
		if err != nil {
			return view, err
		}
		view.Account, view.AvailableBytes = cloud.Account, cloud.Free
	} else if c := m.GetConfig(ctx); c.Provider != req.Provider || c.KeyID == "" {
		return view, errSetup
	} else {
		view.Account = c.Label
	}
	files, err := m.db.BackupContents(ctx)
	if err != nil {
		return view, errSource
	}
	view.Coverage = m.coverage(files, req.IncludeLinkedOriginals)
	view.EstimatedBytes = view.ManagedBytes
	if req.IncludeLinkedOriginals {
		view.EstimatedBytes += view.LinkedBytes
	}
	n, err := m.db.DatabaseBytes(ctx)
	if err != nil {
		return view, errState
	}
	view.EstimatedBytes += n
	return view, nil
}

func (m *Manager) linkedOriginal(path string) (string, os.FileInfo) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(real) {
		return "", nil
	}
	if base, err := filepath.EvalSymlinks(m.cfg.DataDir); err != nil || within(real, filepath.Join(base, "backup-secrets")) {
		return "", nil
	}
	st, err := os.Stat(real)
	if err != nil || !st.Mode().IsRegular() {
		return "", nil
	}
	return real, st
}

func sameOriginal(before, now os.FileInfo) bool {
	return now != nil && os.SameFile(before, now) && now.Size() == before.Size() && now.ModTime().Equal(before.ModTime())
}

// External edits don't advance the library sequence. Recheck each attachment
// before accepting an earlier publication whose acknowledgement was lost.
func (m *Manager) linkedUnchanged(ctx context.Context, p point) bool {
	if p.Coverage.LinkedIncluded == 0 {
		return true
	}
	files, err := m.db.BackupContents(ctx)
	if err != nil || len(files.Linked) != len(p.inv.Linked) || len(files.Linked) != p.Coverage.LinkedIncluded {
		return false
	}
	for _, link := range files.Linked {
		path, before := m.linkedOriginal(link.Path)
		if before == nil {
			return false
		}
		hash, err := storage.HashLinkedFile(ctx, path, before.Size())
		after, _ := os.Stat(link.Path)
		if err != nil || hash != p.inv.Linked[link.ID] || !sameOriginal(before, after) {
			return false
		}
	}
	return true
}

func (m *Manager) coverage(files db.BackupContents, include bool) Coverage {
	c := Coverage{Items: files.Items, Managed: int64(len(files.Managed))}
	for _, f := range files.Managed {
		c.ManagedBytes += f.SizeBytes
	}
	for _, f := range files.Linked {
		_, info := m.linkedOriginal(f.Path)
		n := f.SizeBytes
		if info != nil {
			n = info.Size()
		}
		c.LinkedBytes += n
		switch {
		case !include:
			c.LinkedExcluded++
		case info == nil:
			c.LinkedUnavailable++
		default:
			c.LinkedIncluded++
		}
	}
	return c
}

func (m *Manager) prepare(ctx context.Context, path string, c BackupConfig, repo *repository, rec *statusRecord) (inventory, error) {
	var inv inventory
	if err := db.SnapshotForBackup(ctx, m.cfg.DBPath(), path); err != nil {
		return inv, errSnapshot
	}
	files, err := db.SnapshotContents(ctx, path)
	if err != nil {
		return inv, errSnapshot
	}
	coverage := m.coverage(files, c.IncludeLinkedOriginals)
	inv.Seq = files.Seq
	rec.Coverage = coverage
	if coverage.LinkedUnavailable > 0 {
		return inv, errLinked
	}
	var complete int64
	total := coverage.ManagedBytes
	if c.IncludeLinkedOriginals {
		total += coverage.LinkedBytes
	}
	inv.Originals = make(map[string]fileRecord, len(files.Managed))
	linked := make(map[string]db.ManagedBlobInfo)
	progress := func(n int64) {
		complete += n
		m.advance("originals", complete, total)
	}
	progress(0)
	if c.IncludeLinkedOriginals {
		inv.Linked = make(map[string]string, len(files.Linked))
		for _, link := range files.Linked {
			path, before := m.linkedOriginal(link.Path)
			if before == nil {
				return inv, missingLink(rec)
			}
			f, err := os.Open(path)
			if err != nil {
				return inv, missingLink(rec)
			}
			opened, _ := f.Stat()
			if !sameOriginal(before, opened) {
				f.Close()
				return inv, missingLink(rec)
			}
			record, err := repo.upload(ctx, "b", f, before.Size(), progress)
			// Editors can atomically replace the path while the old file stays open.
			after, _ := os.Stat(link.Path)
			f.Close()
			if errors.Is(err, errSource) || !sameOriginal(before, after) {
				return inv, missingLink(rec)
			}
			if err != nil {
				return inv, err
			}
			linked[link.ID] = db.ManagedBlobInfo{Hash: record.Sum, SizeBytes: record.Size}
			inv.Linked[link.ID] = record.Sum
			inv.Originals[record.Sum] = record
		}
	}
	// Link previews with no attachment are disposable when absent, but preserve
	// cached artwork for archived pages that may no longer be reachable.
	var unavailable []string
	for _, hash := range files.LinkImages {
		if _, included := inv.Originals[hash]; included {
			continue
		}
		files.Managed = append(files.Managed, db.ManagedBlobInfo{Hash: hash, SizeBytes: -1})
	}
	for _, file := range files.Managed {
		if err := ctx.Err(); err != nil {
			return inv, err
		}
		preview := file.SizeBytes == -1
		if !hashID.MatchString(file.Hash) {
			if preview {
				unavailable = append(unavailable, file.Hash)
				continue
			}
			return inv, errSource
		}
		if record, ok := repo.known[file.Hash]; ok && (preview || record.Size == file.SizeBytes) && repo.unchanged("b", record) {
			inv.Originals[file.Hash] = record
			if !preview {
				progress(record.Size)
			}
			continue
		}
		f, n, err := m.store.Store.Open(ctx, file.Hash)
		if err != nil {
			if preview {
				unavailable = append(unavailable, file.Hash)
				continue
			}
			return inv, errSource
		}
		onRead := progress
		if preview {
			onRead = nil
		}
		record, err := repo.upload(ctx, "b", f, n, onRead)
		f.Close()
		if err != nil {
			return inv, err
		}
		if record.Sum != file.Hash || !preview && record.Size != file.SizeBytes {
			return inv, errSource
		}
		inv.Originals[file.Hash] = record
	}
	m.advance("snapshot", 0, 0)
	if err := db.PrepareBackup(ctx, path, linked, unavailable); err != nil {
		return inv, errSnapshot
	}
	if id, err := db.CheckSnapshotIntegrity(ctx, path); err != nil || id != c.LibraryID {
		return inv, errSnapshot
	}
	snap, err := os.Open(path)
	if err != nil {
		return inv, errSnapshot
	}
	defer snap.Close()
	st, err := snap.Stat()
	if err != nil {
		return inv, errSnapshot
	}
	inv.Database, err = repo.upload(ctx, "s", snap, st.Size(), nil)
	return inv, err
}

func missingLink(rec *statusRecord) error {
	rec.Coverage.LinkedUnavailable++
	rec.Coverage.LinkedIncluded--
	return errLinked
}
