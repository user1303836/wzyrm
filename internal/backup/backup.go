package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/version"
)

const (
	ConfigMetaKey = "backup.config"
	StatusMetaKey = "backup.status"
	KeepSnapshots = 7
)

type BackupConfig struct {
	Destination   string `json:"destination"`
	Label         string `json:"label,omitempty"`
	Enabled       bool   `json:"enabled"`
	IntervalHours int    `json:"interval_hours"`
}

type Manifest struct {
	LibraryID      string    `json:"library_id"`
	CreatedAt      time.Time `json:"created_at"`
	LatestSnapshot string    `json:"latest_snapshot"`
	DBSHA256       string    `json:"db_sha256"`
	BlobCount      int64     `json:"blob_count"`
	TotalBytes     int64     `json:"total_bytes"`
	Version        string    `json:"version"`
}

type BackupStatus struct {
	Destination         string     `json:"destination"`
	Label               string     `json:"label,omitempty"`
	Enabled             bool       `json:"enabled"`
	IntervalHours       int        `json:"interval_hours"`
	Running             bool       `json:"running"`
	LastRunAt           *time.Time `json:"last_run_at,omitempty"`
	LastStatus          string     `json:"last_status"` // idle | ok | failed
	LastError           string     `json:"last_error,omitempty"`
	ProtectedBytes      int64      `json:"protected_bytes"`
	ProtectedBlobs      int64      `json:"protected_blobs"`
	SnapshotsCount      int        `json:"snapshots_count"`
	SameVolumeAsStorage bool       `json:"same_volume_as_storage"`
}

type SnapshotInfo struct {
	Filename  string    `json:"filename"`
	CreatedAt time.Time `json:"created_at"`
	SizeBytes int64     `json:"size_bytes"`
}

type InspectResult struct {
	Found      bool           `json:"found"`
	Path       string         `json:"path"`
	LibraryID  string         `json:"library_id,omitempty"`
	Snapshots  []SnapshotInfo `json:"snapshots"`
	BlobCount  int64          `json:"blob_count"`
	TotalBytes int64          `json:"total_bytes"`
	Error      string         `json:"error,omitempty"`
}

type RestoreResult struct {
	OK            bool   `json:"ok"`
	LibraryID     string `json:"library_id"`
	RestoredBlobs int64  `json:"restored_blobs"`
	Snapshot      string `json:"snapshot"`
}

type Manager struct {
	cfg   *config.Config
	db    *db.DB
	store *storage.Manager

	mu      sync.Mutex
	running bool
}

func NewManager(cfg *config.Config, database *db.DB, store *storage.Manager) *Manager {
	return &Manager{cfg: cfg, db: database, store: store}
}

var snapshotFilename = regexp.MustCompile(`^wzyrm-[0-9]{8}-[0-9]{6}(_[0-9]{6,})?\.db$`)

func readManifest(root string) (Manifest, error) {
	f, err := os.Open(filepath.Join(root, "manifest.json"))
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	var mf Manifest
	if err := json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&mf); err != nil {
		return Manifest{}, err
	}
	if mf.LibraryID == "" || !snapshotFilename.MatchString(mf.LatestSnapshot) {
		return Manifest{}, errors.New("not a wzyrm backup manifest")
	}
	return mf, nil
}

func ResolveBackupRoot(rawPath string) string {
	clean := filepath.Clean(config.ExpandHome(strings.TrimSpace(rawPath)))
	if clean == "" || clean == "." {
		return ""
	}
	if strings.EqualFold(filepath.Base(clean), "wzyrm-backup") {
		return clean
	}
	if _, err := readManifest(clean); err == nil {
		return clean
	}
	return filepath.Join(clean, "wzyrm-backup")
}

func (m *Manager) GetConfig(ctx context.Context) BackupConfig {
	cfg := BackupConfig{IntervalHours: 24}
	if raw, ok, err := m.db.GetMeta(ctx, ConfigMetaKey); err == nil && ok && raw != "" {
		_ = json.Unmarshal([]byte(raw), &cfg)
	}
	if cfg.IntervalHours <= 0 {
		cfg.IntervalHours = 24
	}
	return cfg
}

