package backup

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

type Source struct {
	Provider     string `json:"provider"`
	Path         string `json:"path"`
	ConnectionID string `json:"connection_id"`
	RecoveryKey  string `json:"recovery_key"`
	Active       bool   `json:"active"`
	Legacy       bool   `json:"legacy"`
}

type SnapshotInfo struct {
	Filename      string    `json:"filename"`
	CreatedAt     time.Time `json:"created_at"`
	LibraryName   string    `json:"library_name"`
	SizeBytes     int64     `json:"size_bytes"`
	BlobCount     int64     `json:"blob_count"`
	TotalBytes    int64     `json:"total_bytes"`
	RequiredBytes int64     `json:"required_bytes"`
	Coverage      Coverage  `json:"coverage"`
}

type InspectResult struct {
	existingBytes   int64
	Found           bool              `json:"found"`
	Path            string            `json:"path"`
	LibraryID       string            `json:"library_id,omitempty"`
	LibraryName     string            `json:"library_name,omitempty"`
	Encrypted       bool              `json:"encrypted"`
	Locked          bool              `json:"locked"`
	LegacyAvailable bool              `json:"legacy_available"`
	Target          db.RecoveryTarget `json:"target"`
	AvailableBytes  *int64            `json:"available_bytes,omitempty"`
	Snapshots       []SnapshotInfo    `json:"snapshots"`
	BlobCount       int64             `json:"blob_count"`
	TotalBytes      int64             `json:"total_bytes"`
	Warning         string            `json:"warning,omitempty"`
	Error           string            `json:"error,omitempty"`
}

type RestoreRequest struct {
	Source
	LibraryID      string             `json:"library_id"`
	Snapshot       string             `json:"snapshot"`
	ConfirmReplace bool               `json:"confirm_replace"`
	Target         *db.RecoveryTarget `json:"target,omitempty"`
}

type RestoreResult struct {
	OK                bool   `json:"ok"`
	LibraryID         string `json:"library_id"`
	RestoredBlobs     int64  `json:"restored_blobs"`
	Snapshot          string `json:"snapshot"`
	VerificationLevel string `json:"verification_level"`
	SafetyCopy        string `json:"safety_copy"`
}

func (m *Manager) Inspect(ctx context.Context, rawPath string) InspectResult {
	return m.InspectSource(ctx, Source{Path: rawPath})
}

func (m *Manager) InspectSource(ctx context.Context, src Source) InspectResult {
	res := InspectResult{Snapshots: []SnapshotInfo{}}
	ctx, done, err := m.begin(ctx, "inspecting")
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer done()
	repo, _, err := m.inspect(ctx, src, &res)
	if repo != nil {
		repo.close()
	}
	if err != nil {
		res.Error = err.Error()
	}
	return res
}

func (m *Manager) inspect(ctx context.Context, src Source, res *InspectResult) (*repository, []point, error) {
	target, err := m.db.RecoveryTarget(ctx)
	if err != nil {
		return nil, nil, errState
	}
	res.Target = target
	res.existingBytes, err = m.db.DatabaseBytes(ctx)
	if err != nil {
		return nil, nil, errState
	}
	if n, ok := m.diskFree(m.cfg.TempDir()); ok {
		res.AvailableBytes = &n
	}
	var repo *repository
	var points []point
	if src.Active {
		c := m.GetConfig(ctx)
		src.Provider, src.Path = c.Provider, c.Destination
		if c.KeyID != "" && !src.Legacy {
			if src.RecoveryKey != "" {
				key, err := parseKey(src.RecoveryKey)
				if err != nil || key.id != c.KeyID {
					return nil, nil, errKey
				}
			}
			repo, err = m.active(ctx, c, false, false)
			if err != nil {
				return nil, nil, err
			}
		} else if !c.LegacyAvailable {
			return nil, nil, errSetup
		}
	}
	if src.Provider == "" || src.Provider == folder {
		path, err := m.checkFolder(src.Path)
		if err != nil {
			if repo != nil {
				repo.close()
			}
			return nil, nil, err
		}
		res.Path = ResolveBackupRoot(path)
		_, err = readManifest(res.Path)
		res.LegacyAvailable = err == nil
		if st, err := os.Stat(filepath.Join(res.Path, "encrypted")); err == nil && st.IsDir() && !src.Legacy {
			res.Encrypted = true
		} else if repo == nil && src.RecoveryKey == "" {
			if err := m.inspectLegacy(ctx, res.Path, res); err != nil {
				return nil, nil, err
			}
		} else if repo == nil {
			return nil, nil, errKey
		}
	} else {
		res.Encrypted = true
	}
	if res.Encrypted {
		if repo == nil {
			if strings.TrimSpace(src.RecoveryKey) == "" {
				res.Locked = true
				return nil, nil, nil
			}
			key, err := parseKey(src.RecoveryKey)
			if err != nil {
				return nil, nil, err
			}
			var dest Destination
			if res.Path != "" {
				dest, err = openFolder(res.Path, "")
			} else {
				cloud, e := m.oauth.connection(src.ConnectionID, src.Provider)
				if e != nil {
					return nil, nil, e
				}
				dest, err = m.oauth.destination(ctx, cloud, false, func(c cloudAccount) error {
					return m.oauth.update(src.ConnectionID, c)
				})
			}
			if err != nil {
				return nil, nil, err
			}
			repo, err = openRepository(ctx, dest, key, "", "")
			if err != nil {
				return nil, nil, err
			}
		}
		var damaged bool
		points, damaged, err = repo.points(ctx)
		if err != nil {
			return repo, nil, err
		}
		if damaged {
			res.Warning = "A damaged recovery point could not be opened."
		}
		if len(points) == 0 {
			if damaged {
				return repo, nil, errIntegrity
			}
			return repo, nil, errKey
		}
		res.LibraryID, res.LibraryName = points[0].LibraryID, points[0].LibraryName
		for _, p := range points {
			res.Snapshots = append(res.Snapshots, SnapshotInfo{Filename: p.LatestSnapshot, CreatedAt: p.CreatedAt,
				LibraryName: p.LibraryName, SizeBytes: p.DBSize, BlobCount: p.BlobCount, TotalBytes: p.TotalBytes,
				RequiredBytes: m.required(p.DBSize, p.TotalBytes, res.existingBytes), Coverage: p.Coverage})
		}
	}
	res.Found = len(res.Snapshots) > 0
	if res.Found {
		res.BlobCount, res.TotalBytes = res.Snapshots[0].BlobCount, res.Snapshots[0].TotalBytes
	}
	return repo, points, nil
}

