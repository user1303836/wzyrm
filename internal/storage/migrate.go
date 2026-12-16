package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const MigrationMetaKey = "storage.migration_state"

var ErrMigrationInProgress = errors.New("storage migration already in progress")

type MigrationState struct {
	Phase            string     `json:"phase"` // idle | inspecting | inventory | copying | verifying | catching_up | switching | completed | failed | cancelled
	SourceBlobDir    string     `json:"source_blob_dir,omitempty"`
	TargetPath       string     `json:"target_path,omitempty"`
	TargetBlobDir    string     `json:"target_blob_dir,omitempty"`
	TargetVolumeID   string     `json:"target_volume_id,omitempty"`
	VolumeLabel      string     `json:"volume_label,omitempty"`
	FilesDone        int64      `json:"files_done"`
	TotalFiles       int64      `json:"total_files"`
	BytesDone        int64      `json:"bytes_done"`
	TotalBytes       int64      `json:"total_bytes"`
	Percent          int        `json:"percent"`
	ETASeconds       int64      `json:"eta_seconds"`
	Error            string     `json:"error,omitempty"`
	ReclaimableBytes int64      `json:"reclaimable_bytes"`
	ReclaimableFiles int64      `json:"reclaimable_files"`
	CanCleanup       bool       `json:"can_cleanup"`
	CleanedUp        bool       `json:"cleaned_up,omitempty"`
	StartedAt        *time.Time `json:"started_at,omitempty"`
	UpdatedAt        *time.Time `json:"updated_at,omitempty"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

type CleanupResult struct {
	OK           bool  `json:"ok"`
	FreedBytes   int64 `json:"freed_bytes"`
	DeletedFiles int64 `json:"deleted_files"`
}

type MigratorHooks struct {
	GetMeta               func(ctx context.Context, key string) (string, bool, error)
	SetMeta               func(ctx context.Context, key, val string) error
	ListBlobs             func(ctx context.Context) ([]BlobEntry, error)
	SaveConfig            func(blobDir, volumeID, volumeLabel string) error
	RebuildViews          func(ctx context.Context)
	WriteRecoverySnapshot func(ctx context.Context, snapshotDir string) error
	OnProgress            func(st MigrationState)
	OnStorageUpdated      func()
}

type Migrator struct {
	mgr   *Manager
	hooks MigratorHooks

	mu         sync.Mutex
	running    bool
	cleaning   bool
	state      MigrationState
	cancel     context.CancelFunc
	lastEmitAt time.Time
}

func NewMigrator(mgr *Manager, hooks MigratorHooks) *Migrator {
	return &Migrator{
		mgr:   mgr,
		hooks: hooks,
		state: MigrationState{Phase: "idle"},
	}
}

func (m *Migrator) State(ctx context.Context) MigrationState {
	m.mu.Lock()
	st := m.state
	running := m.running
	m.mu.Unlock()

	if running || st.Phase != "idle" {
		return st
	}
	if m.hooks.GetMeta != nil {
		if raw, ok, err := m.hooks.GetMeta(ctx, MigrationMetaKey); err == nil && ok && raw != "" {
			var persisted MigrationState
			if json.Unmarshal([]byte(raw), &persisted) == nil && persisted.Phase != "" {
				// If a daemon restarted mid-migration, surface it cleanly as resumable (failed/interrupted) rather than stuck running.
				switch persisted.Phase {
				case "inspecting", "inventory", "copying", "verifying", "catching_up", "switching":
					persisted.Phase = "failed"
					if persisted.Error == "" {
						persisted.Error = "migration interrupted; start again to resume"
					}
				}
				return persisted
			}
		}
	}
	return MigrationState{Phase: "idle"}
}

// A destination can be missing, or reached through a symlink or a case alias.
func blobDirsOverlap(a, b string) bool {
	contains := func(parent, child string) bool {
		root, err := os.Stat(parent)
		if err != nil {
			return false
		}
		dir, err := filepath.Abs(nearestExistingDir(child))
		if err != nil {
			return true
		}
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			return true
		}
		for {
			info, err := os.Stat(dir)
			if err != nil || os.SameFile(root, info) {
				return true
			}
			if filepath.Dir(dir) == dir {
				return false
			}
			dir = filepath.Dir(dir)
		}
	}
	return contains(a, b) || contains(b, a)
}

func (m *Migrator) Start(targetPath, volumeLabel string) (MigrationState, error) {
	m.mu.Lock()
	if m.running || m.cleaning {
		cur := m.state
		m.mu.Unlock()
		return cur, ErrMigrationInProgress
	}

	targetBlobDir, baseDir, snapshotDir, isDefault := ResolveStorageTarget(m.mgr.DataDir, targetPath)
	sourceBlobDir := m.mgr.CurrentBlobDir()
	if filepath.Clean(targetBlobDir) == filepath.Clean(sourceBlobDir) || blobDirsOverlap(sourceBlobDir, targetBlobDir) {
		m.mu.Unlock()
		return MigrationState{}, fmt.Errorf("choose a destination separate from the current storage folder")
	}

	label := strings.TrimSpace(volumeLabel)
	if label == "" {
		label = deriveVolumeLabel(m.mgr.DataDir, baseDir, isDefault)
	}
	now := time.Now().UTC()
	runCtx, cancel := context.WithCancel(context.Background())

	m.running = true
	m.cancel = cancel
	m.lastEmitAt = time.Time{}
	m.state = MigrationState{
		Phase:         "inspecting",
		SourceBlobDir: sourceBlobDir,
		TargetPath:    baseDir,
		TargetBlobDir: targetBlobDir,
		VolumeLabel:   label,
		StartedAt:     &now,
		UpdatedAt:     &now,
	}
	initState := m.state
	m.mu.Unlock()

	m.persistAndEmit(context.Background(), initState, true)
	go m.run(runCtx, sourceBlobDir, targetBlobDir, baseDir, snapshotDir, label, isDefault)
	return initState, nil
}

func (m *Migrator) Cancel() MigrationState {
	m.mu.Lock()
	cancel := m.cancel
	st := m.state
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return st
}

func (m *Migrator) updateState(fn func(st *MigrationState), forceEmit bool) MigrationState {
	now := time.Now().UTC()
	m.mu.Lock()
	fn(&m.state)
	m.state.UpdatedAt = &now
	st := m.state
	shouldEmit := forceEmit || time.Since(m.lastEmitAt) >= 200*time.Millisecond
	if shouldEmit {
		m.lastEmitAt = now
	}
	m.mu.Unlock()

	if shouldEmit {
		m.persistAndEmit(context.Background(), st, forceEmit)
	}
	return st
}

func (m *Migrator) persistAndEmit(ctx context.Context, st MigrationState, persist bool) {
	if persist && m.hooks.SetMeta != nil {
		if b, err := json.Marshal(st); err == nil {
			_ = m.hooks.SetMeta(ctx, MigrationMetaKey, string(b))
		}
	}
	if m.hooks.OnProgress != nil {
		m.hooks.OnProgress(st)
	}
}

func (m *Migrator) fail(err error) {
	m.mu.Lock()
	m.running = false
	m.cancel = nil
	now := time.Now().UTC()
	if errors.Is(err, context.Canceled) {
		m.state.Phase = "cancelled"
		m.state.Error = ""
	} else {
		m.state.Phase = "failed"
		m.state.Error = err.Error()
	}
	m.state.UpdatedAt = &now
	st := m.state
	m.mu.Unlock()

	m.persistAndEmit(context.Background(), st, true)
}

func (m *Migrator) run(ctx context.Context, sourceBlobDir, targetBlobDir, baseDir, snapshotDir, label string, isDefault bool) {
	// Step 1: inspecting
	if isUnmountedVolumePath(baseDir) {
		m.fail(errors.New("destination volume is not mounted"))
		return
	}
	if err := probeWritableDir(baseDir); err != nil {
		m.fail(fmt.Errorf("destination is not writable: %w", err))
		return
	}
	if err := os.MkdirAll(targetBlobDir, 0o755); err != nil {
		m.fail(fmt.Errorf("create destination blob dir: %w", err))
		return
	}

	targetVolumeID := ""
	if !isDefault {
		if existing, err := ReadVolumeMarker(targetBlobDir); err == nil && existing != "" {
			targetVolumeID = existing
		} else if existingBase, err := ReadVolumeMarker(baseDir); err == nil && existingBase != "" {
			targetVolumeID = existingBase
		} else {
			targetVolumeID = generateVolumeID()
		}
		if err := WriteVolumeMarker(targetBlobDir, targetVolumeID); err != nil {
			m.fail(fmt.Errorf("write destination volume marker: %w", err))
			return
		}
		if filepath.Clean(baseDir) != filepath.Clean(targetBlobDir) {
			_ = WriteVolumeMarker(baseDir, targetVolumeID)
		}
	}

	m.updateState(func(st *MigrationState) {
		st.Phase = "inventory"
		st.TargetVolumeID = targetVolumeID
	}, true)

	// Step 2: inventory
	blobs, err := m.collectInventory(ctx, sourceBlobDir)
	if err != nil {
		m.fail(err)
		return
	}
	var totalBytes int64
	for _, b := range blobs {
		totalBytes += b.SizeBytes
	}

	startCopyAt := time.Now()
	m.updateState(func(st *MigrationState) {
		st.Phase = "copying"
		st.TotalFiles = int64(len(blobs))
		st.TotalBytes = totalBytes
		st.FilesDone = 0
		st.BytesDone = 0
		st.Percent = 0
	}, true)

	// Step 3: copying (resumable — skips blobs already verified on destination)
	var filesDone, bytesDone int64
	for _, b := range blobs {
		if ctx.Err() != nil {
			m.fail(ctx.Err())
			return
		}
		if err := m.copyAndVerifyBlob(ctx, sourceBlobDir, targetBlobDir, b.Hash); err != nil {
			m.fail(err)
			return
		}
		filesDone++
		bytesDone += b.SizeBytes
		pct := calcPercent(filesDone, int64(len(blobs)), bytesDone, totalBytes, 0, 75)
		eta := estimateETA(startCopyAt, bytesDone, totalBytes)
		m.updateState(func(st *MigrationState) {
			st.FilesDone = filesDone
			st.BytesDone = bytesDone
			st.Percent = pct
			st.ETASeconds = eta
		}, false)
	}

	// Step 4: verifying (full SHA-256 read-back verification of every destination blob)
	m.updateState(func(st *MigrationState) {
		st.Phase = "verifying"
		st.Percent = 78
		st.ETASeconds = 0
	}, true)

	verified := make(map[string]os.FileInfo, len(blobs))
	for _, b := range blobs {
		if ctx.Err() != nil {
			m.fail(ctx.Err())
			return
		}
		dst := blobPathInDir(targetBlobDir, b.Hash)
		info, err := migrationBlobInfo(dst)
		if err != nil {
			m.fail(err)
			return
		}
		actual, err := hashFileSHA256(dst)
		if err != nil || actual != b.Hash {
			m.fail(fmt.Errorf("verification failed for blob %s", b.Hash[:12]))
			return
		}
		verified[b.Hash] = info
		pct := 78 + len(verified)*14/len(blobs)
		m.updateState(func(st *MigrationState) {
			st.Percent = pct
		}, false)
	}

	// Step 5: catching_up (copy + verify any new captures written during migration)
	m.updateState(func(st *MigrationState) {
		st.Phase = "catching_up"
		st.Percent = 93
	}, true)

	if isDefault {
		label = ""
	}
	if err := m.catchUpAndSwitch(ctx, sourceBlobDir, targetBlobDir, targetVolumeID, label, verified); err != nil {
		m.fail(err)
		return
	}
	_ = m.mgr.Reconnect(ctx)
	if m.hooks.RebuildViews != nil {
		m.hooks.RebuildViews(ctx)
	}
	if !isDefault && m.hooks.WriteRecoverySnapshot != nil {
		_ = m.hooks.WriteRecoverySnapshot(ctx, snapshotDir)
	}

	// Step 7: completed (compute reclaimable bytes on old source dir; NEVER auto-delete!)
	reclaimFiles, reclaimBytes := scanBlobDirStats(sourceBlobDir)
	doneAt := time.Now().UTC()
	m.mu.Lock()
	m.running = false
	m.cancel = nil
	m.state.Phase = "completed"
	m.state.Percent = 100
	m.state.ETASeconds = 0
	m.state.ReclaimableFiles = reclaimFiles
	m.state.ReclaimableBytes = reclaimBytes
	m.state.CanCleanup = reclaimFiles > 0 && filepath.Clean(sourceBlobDir) != filepath.Clean(targetBlobDir)
	m.state.CleanedUp = false
	m.state.CompletedAt = &doneAt
	m.state.UpdatedAt = &doneAt
	finalState := m.state
	m.mu.Unlock()

	m.persistAndEmit(context.Background(), finalState, true)
	if m.hooks.OnStorageUpdated != nil {
		m.hooks.OnStorageUpdated()
	}
}

func (m *Migrator) catchUpAndSwitch(ctx context.Context, source, target, volumeID, label string, verified map[string]os.FileInfo) error {
	// Drain writers on the old store and keep new writes out until routing changes.
	m.mgr.writes.Lock()
	defer m.mgr.writes.Unlock()
	blobs, err := m.collectInventory(ctx, source)
	if err != nil {
		return err
	}
	var totalBytes int64
	for _, b := range blobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		totalBytes += b.SizeBytes
		if previous := verified[b.Hash]; previous != nil {
			info, err := migrationBlobInfo(blobPathInDir(target, b.Hash))
			if err == nil && os.SameFile(previous, info) && info.Size() == b.SizeBytes &&
				previous.Size() == info.Size() && previous.ModTime().Equal(info.ModTime()) {
				continue
			}
		}
		if err := m.copyAndVerifyBlob(ctx, source, target, b.Hash); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.updateState(func(st *MigrationState) {
		st.Phase = "switching"
		st.Percent = 96
		st.TotalFiles = int64(len(blobs))
		st.FilesDone = st.TotalFiles
		st.TotalBytes = totalBytes
		st.BytesDone = totalBytes
	}, true)
	if m.hooks.SaveConfig != nil {
		if err := m.hooks.SaveConfig(target, volumeID, label); err != nil {
			return fmt.Errorf("save config.toml: %w", err)
		}
	}
	if err := m.mgr.SwapDestination(target, volumeID, label); err != nil {
		return fmt.Errorf("live swap storage: %w", err)
	}
	return nil
}

func (m *Migrator) Cleanup(ctx context.Context) (CleanupResult, error) {
	m.mu.Lock()
	if m.running || m.cleaning {
		m.mu.Unlock()
		return CleanupResult{}, ErrMigrationInProgress
	}
	m.cleaning = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.cleaning = false
		m.mu.Unlock()
	}()

	st := m.State(ctx)
	if st.Phase != "completed" || !st.CanCleanup || st.SourceBlobDir == "" || st.TargetBlobDir == "" {
		return CleanupResult{}, fmt.Errorf("no completed migration cleanup pending")
	}
	if filepath.Clean(m.mgr.CurrentBlobDir()) != filepath.Clean(st.TargetBlobDir) {
		return CleanupResult{}, fmt.Errorf("migration destination is no longer the active storage folder")
	}
	if blobDirsOverlap(st.SourceBlobDir, st.TargetBlobDir) {
		return CleanupResult{}, fmt.Errorf("source and target storage folders overlap")
	}

	// Re-verify active destination is online and marker matches BEFORE deleting any old original.
	vol := m.mgr.VolumeStatus(true)
	if !vol.Available {
		return CleanupResult{}, fmt.Errorf("new storage destination is offline (%s); refusing to delete local copies", vol.OfflineReason)
	}
	if st.TargetVolumeID != "" {
		marker, err := ReadVolumeMarker(st.TargetBlobDir)
		if err != nil || marker != st.TargetVolumeID {
			return CleanupResult{}, fmt.Errorf("destination volume marker verification failed; refusing cleanup")
		}
	}

	type srcFile struct {
		path string
		hash string
		size int64
	}
	var files []srcFile
	_ = filepath.WalkDir(st.SourceBlobDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := strings.ToLower(d.Name())
		if len(name) != 64 || !isHexString(name) {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		files = append(files, srcFile{path: p, hash: name, size: info.Size()})
		return nil
	})

	// Verify the entire destination before deleting the first original.
	for _, f := range files {
		if ctx.Err() != nil {
			return CleanupResult{}, ctx.Err()
		}
		dst := blobPathInDir(st.TargetBlobDir, f.hash)
		dstStat, err := migrationBlobInfo(dst)
		if err != nil || dstStat.Size() != f.size {
			return CleanupResult{}, fmt.Errorf("destination missing or size-mismatched blob %s; cleanup aborted safely", f.hash[:12])
		}
		actual, herr := hashFileSHA256(dst)
		if herr != nil || actual != f.hash {
			return CleanupResult{}, fmt.Errorf("destination checksum mismatch for blob %s; cleanup aborted safely", f.hash[:12])
		}
	}
	if err := ctx.Err(); err != nil {
		return CleanupResult{}, err
	}

	var deleted, freed int64
	for _, f := range files {
		if err := os.Remove(f.path); err == nil {
			deleted++
			freed += f.size
		}
	}
	pruneEmptySubdirs(st.SourceBlobDir)

	now := time.Now().UTC()
	m.mu.Lock()
	m.state = st
	m.state.CanCleanup = false
	m.state.ReclaimableBytes = 0
	m.state.ReclaimableFiles = 0
	m.state.CleanedUp = true
	m.state.UpdatedAt = &now
	updated := m.state
	m.mu.Unlock()

	m.persistAndEmit(ctx, updated, true)
	if m.hooks.OnStorageUpdated != nil {
		m.hooks.OnStorageUpdated()
	}
	return CleanupResult{OK: true, FreedBytes: freed, DeletedFiles: deleted}, nil
}

func (m *Migrator) collectInventory(ctx context.Context, sourceBlobDir string) ([]BlobEntry, error) {
	byHash := make(map[string]int64)
	if m.hooks.ListBlobs != nil {
		dbBlobs, err := m.hooks.ListBlobs(ctx)
		if err != nil {
			return nil, err
		}
		for _, b := range dbBlobs {
			h := strings.ToLower(strings.TrimSpace(b.Hash))
			if len(h) == 64 && isHexString(h) {
				byHash[h] = b.SizeBytes
			}
		}
	}
	for _, dir := range []string{sourceBlobDir, m.mgr.Spool.Root} {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			name := strings.ToLower(d.Name())
			if len(name) == 64 && isHexString(name) {
				if info, ierr := d.Info(); ierr == nil {
					byHash[name] = info.Size()
				}
			}
			return nil
		})
	}
	out := make([]BlobEntry, 0, len(byHash))
	for h, sz := range byHash {
		out = append(out, BlobEntry{Hash: h, SizeBytes: sz})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Hash < out[j].Hash })
	return out, nil
}

func (m *Migrator) copyAndVerifyBlob(ctx context.Context, sourceBlobDir, targetBlobDir, hash string) error {
	dst := blobPathInDir(targetBlobDir, hash)
	if _, err := migrationBlobInfo(dst); err == nil {
		if actual, herr := hashFileSHA256(dst); herr == nil && actual == hash {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	// Locate source bytes from spool, sourceBlobDir, offline cache, or active store.
	var srcReader io.ReadCloser
	for _, cand := range []string{
		blobPathInDir(m.mgr.Spool.Root, hash),
		blobPathInDir(sourceBlobDir, hash),
		blobPathInDir(m.mgr.OfflineCache.Root, hash),
	} {
		if f, err := os.Open(cand); err == nil {
			srcReader = f
			break
		}
	}
	if srcReader == nil {
		rsc, _, err := m.mgr.Store.Open(ctx, hash)
		if err != nil {
			return fmt.Errorf("source blob %s unavailable: %w", hash[:12], err)
		}
		srcReader = rsc
	}
	defer srcReader.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".mig-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := io.Copy(tmp, srcReader); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	actual, err := hashFileSHA256(tmpPath)
	if err != nil || actual != hash {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("checksum mismatch copying blob %s", hash[:12])
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// A link at either shard or at the blob can point back to the original
// storage. Its checksum would still match until cleanup removed the source.
func migrationBlobInfo(path string) (os.FileInfo, error) {
	dir := filepath.Dir(path)
	for _, shard := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(shard)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("migration requires a real directory at %s", shard)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("migration requires a regular file at %s", path)
	}
	return info, nil
}

func blobPathInDir(root, hash string) string {
	return filepath.Join(root, hash[0:2], hash[2:4], hash)
}

func scanBlobDirStats(root string) (files, bytes int64) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := strings.ToLower(d.Name())
		if len(name) != 64 || !isHexString(name) {
			return nil
		}
		if info, ierr := d.Info(); ierr == nil {
			files++
			bytes += info.Size()
		}
		return nil
	})
	return files, bytes
}

func calcPercent(filesDone, totalFiles, bytesDone, totalBytes int64, lo, hi int) int {
	if totalBytes > 0 {
		return lo + int((bytesDone*int64(hi-lo))/totalBytes)
	}
	if totalFiles > 0 {
		return lo + int((filesDone*int64(hi-lo))/totalFiles)
	}
	return hi
}

func estimateETA(started time.Time, done, total int64) int64 {
	if done <= 0 || total <= done {
		return 0
	}
	elapsed := time.Since(started).Seconds()
	if elapsed < 0.2 {
		return 0
	}
	rate := float64(done) / elapsed
	if rate <= 0 {
		return 0
	}
	return int64(float64(total-done) / rate)
}