func (m *Manager) SetConfig(ctx context.Context, update BackupConfig) (BackupStatus, error) {
	cur := m.GetConfig(ctx)
	cur.Destination = strings.TrimSpace(update.Destination)
	if cur.Destination != "" {
		cur.Destination = filepath.Clean(config.ExpandHome(cur.Destination))
	}
	cur.Label = strings.TrimSpace(update.Label)
	cur.Enabled = update.Enabled
	if update.IntervalHours > 0 {
		cur.IntervalHours = update.IntervalHours
	}
	if cur.IntervalHours <= 0 {
		cur.IntervalHours = 24
	}

	b, err := json.Marshal(cur)
	if err != nil {
		return BackupStatus{}, err
	}
	if err := m.db.SetMeta(ctx, ConfigMetaKey, string(b)); err != nil {
		return BackupStatus{}, err
	}
	return m.Status(ctx), nil
}

func (m *Manager) Status(ctx context.Context) BackupStatus {
	cfg := m.GetConfig(ctx)
	st := BackupStatus{
		Destination:   cfg.Destination,
		Label:         cfg.Label,
		Enabled:       cfg.Enabled,
		IntervalHours: cfg.IntervalHours,
		LastStatus:    "idle",
	}
	if raw, ok, err := m.db.GetMeta(ctx, StatusMetaKey); err == nil && ok && raw != "" {
		var saved BackupStatus
		if json.Unmarshal([]byte(raw), &saved) == nil {
			st.LastRunAt = saved.LastRunAt
			if saved.LastStatus != "" {
				st.LastStatus = saved.LastStatus
			}
			st.LastError = saved.LastError
			st.ProtectedBytes = saved.ProtectedBytes
			st.ProtectedBlobs = saved.ProtectedBlobs
			st.SnapshotsCount = saved.SnapshotsCount
		}
	}
	m.mu.Lock()
	st.Running = m.running
	m.mu.Unlock()
	if st.Destination != "" {
		st.SameVolumeAsStorage = storage.SameFilesystem(st.Destination, m.store.CurrentBlobDir())
	}
	return st
}

func (m *Manager) saveStatus(ctx context.Context, st BackupStatus) {
	if b, err := json.Marshal(st); err == nil {
		_ = m.db.SetMeta(ctx, StatusMetaKey, string(b))
	}
}