func (m *Manager) required(snapshot, originals, existing int64) int64 {
	// Staging, safety snapshot, database replacement/WAL and managed copies.
	if snapshot < 0 || originals < 0 || snapshot > math.MaxInt64/16 || originals > math.MaxInt64/4 || existing > math.MaxInt64/16 {
		return math.MaxInt64
	}
	need := originals + 3*snapshot + 2*existing + 8<<20
	if m.store.Store.BackendName() == "s3" || storage.SameFilesystem(m.cfg.TempDir(), m.store.CurrentBlobDir()) {
		need += originals
	}
	return need
}

func (m *Manager) capacity(s SnapshotInfo) error {
	if n, ok := m.diskFree(m.cfg.TempDir()); !ok || n < s.RequiredBytes {
		return errSpace
	}
	if m.store.Store.BackendName() != "s3" {
		if m.store.IsExternal() && !m.store.VolumeStatus(true).Available {
			return errSource
		}
		if n, ok := m.diskFree(m.store.CurrentBlobDir()); !ok || n < s.TotalBytes {
			return errSpace
		}
	}
	return nil
}

func stage(path string, write func(io.Writer) error) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return errSpace
	}
	err = write(f)
	if closeErr := f.Close(); err == nil && closeErr != nil {
		return errSpace
	}
	return err
}

func checkSnapshot(ctx context.Context, path, libraryID string, originals map[string]fileRecord) ([]db.ManagedBlobInfo, error) {
	id, err := db.CheckSnapshotIntegrity(ctx, path)
	if err != nil || id != libraryID || id == "" {
		return nil, errSnapshot
	}
	files, err := db.SnapshotContents(ctx, path)
	if err != nil {
		return nil, errSnapshot
	}
	if originals != nil {
		for _, hash := range files.LinkImages {
			record, ok := originals[hash]
			if !ok {
				return nil, errIntegrity
			}
			files.Managed = append(files.Managed, db.ManagedBlobInfo{Hash: hash, SizeBytes: record.Size})
		}
	}
	for _, f := range files.Managed {
		if !hashID.MatchString(f.Hash) || f.SizeBytes < 0 {
			return nil, errIntegrity
		}
	}
	return files.Managed, nil
}

func (m *Manager) verifyPoint(ctx context.Context, r *repository, p point, dir string, verified map[string]fileRecord) error {
	defer os.Remove(filepath.Join(dir, "snapshot.db"))
	_, err := m.stageEncrypted(ctx, r, p, dir, verified)
	return err
}