func (m *Manager) Run(ctx context.Context) (BackupStatus, *Manifest, error) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return m.Status(ctx), nil, errors.New("backup already in progress")
	}
	m.running = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()

	cfg := m.GetConfig(ctx)
	if strings.TrimSpace(cfg.Destination) == "" {
		return m.Status(ctx), nil, errors.New("backup destination not configured")
	}

	root := ResolveBackupRoot(cfg.Destination)
	snapsDir := filepath.Join(root, "snapshots")
	blobsDir := filepath.Join(root, "blobs")

	failRun := func(err error) (BackupStatus, *Manifest, error) {
		now := time.Now().UTC()
		st := m.Status(ctx)
		st.Running = false
		st.LastRunAt = &now
		st.LastStatus = "failed"
		st.LastError = err.Error()
		m.saveStatus(ctx, st)
		return st, nil, err
	}

	if root == "" {
		return failRun(errors.New("choose a backup folder"))
	}
	libID, err := m.db.LibraryID(ctx)
	if err != nil {
		return failRun(err)
	}
	if previous, err := readManifest(root); err == nil {
		if previous.LibraryID != libID {
			return failRun(errors.New("this backup belongs to a different library. Choose another folder"))
		}
	} else if !os.IsNotExist(err) {
		return failRun(fmt.Errorf("cannot verify existing backup manifest: %w", err))
	}
	if err := os.MkdirAll(snapsDir, 0o755); err != nil {
		return failRun(fmt.Errorf("create backup snapshots dir: %w", err))
	}
	if err := os.MkdirAll(blobsDir, 0o755); err != nil {
		return failRun(fmt.Errorf("create backup blobs dir: %w", err))
	}

	now := time.Now().UTC()
	snapName, err := availableName(snapsDir, "wzyrm-"+now.Format("20060102-150405"), ".db")
	if err != nil {
		return failRun(err)
	}
	tmpSnap := filepath.Join(snapsDir, ".tmp-"+snapName)
	finalSnap := filepath.Join(snapsDir, snapName)
	defer os.Remove(tmpSnap)
	if err := m.db.VacuumInto(ctx, tmpSnap); err != nil {
		return failRun(fmt.Errorf("snapshot database: %w", err))
	}
	dbHash, err := fileSHA256(tmpSnap)
	if err != nil {
		return failRun(fmt.Errorf("hash snapshot: %w", err))
	}

	// Incrementally sync all managed blobs with SHA-256 verification.
	managed, err := db.ListSnapshotManagedBlobs(ctx, tmpSnap)
	if err != nil {
		return failRun(fmt.Errorf("list managed blobs: %w", err))
	}
	var protectedBlobs, protectedBytes int64
	for _, b := range managed {
		if ctx.Err() != nil {
			return failRun(ctx.Err())
		}
		h := strings.ToLower(strings.TrimSpace(b.Hash))
		dst, err := backupBlobPath(blobsDir, h)
		if err != nil {
			return failRun(err)
		}
		if info, err := os.Stat(dst); err == nil && !info.IsDir() {
			if actual, herr := fileSHA256(dst); herr == nil && actual == h {
				protectedBlobs++
				protectedBytes += info.Size()
				continue
			}
		}

		rsc, _, err := m.store.Store.Open(ctx, h)
		if err != nil {
			return failRun(fmt.Errorf("open blob %s: %w", h[:12], err))
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			rsc.Close()
			return failRun(err)
		}
		tmp, err := os.CreateTemp(filepath.Dir(dst), ".bak-*")
		if err != nil {
			rsc.Close()
			return failRun(err)
		}
		tmpPath := tmp.Name()
		hasher := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tmp, hasher), rsc)
		closeErr := tmp.Close()
		rsc.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tmpPath)
			if copyErr != nil {
				return failRun(copyErr)
			}
			return failRun(closeErr)
		}
		if hex.EncodeToString(hasher.Sum(nil)) != h {
			_ = os.Remove(tmpPath)
			return failRun(fmt.Errorf("checksum mismatch backing up blob %s", h[:12]))
		}
		if err := os.Rename(tmpPath, dst); err != nil {
			_ = os.Remove(tmpPath)
			return failRun(err)
		}
		protectedBlobs++
		protectedBytes += n
	}

	manifest := &Manifest{
		LibraryID:      libID,
		CreatedAt:      now,
		LatestSnapshot: snapName,
		DBSHA256:       dbHash,
		BlobCount:      protectedBlobs,
		TotalBytes:     protectedBytes,
		Version:        version.Normalized(),
	}
	// Only expose a restore point after its originals have been verified.
	if err := os.Rename(tmpSnap, finalSnap); err != nil {
		return failRun(fmt.Errorf("commit snapshot: %w", err))
	}
	if err := writeJSONAtomic(filepath.Join(root, "manifest.json"), manifest); err != nil {
		_ = os.Remove(finalSnap)
		return failRun(fmt.Errorf("write manifest.json: %w", err))
	}
	snaps := listSnapshots(snapsDir, snapName)
	for i := KeepSnapshots; i < len(snaps); i++ {
		_ = os.Remove(filepath.Join(snapsDir, snaps[i].Filename))
	}
	snapsCount := min(len(snaps), KeepSnapshots)

	st := BackupStatus{
		Destination:         cfg.Destination,
		Label:               cfg.Label,
		Enabled:             cfg.Enabled,
		IntervalHours:       cfg.IntervalHours,
		Running:             false,
		LastRunAt:           &now,
		LastStatus:          "ok",
		LastError:           "",
		ProtectedBytes:      protectedBytes,
		ProtectedBlobs:      protectedBlobs,
		SnapshotsCount:      snapsCount,
		SameVolumeAsStorage: storage.SameFilesystem(cfg.Destination, m.store.CurrentBlobDir()),
	}
	m.saveStatus(ctx, st)
	return st, manifest, nil
}

func (m *Manager) Inspect(ctx context.Context, rawPath string) InspectResult {
	root := ResolveBackupRoot(rawPath)
	if root == "" {
		return InspectResult{Found: false, Error: "backup path required", Snapshots: []SnapshotInfo{}}
	}
	res := InspectResult{
		Path:      root,
		Snapshots: []SnapshotInfo{},
	}

	snapsDir := filepath.Join(root, "snapshots")
	mf, err := readManifest(root)
	snaps := listSnapshots(snapsDir, mf.LatestSnapshot)
	res.Snapshots = snaps

	if err == nil {
		res.LibraryID = mf.LibraryID
		res.BlobCount = mf.BlobCount
		res.TotalBytes = mf.TotalBytes
	}
	if len(snaps) == 0 {
		res.Error = "no wzyrm backup snapshots found at path"
		return res
	}
	if res.LibraryID == "" {
		if id, err := db.CheckSnapshotIntegrity(ctx, filepath.Join(snapsDir, snaps[0].Filename)); err == nil {
			res.LibraryID = id
		}
	}
	if res.BlobCount == 0 {
		res.BlobCount, res.TotalBytes = scanBackupBlobs(filepath.Join(root, "blobs"))
	}
	res.Found = true
	return res
}

func (m *Manager) Restore(ctx context.Context, rawPath, snapshotName string, copyBlobs bool) (RestoreResult, error) {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return RestoreResult{}, errors.New("cannot restore while backup is running")
	}
	m.running = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.running = false
		m.mu.Unlock()
	}()

	root := ResolveBackupRoot(rawPath)
	if root == "" {
		return RestoreResult{}, errors.New("backup path required")
	}
	snapsDir := filepath.Join(root, "snapshots")
	mf, err := readManifest(root)
	if err != nil && !os.IsNotExist(err) {
		return RestoreResult{}, fmt.Errorf("cannot verify backup manifest: %w", err)
	}
	snaps := listSnapshots(snapsDir, mf.LatestSnapshot)
	if len(snaps) == 0 {
		return RestoreResult{}, errors.New("no backup snapshots found")
	}

	chosen := strings.TrimSpace(snapshotName)
	if chosen == "" {
		chosen = snaps[0].Filename
	} else {
		chosen = filepath.Base(chosen)
	}
	snapPath := filepath.Join(snapsDir, chosen)
	if !slices.ContainsFunc(snaps, func(s SnapshotInfo) bool { return s.Filename == chosen }) {
		return RestoreResult{}, fmt.Errorf("snapshot %q not found", chosen)
	}

	// Verify integrity before copying or replacing anything.
	if chosen == mf.LatestSnapshot && mf.DBSHA256 != "" {
		sum, err := fileSHA256(snapPath)
		if err != nil {
			return RestoreResult{}, err
		}
		if !strings.EqualFold(sum, mf.DBSHA256) {
			return RestoreResult{}, errors.New("snapshot checksum does not match the backup manifest")
		}
	}
	snapshotID, err := db.CheckSnapshotIntegrity(ctx, snapPath)
	if err != nil {
		return RestoreResult{}, err
	}
	if mf.LibraryID != "" && snapshotID != mf.LibraryID {
		return RestoreResult{}, errors.New("snapshot belongs to a different library")
	}

	defer m.store.BeginIngest()()
	var restoredBlobs int64
	if copyBlobs {
		blobsDir := filepath.Join(root, "blobs")
		files, err := db.ListSnapshotManagedBlobs(ctx, snapPath)
		if err != nil {
			return RestoreResult{}, fmt.Errorf("read snapshot files: %w", err)
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return RestoreResult{}, err
			}
			hash := strings.ToLower(strings.TrimSpace(file.Hash))
			p, err := backupBlobPath(blobsDir, hash)
			if err != nil {
				return RestoreResult{}, err
			}
			local, present := m.store.OriginalLocalPath(hash)
			if present {
				p = local
			}
			actual, err := fileSHA256(p)
			if err != nil {
				return RestoreResult{}, fmt.Errorf("read original %s: %w", hash[:12], err)
			}
			if actual != hash {
				return RestoreResult{}, fmt.Errorf("original %s failed integrity check", hash[:12])
			}
			if !present {
				got, _, _, err := m.store.Store.PutFromFile(ctx, p, false)
				if err != nil {
					return RestoreResult{}, fmt.Errorf("restore blob %s: %w", hash[:12], err)
				}
				if got != hash {
					return RestoreResult{}, fmt.Errorf("original %s changed during restore", hash[:12])
				}
			}
			restoredBlobs++
		}
	}

	safetyName, err := availableName(m.cfg.DataDir, "wzyrm.db.pre-restore-"+time.Now().UTC().Format("20060102-150405"), "")
	if err != nil {
		return RestoreResult{}, err
	}
	safetyPath := filepath.Join(m.cfg.DataDir, safetyName)
	libID, err := m.db.RestoreFromSnapshot(ctx, snapPath, safetyPath)
	if err != nil {
		return RestoreResult{}, err
	}

	// Rebuild views/ symlinks cleanly for restored attachments.
	if atts, err := m.db.ListAllAttachmentsForViews(ctx); err == nil {
		for _, a := range atts {
			m.store.EnsureViewSymlink(a.ChannelSlug, a.StorageMode, a.BlobHash, a.LinkedPath, a.Filename, a.CreatedAt)
		}
	}

	return RestoreResult{
		OK:            true,
		LibraryID:     libID,
		RestoredBlobs: restoredBlobs,
		Snapshot:      chosen,
	}, nil
}