func (m *Manager) stageEncrypted(ctx context.Context, r *repository, p point, dir string, verified map[string]fileRecord) ([]db.ManagedBlobInfo, error) {
	snap := filepath.Join(dir, "snapshot.db")
	var n int64
	progress := func(size int64) {
		n += size
		m.advance("verifying", n, p.TotalBytes+p.DBSize)
	}
	if err := stage(snap, func(w io.Writer) error {
		return r.download(ctx, "s", p.inv.Database, w, progress)
	}); err != nil {
		return nil, err
	}
	files, err := checkSnapshot(ctx, snap, p.LibraryID, p.inv.Originals)
	if err != nil {
		return nil, err
	}
	if len(files) != len(p.inv.Originals) {
		return nil, errIntegrity
	}
	for _, f := range files {
		record, ok := p.inv.Originals[f.Hash]
		if !ok || record.Size != f.SizeBytes {
			return nil, errIntegrity
		}
		write := func(w io.Writer) error { return r.download(ctx, "b", record, w, progress) }
		if verified != nil {
			if previous, ok := verified[f.Hash]; ok && record.sameContent(previous) {
				progress(record.Size)
				continue
			}
			err = write(io.Discard)
			if err == nil {
				verified[f.Hash] = record
			}
		} else {
			err = stage(filepath.Join(dir, f.Hash), write)
		}
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// Legacy callers cannot opt out of verification or implicitly replace a populated library.
func (m *Manager) Restore(ctx context.Context, rawPath, snapshot string, _ bool) (RestoreResult, error) {
	return m.Recover(ctx, RestoreRequest{Source: Source{Path: rawPath}, Snapshot: snapshot})
}

func (m *Manager) Recover(ctx context.Context, req RestoreRequest) (result RestoreResult, err error) {
	ctx, done, err := m.begin(ctx, "inspecting")
	if err != nil {
		return result, err
	}
	defer done()
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = errInterrupted
		}
	}()
	c := m.GetConfig(ctx)
	if req.Active && !req.Legacy {
		k, err := parseKey(req.RecoveryKey)
		if err != nil || k.id != c.KeyID {
			return result, errKey
		}
	}
	var res InspectResult
	repo, points, err := m.inspect(ctx, req.Source, &res)
	if repo != nil {
		defer repo.close()
	}
	if err != nil {
		return result, err
	}
	if res.Locked {
		return result, errKey
	}
	if !res.Found || req.LibraryID != "" && req.LibraryID != res.LibraryID ||
		res.Encrypted && (req.LibraryID == "" || req.Snapshot == "") {
		return result, errSnapshot
	}
	if res.Target.Populated && !req.ConfirmReplace {
		return result, db.ErrConfirmRestore
	}
	if req.Target != nil && *req.Target != res.Target {
		return result, db.ErrLibraryChanged
	}
	idx := 0
	if req.Snapshot != "" {
		for idx < len(res.Snapshots) && res.Snapshots[idx].Filename != req.Snapshot {
			idx++
		}
		if idx == len(res.Snapshots) {
			return result, errSnapshot
		}
	}
	chosen := res.Snapshots[idx]
	if err := m.capacity(chosen); err != nil {
		return result, err
	}
	dir, err := os.MkdirTemp(m.cfg.TempDir(), "restore-")
	if err != nil {
		return result, errSpace
	}
	defer os.RemoveAll(dir)
	var files []db.ManagedBlobInfo
	if repo != nil {
		p := points[idx]
		if err := repo.loadIndex(ctx, &p); err != nil {
			return result, err
		}
		files, err = m.stageEncrypted(ctx, repo, p, dir, nil)
	} else {
		files, err = m.stageLegacy(ctx, chosen, res.LibraryID, dir, res.Path)
	}
	if err != nil {
		return result, err
	}
	finishIngest := m.store.BeginIngest()
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			finishIngest()
			return result, err
		}
		m.advance("restoring", int64(i), int64(len(files)))
		path := filepath.Join(dir, f.Hash)
		if err := m.store.RestoreOriginal(ctx, path, f.Hash, f.SizeBytes); err != nil {
			finishIngest()
			return result, errSource
		}
	}
	safetyName, err := availableName(m.cfg.DataDir, "wzyrm.db.pre-restore-"+time.Now().UTC().Format("20060102-150405"), "")
	if err != nil {
		finishIngest()
		return result, errSpace
	}
	m.advance("reopening", 0, 0)
	policy := db.RecoveryPolicy{Legacy: !res.Encrypted, SourceLibraryID: res.LibraryID, Backend: m.store.Store.BackendName(), ConfirmReplace: req.ConfirmReplace, Target: res.Target}
	id, err := m.db.RecoverLibrary(ctx, filepath.Join(dir, "snapshot.db"), filepath.Join(m.cfg.DataDir, safetyName), policy)
	finishIngest()
	if err != nil {
		if errors.Is(err, db.ErrLibraryChanged) || errors.Is(err, db.ErrConfirmRestore) {
			return result, err
		}
		return result, errSnapshot
	}
	m.forgetSecret(c.KeyID)
	m.oauth.forget(req.ConnectionID)
	if m.store.EnableViewsMirror {
		finishRemoval := m.store.BeginRemoval()
		if chs, err := m.db.ListChannels(ctx); err == nil {
			liveSlugs := make([]string, len(chs))
			for i, ch := range chs {
				liveSlugs[i] = ch.Slug
			}
			m.store.PruneOrphanViewDirs(liveSlugs)
		}
		if atts, err := m.db.ListAllAttachmentsForViews(ctx); err == nil {
			for _, a := range atts {
				_ = m.store.EnsureViewSymlink(a.ChannelSlug, a.StorageMode, a.BlobHash, a.LinkedPath, a.Filename, a.CreatedAt)
			}
		}
		finishRemoval()
	}
	return RestoreResult{OK: true, LibraryID: id, RestoredBlobs: int64(len(files)), Snapshot: chosen.Filename, VerificationLevel: "restore_tested", SafetyCopy: safetyName}, nil
}