func (m *Manager) ShouldRunScheduled(ctx context.Context) bool {
	st := m.Status(ctx)
	if !st.Enabled || st.Destination == "" || st.Running {
		return false
	}
	if st.LastRunAt == nil {
		return true
	}
	interval := time.Duration(max(1, st.IntervalHours)) * time.Hour
	return time.Since(*st.LastRunAt) >= interval
}

func backupBlobPath(dir, hash string) (string, error) {
	if _, err := hex.DecodeString(hash); err != nil || len(hash) != sha256.Size*2 {
		return "", errors.New("invalid original file hash in snapshot")
	}
	return filepath.Join(dir, hash[:2], hash[2:4], hash), nil
}

func availableName(dir, stem, ext string) (string, error) {
	// Retention can remove the first name in a second while later copies still exist.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var next uint64
	for _, e := range entries {
		if e.Name() == stem+ext {
			next = max(next, 1)
		} else if suffix, ok := strings.CutPrefix(e.Name(), stem+"_"); ok {
			if digits, ok := strings.CutSuffix(suffix, ext); ok {
				if n, err := strconv.ParseUint(digits, 10, 32); err == nil {
					next = max(next, n+1)
				}
			}
		}
	}
	if next == 0 {
		return stem + ext, nil
	}
	return fmt.Sprintf("%s_%06d%s", stem, next, ext), nil
}

func listSnapshots(snapsDir, latest string) []SnapshotInfo {
	entries, err := os.ReadDir(snapsDir)
	if err != nil {
		return []SnapshotInfo{}
	}
	var out []SnapshotInfo
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !snapshotFilename.MatchString(name) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, SnapshotInfo{
			Filename:  name,
			CreatedAt: info.ModTime().UTC(),
			SizeBytes: info.Size(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Filename == latest || b.Filename == latest {
			return a.Filename == latest && b.Filename != latest
		}
		return a.Filename > b.Filename
	})
	return out
}

func scanBackupBlobs(blobsDir string) (count, totalBytes int64) {
	_ = filepath.WalkDir(blobsDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if len(d.Name()) != 64 {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			count++
			totalBytes += info.Size()
		}
		return nil
	})
	return count, totalBytes
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".manifest-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
