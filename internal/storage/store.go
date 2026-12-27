package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
)

var (
	ErrBlobNotFound   = errors.New("blob not found")
	ErrSourceOffline  = errors.New("linked source path offline")
	ErrCoWUnsupported = errors.New("copy-on-write clone unsupported")
)

type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

// BlobStore is the pluggable persistence backend for content-addressed blobs.
type BlobStore interface {
	BackendName() string
	Put(ctx context.Context, r io.Reader) (hash string, size int64, err error)
	PutFromFile(ctx context.Context, srcPath string, allowCoW bool) (hash string, size int64, mode string, err error)
	Open(ctx context.Context, hash string) (ReadSeekCloser, int64, error)
	Stat(ctx context.Context, hash string) (int64, error)
	Delete(ctx context.Context, hash string) error
	LocalPath(hash string) (string, bool)
}

type VolumeSnapshot struct {
	VolumeID      string
	VolumeLabel   string
	Available     bool
	OfflineReason string
	SpooledCount  int64
	SpooledBytes  int64
	FreeBytes     int64
}

type Manager struct {
	mu     sync.RWMutex
	ingest sync.RWMutex
	writes sync.RWMutex

	Store             BlobStore
	activeStore       BlobStore
	Local             *LocalStore
	Spool             *LocalStore
	OfflineCache      *LocalStore
	Spooler           *SpoolingStore
	Volume            *VolumeGuard
	External          bool
	DataDir           string
	BlobDir           string
	ViewsDir          string
	DerivedDir        string
	TempDir           string
	EnableViewsMirror bool
	EnableCoWClone    bool

	symlink          func(target, path string) error
	viewsUnavailable atomic.Bool
}

// Keep deduplicated bytes alive from Put until the new reference commits.
func (m *Manager) BeginIngest() func() {
	m.ingest.RLock()
	return m.ingest.RUnlock
}

func (m *Manager) BeginRemoval() func() {
	m.ingest.Lock()
	return m.ingest.Unlock
}

type routerStore struct {
	m *Manager
}

func (r *routerStore) BackendName() string {
	r.m.mu.RLock()
	st := r.m.activeStore
	r.m.mu.RUnlock()
	if st == nil {
		return "local"
	}
	return st.BackendName()
}

func (r *routerStore) Put(ctx context.Context, rd io.Reader) (string, int64, error) {
	r.m.writes.RLock()
	defer r.m.writes.RUnlock()
	r.m.mu.RLock()
	st := r.m.activeStore
	r.m.mu.RUnlock()
	return st.Put(ctx, rd)
}

func (r *routerStore) PutFromFile(ctx context.Context, srcPath string, allowCoW bool) (string, int64, string, error) {
	r.m.writes.RLock()
	defer r.m.writes.RUnlock()
	r.m.mu.RLock()
	st := r.m.activeStore
	r.m.mu.RUnlock()
	return st.PutFromFile(ctx, srcPath, allowCoW)
}

func (r *routerStore) Open(ctx context.Context, hash string) (ReadSeekCloser, int64, error) {
	if r.m.Spool != nil {
		if rsc, sz, err := r.m.Spool.Open(ctx, hash); err == nil {
			return rsc, sz, nil
		}
	}
	if r.m.OfflineCache != nil {
		if rsc, sz, err := r.m.OfflineCache.Open(ctx, hash); err == nil {
			return rsc, sz, nil
		}
	}
	r.m.mu.RLock()
	st := r.m.activeStore
	r.m.mu.RUnlock()
	return st.Open(ctx, hash)
}

func (r *routerStore) Stat(ctx context.Context, hash string) (int64, error) {
	if r.m.Spool != nil {
		if sz, err := r.m.Spool.Stat(ctx, hash); err == nil {
			return sz, nil
		}
	}
	if r.m.OfflineCache != nil {
		if sz, err := r.m.OfflineCache.Stat(ctx, hash); err == nil {
			return sz, nil
		}
	}
	return r.m.StatOriginal(ctx, hash)
}

func (m *Manager) StatOriginal(ctx context.Context, hash string) (int64, error) {
	m.mu.RLock()
	st := m.activeStore
	m.mu.RUnlock()
	return st.Stat(ctx, hash)
}

func (r *routerStore) Delete(ctx context.Context, hash string) error {
	r.m.writes.RLock()
	defer r.m.writes.RUnlock()
	if r.m.Spool != nil {
		_ = r.m.Spool.Delete(ctx, hash)
	}
	if r.m.OfflineCache != nil {
		_ = r.m.OfflineCache.Delete(ctx, hash)
	}
	r.m.mu.RLock()
	st := r.m.activeStore
	r.m.mu.RUnlock()
	return st.Delete(ctx, hash)
}

func (r *routerStore) LocalPath(hash string) (string, bool) {
	if r.m.Spool != nil {
		if p, ok := r.m.Spool.LocalPath(hash); ok {
			return p, true
		}
	}
	if r.m.OfflineCache != nil {
		if p, ok := r.m.OfflineCache.LocalPath(hash); ok {
			return p, true
		}
	}
	return r.m.OriginalLocalPath(hash)
}

// OriginalLocalPath excludes pins, which can be evicted independently of the library.
func (m *Manager) OriginalLocalPath(hash string) (string, bool) {
	m.mu.RLock()
	st := m.activeStore
	m.mu.RUnlock()
	return st.LocalPath(hash)
}

// VerifyOriginal bypasses evictable offline pins when accepting a library handoff.
func (m *Manager) VerifyOriginal(ctx context.Context, hash string, size int64) error {
	m.mu.RLock()
	st := m.activeStore
	m.mu.RUnlock()
	f, n, err := st.Open(ctx, hash)
	if err != nil {
		return err
	}
	defer f.Close()
	if n != size {
		return ErrBlobNotFound
	}
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	h := sha256.New()
	if n, err := io.Copy(h, f); err != nil || n != size || hex.EncodeToString(h.Sum(nil)) != hash {
		return ErrBlobNotFound
	}
	return ctx.Err()
}

func NewManager(cfg *config.Config) (*Manager, error) {
	return NewManagerWithViewSymlink(cfg, nil)
}

// NewManagerWithViewSymlink uses the same link operation for the startup probe
// and later mirror writes. A nil function selects os.Symlink.
func NewManagerWithViewSymlink(cfg *config.Config, symlink func(target, path string) error) (*Manager, error) {
	isExternal := cfg.IsExternalBlobDir() || strings.TrimSpace(cfg.Storage.VolumeID) != ""

	localDirs := []string{cfg.DataDir, cfg.DerivedDir(), cfg.TempDir(), cfg.SpoolDir(), cfg.OfflineCacheDir()}
	if !isExternal {
		localDirs = append(localDirs, cfg.Storage.BlobDir)
	}
	for _, dir := range localDirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir %s: %w", dir, err)
		}
	}
	if cfg.Storage.EnableViewsMirror {
		if err := os.MkdirAll(cfg.ViewsDir(), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir views dir: %w", err)
		}
	}

	guard := NewVolumeGuard(cfg.Storage.BlobDir, isExternal, cfg.Storage.VolumeID, cfg.Storage.VolumeLabel)
	localStore, err := NewLocalStoreGuarded(cfg.Storage.BlobDir, cfg.TempDir(), guard)
	if err != nil {
		return nil, err
	}
	spoolStore, err := NewLocalStore(cfg.SpoolDir(), cfg.TempDir())
	if err != nil {
		return nil, err
	}
	offlineCache, err := NewLocalStore(cfg.OfflineCacheDir(), cfg.TempDir())
	if err != nil {
		return nil, err
	}

	var active BlobStore = localStore
	var spooler *SpoolingStore
	if strings.EqualFold(cfg.Storage.Backend, "s3") {
		s3Store, err := NewS3Store(cfg.Storage.S3, localStore)
		if err != nil {
			return nil, fmt.Errorf("init s3 blob store: %w", err)
		}
		active = s3Store
	} else if isExternal {
		spooler = NewSpoolingStore(localStore, spoolStore, guard, cfg.TempDir())
		active = spooler
	}

	mgr := &Manager{
		activeStore:       active,
		Local:             localStore,
		Spool:             spoolStore,
		OfflineCache:      offlineCache,
		Spooler:           spooler,
		Volume:            guard,
		External:          isExternal,
		DataDir:           cfg.DataDir,
		BlobDir:           cfg.Storage.BlobDir,
		ViewsDir:          cfg.ViewsDir(),
		DerivedDir:        cfg.DerivedDir(),
		TempDir:           cfg.TempDir(),
		EnableViewsMirror: cfg.Storage.EnableViewsMirror,
		EnableCoWClone:    cfg.Storage.EnableCoWClone,
		symlink:           symlink,
	}
	mgr.Store = &routerStore{m: mgr}
	mgr.probeViews()
	return mgr, nil
}

func (m *Manager) IsExternal() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.External
}

func (m *Manager) CurrentBlobDir() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.BlobDir
}

func (m *Manager) LocalStats(refresh bool) (int64, int64, error) {
	if m == nil {
		return 0, 0, nil
	}
	m.mu.RLock()
	loc := m.Local
	m.mu.RUnlock()
	if loc == nil {
		return 0, 0, nil
	}
	return loc.CachedStats(refresh)
}

// SwapDestination live-switches the active local/external blob store to a new verified destination with zero restart.
func (m *Manager) SwapDestination(newBlobDir, volumeID, volumeLabel string) error {
	defaultBlobDir := filepath.Clean(filepath.Join(m.DataDir, "blobs"))
	cleanNew := filepath.Clean(newBlobDir)
	isExternal := cleanNew != defaultBlobDir || strings.TrimSpace(volumeID) != ""

	if !isExternal {
		if err := os.MkdirAll(cleanNew, 0o755); err != nil {
			return err
		}
	}

	guard := NewVolumeGuard(cleanNew, isExternal, volumeID, volumeLabel)
	localStore, err := NewLocalStoreGuarded(cleanNew, m.TempDir, guard)
	if err != nil {
		return err
	}

	var active BlobStore = localStore
	var spooler *SpoolingStore
	if isExternal {
		spooler = NewSpoolingStore(localStore, m.Spool, guard, m.TempDir)
		active = spooler
	}

	m.mu.Lock()
	m.Local = localStore
	m.Spooler = spooler
	m.Volume = guard
	m.External = isExternal
	m.BlobDir = cleanNew
	m.activeStore = active
	m.mu.Unlock()
	return nil
}

func (m *Manager) RestoreOriginal(ctx context.Context, staged, hash string, size int64) error {
	// Spool and pin reads take precedence over the primary store. A bad local
	// copy would hide the verified original even after a successful restore.
	for _, cache := range []*LocalStore{m.Spool, m.OfflineCache} {
		if cache == nil {
			continue
		}
		path, ok := cache.LocalPath(hash)
		if !ok {
			continue
		}
		if sum, err := hashFileSHA256(path); err == nil && sum == hash {
			continue
		}
		sum, _, _, err := cache.PutFromFile(ctx, staged, true)
		if err != nil {
			return err
		}
		if sum != hash {
			return errors.New("restored file does not match its content hash")
		}
	}
	sum, n, err := m.commitTempFile(ctx, staged, hash)
	if err != nil {
		return err
	}
	if sum != hash || n != size {
		return errors.New("restored file does not match the backup")
	}
	return nil
}

// CommitTempFile finalizes a staged upload file into the active BlobStore, honoring offline spooling.
func (m *Manager) CommitTempFile(ctx context.Context, tempPath string) (string, int64, error) {
	return m.commitTempFile(ctx, tempPath, "")
}

// RestageUpload restores the writable file after a failed session update.
// An unknown-length upload can resume with more chunks, so never hard-link it to a blob.
func (m *Manager) RestageUpload(tempPath, hash string) error {
	if _, err := os.Stat(tempPath); err == nil {
		return nil
	}
	src, ok := m.OriginalLocalPath(hash)
	if !ok {
		return ErrBlobNotFound
	}
	if m.EnableCoWClone && cloneFileCoW(src, tempPath) == nil {
		return nil
	}
	return copyFileAtomic(src, tempPath)
}

func (m *Manager) commitTempFile(ctx context.Context, tempPath, restoredHash string) (string, int64, error) {
	m.writes.RLock()
	defer m.writes.RUnlock()
	m.mu.RLock()
	spooler := m.Spooler
	local := m.Local
	active := m.activeStore
	m.mu.RUnlock()

	if spooler != nil {
		return spooler.CommitTempFile(ctx, tempPath)
	}
	if active.BackendName() == "local" {
		return local.CommitTempFile(tempPath)
	}
	if remote, ok := active.(*S3Store); ok && restoredHash != "" {
		// An existing S3 key alone is not proof of an intact original.
		hash, size, err := remote.cache.CommitTempFile(tempPath)
		if err == nil && hash == restoredHash {
			err = remote.writeRemote(ctx, hash, size)
		}
		return hash, size, err
	}
	hash, size, _, err := active.PutFromFile(ctx, tempPath, false)
	if err == nil {
		_ = os.Remove(tempPath)
	}
	return hash, size, err
}

func (m *Manager) VolumeStatus(refresh bool) VolumeSnapshot {
	snap := VolumeSnapshot{Available: true}
	if m == nil {
		return snap
	}
	m.mu.RLock()
	vol := m.Volume
	blobDir := m.BlobDir
	active := m.activeStore
	m.mu.RUnlock()

	if vol != nil {
		snap.VolumeID, snap.VolumeLabel, snap.Available, snap.OfflineReason = vol.Status(refresh)
	}
	if m.Spool != nil {
		snap.SpooledCount, snap.SpooledBytes, _ = m.Spool.CachedStats(refresh)
	}
	if snap.Available {
		target := blobDir
		if active != nil && active.BackendName() == "s3" {
			target = m.DataDir
		}
		if free, ok := DiskFreeBytes(target); ok {
			snap.FreeBytes = free
		}
	}
	return snap
}

func (m *Manager) Reconnect(ctx context.Context) ReconnectResult {
	if m == nil {
		return ReconnectResult{Available: true}
	}
	m.writes.RLock()
	defer m.writes.RUnlock()
	m.mu.RLock()
	spooler := m.Spooler
	vol := m.Volume
	m.mu.RUnlock()

	if spooler != nil {
		return spooler.FlushSpool(ctx)
	}
	vid, label, avail, reason := vol.Status(true)
	var sc, sb int64
	if m.Spool != nil {
		sc, sb, _ = m.Spool.CachedStats(true)
	}
	return ReconnectResult{
		Available:     avail,
		VolumeID:      vid,
		VolumeLabel:   label,
		OfflineReason: reason,
		SpooledCount:  sc,
		SpooledBytes:  sb,
	}
}

// OpenAttachment opens either a linked local path or a content-addressed blob from the configured store.
func (m *Manager) OpenAttachment(ctx context.Context, storageMode, blobHash, linkedPath string) (ReadSeekCloser, int64, error) {
	if storageMode == "linked" {
		before, err := linkedFileInfo(linkedPath, blobHash)
		if err != nil {
			return nil, 0, ErrSourceOffline
		}
		f, err := os.Open(linkedPath)
		if err != nil {
			return nil, 0, ErrSourceOffline
		}
		st, err := f.Stat()
		if err != nil || !os.SameFile(st, before) {
			f.Close()
			return nil, 0, ErrSourceOffline
		}
		return f, st.Size(), nil
	}
	return m.Store.Open(ctx, blobHash)
}

func linkedFileInfo(path, hash string) (os.FileInfo, error) {
	// Refuse a symlink substituted for the folder or file. Higher ancestors
	// may be legitimate aliases such as /var on macOS.
	stat := os.Stat
	if hash != "" {
		stat = os.Lstat
		if dir, err := os.Lstat(filepath.Dir(path)); err != nil || !dir.IsDir() {
			return nil, ErrSourceOffline
		}
	}
	st, err := stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, ErrSourceOffline
	}
	return st, nil
}

func (m *Manager) CheckLinkedOnline(linkedPath string) bool {
	return m.CheckLinkedOriginal(linkedPath, "")
}

func (m *Manager) CheckLinkedOriginal(linkedPath, blobHash string) bool {
	_, err := linkedFileInfo(linkedPath, blobHash)
	return err == nil
}

// RenameChannelViews moves the directory at the same depth, preserving relative
// symlinks. The caller holds the exclusive ingest lock until commit or undo.
func (m *Manager) RenameChannelViews(oldSlug, newSlug string) (func() error, error) {
	if !m.ViewsEnabled() || oldSlug == newSlug {
		return nil, nil
	}
	if !channelDirRe.MatchString(oldSlug) || !channelDirRe.MatchString(newSlug) {
		return nil, errors.New("invalid channel directory")
	}
	from := filepath.Join(m.ViewsDir, oldSlug)
	to := filepath.Join(m.ViewsDir, newSlug)
	src, err := os.Lstat(from)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if src != nil && !src.IsDir() {
		return nil, fmt.Errorf("channel view %q is not a directory", oldSlug)
	}
	// On case-insensitive volumes both spellings can name the same directory.
	if dst, err := os.Lstat(to); err == nil {
		if src == nil || !os.SameFile(src, dst) {
			return nil, os.ErrExist
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if src == nil {
		return nil, nil
	}
	if err := os.Rename(from, to); err != nil {
		return nil, err
	}
	return func() error { return os.Rename(to, from) }, nil
}

type MergeViewFile struct {
	ID             string
	OldChannelSlug string
	StorageMode    string
	BlobHash       string
	LinkedPath     string
	Filename       string
	CreatedAt      time.Time
	AttachedAt     time.Time
}

func isDisposableViewsDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if name == ".DS_Store" {
			continue
		}
		full := filepath.Join(dir, name)
		st, err := os.Lstat(full)
		if err != nil {
			return false
		}
		if st.Mode()&os.ModeSymlink != 0 {
			// A broken symlink left behind from a prior deletion is disposable; a live symlink is not.
			if _, statErr := os.Stat(full); statErr == nil {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func randomHex8() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// MergeChannelViews stages all live merged symlinks at the exact same directory depth
// as views/<slug>/ (preserving relative symlink targets including offline external drives),
// swaps obsolete source directories aside, and returns rollback + post-commit cleanup hooks.
// The caller holds the exclusive ingest lock until commit or undo.
func (m *Manager) MergeChannelViews(sourceSlugs []string, targetSlug string, files []MergeViewFile) (undo func() error, cleanup func() error, err error) {
	if !m.ViewsEnabled() {
		return nil, nil, nil
	}
	if !channelDirRe.MatchString(targetSlug) {
		return nil, nil, errors.New("invalid target channel directory")
	}
	for _, s := range sourceSlugs {
		if !channelDirRe.MatchString(s) {
			return nil, nil, errors.New("invalid source channel directory")
		}
	}
	if err := os.MkdirAll(m.ViewsDir, 0o755); err != nil {
		return nil, nil, err
	}

	reusingTarget := slices.Contains(sourceSlugs, targetSlug)
	dstDir := filepath.Join(m.ViewsDir, targetSlug)
	disposableDst := false
	if !reusingTarget {
		if st, statErr := os.Lstat(dstDir); statErr == nil {
			if !st.IsDir() || !isDisposableViewsDir(dstDir) {
				return nil, nil, os.ErrExist
			}
			disposableDst = true
		} else if !os.IsNotExist(statErr) {
			return nil, nil, statErr
		}
	}

	stageDir, err := os.MkdirTemp(m.ViewsDir, ".merge-stage-*")
	if err != nil {
		return nil, nil, err
	}
	cleanupStage := func() { _ = os.RemoveAll(stageDir) }

	stageCount := 0
	for _, f := range files {
		ts := f.CreatedAt
		if !f.AttachedAt.Equal(ts) && f.OldChannelSlug != "" {
			oldAttached := m.ViewSymlinkPath(f.OldChannelSlug, f.BlobHash, f.LinkedPath, f.Filename, f.AttachedAt)
			if _, lErr := os.Readlink(oldAttached); lErr == nil {
				ts = f.AttachedAt
			}
		}

		relTarget := m.viewTarget(dstDir, f.StorageMode, f.BlobHash, f.LinkedPath)
		if relTarget == "" && f.StorageMode != "linked" && f.OldChannelSlug != "" {
			// Preserve relative symlinks for offline external volumes whose original path is temporarily unmounted.
			for _, candTS := range []time.Time{ts, f.CreatedAt, f.AttachedAt} {
				oldPath := m.ViewSymlinkPath(f.OldChannelSlug, f.BlobHash, f.LinkedPath, f.Filename, candTS)
				if existing, rErr := os.Readlink(oldPath); rErr == nil && existing != "" {
					relTarget = existing
					ts = candTS
					break
				}
			}
		}
		if relTarget == "" {
			continue
		}

		baseName := filepath.Base(m.ViewSymlinkPath(targetSlug, f.BlobHash, f.LinkedPath, f.Filename, ts))
		path, exists, err := viewDestination(filepath.Join(stageDir, baseName), f.ID, relTarget)
		if err != nil {
			cleanupStage()
			return nil, nil, err
		}
		if exists {
			continue
		}
		if created, err := m.createViewSymlink(relTarget, path); !created {
			// Never swap a partial mirror over the source directories.
			cleanupStage()
			return nil, nil, err
		}
		stageCount++
	}

	type movedDir struct {
		orig   string
		backup string
	}
	var moved []movedDir
	restoreAll := func() error {
		var restoreErr error
		for i := len(moved) - 1; i >= 0; i-- {
			if rErr := os.Rename(moved[i].backup, moved[i].orig); rErr != nil {
				restoreErr = errors.Join(restoreErr, rErr)
			}
		}
		return restoreErr
	}

	slugsToBackup := make([]string, 0, len(sourceSlugs)+1)
	slugsToBackup = append(slugsToBackup, sourceSlugs...)
	if disposableDst {
		slugsToBackup = append(slugsToBackup, targetSlug)
	}

	nonce := randomHex8()
	journalPath := filepath.Join(m.ViewsDir, ".merge-txn-"+nonce+".json")
	if jBytes, jErr := json.Marshal(mergeViewJournal{
		SourceSlugs: sourceSlugs,
		TargetSlug:  targetSlug,
	}); jErr == nil {
		_ = os.WriteFile(journalPath, jBytes, 0o600)
	}
	removeJournal := func() { _ = os.Remove(journalPath) }

	for _, slug := range slugsToBackup {
		srcPath := filepath.Join(m.ViewsDir, slug)
		st, statErr := os.Lstat(srcPath)
		if os.IsNotExist(statErr) {
			continue
		}
		if statErr != nil {
			_ = restoreAll()
			cleanupStage()
			removeJournal()
			return nil, nil, statErr
		}
		if !st.IsDir() {
			_ = restoreAll()
			cleanupStage()
			removeJournal()
			return nil, nil, fmt.Errorf("channel view %q is not a directory", slug)
		}
		backupPath := filepath.Join(m.ViewsDir, ".merge-old-"+nonce+"-"+slug)
		if err := os.Rename(srcPath, backupPath); err != nil {
			_ = restoreAll()
			cleanupStage()
			removeJournal()
			return nil, nil, err
		}
		moved = append(moved, movedDir{orig: srcPath, backup: backupPath})
	}

	createdTarget := false
	if stageCount > 0 {
		if err := os.Rename(stageDir, dstDir); err != nil {
			_ = restoreAll()
			cleanupStage()
			removeJournal()
			return nil, nil, err
		}
		createdTarget = true
	} else {
		cleanupStage()
	}

	undo = func() error {
		var uErr error
		if createdTarget {
			if rErr := os.RemoveAll(dstDir); rErr != nil {
				uErr = errors.Join(uErr, rErr)
			}
		}
		uErr = errors.Join(uErr, restoreAll())
		removeJournal()
		return uErr
	}

	cleanup = func() error {
		var cErr error
		for _, b := range moved {
			cErr = errors.Join(cErr, sweepMergeBackupDir(b.backup, dstDir))
		}
		removeJournal()
		return cErr
	}

	return undo, cleanup, nil
}

func viewDestination(base, attID, target string) (path string, exists bool, err error) {
	for candidate := range viewCandidates(base, attID) {
		match, err := matchesView(candidate, target)
		if os.IsNotExist(err) {
			return candidate, false, nil
		}
		if err != nil || match {
			return candidate, match, err
		}
	}
	return "", false, fmt.Errorf("could not stage symlink for %s", filepath.Base(base))
}

func viewCandidates(base, attID string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if !yield(base) {
			return
		}
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		idSuffix := sanitizeName(attID)
		if len(idSuffix) > 8 {
			idSuffix = idSuffix[len(idSuffix)-8:]
		}
		for n := 2; n <= 64; n++ {
			if n == 2 && idSuffix != "" {
				if !yield(stem + "_" + idSuffix + ext) {
					return
				}
			} else if !yield(fmt.Sprintf("%s_%d%s", stem, n, ext)) {
				return
			}
		}
	}
}

func matchesView(path, target string) (bool, error) {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return false, err
	}
	prev, err := os.Readlink(path)
	if err != nil {
		return false, err
	}
	if target == "" || prev == target {
		return true, nil
	}
	// Match an older absolute link without following it onto an offline volume.
	resolve := func(dest string) string {
		if filepath.IsAbs(dest) {
			return filepath.Clean(dest)
		}
		return filepath.Join(filepath.Dir(path), dest)
	}
	return resolve(prev) == resolve(target), nil
}

func uniqueDestPath(dir, name string) string {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	cand := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(cand); os.IsNotExist(err) {
			return cand
		}
		cand = filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, i, ext))
	}
}

type mergeViewJournal struct {
	SourceSlugs []string `json:"source_slugs"`
	TargetSlug  string   `json:"target_slug"`
}

func sweepMergeBackupDir(backupDir, preserveDestDir string) error {
	entries, rErr := os.ReadDir(backupDir)
	if rErr != nil {
		if os.IsNotExist(rErr) {
			return nil
		}
		return rErr
	}
	hasReal := false
	for _, e := range entries {
		full := filepath.Join(backupDir, e.Name())
		st, sErr := os.Lstat(full)
		if sErr != nil {
			hasReal = true
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 || e.Name() == ".DS_Store" {
			_ = os.Remove(full)
			continue
		}
		if preserveDestDir != "" {
			if mkErr := os.MkdirAll(preserveDestDir, 0o755); mkErr == nil {
				dest := uniqueDestPath(preserveDestDir, e.Name())
				if os.Rename(full, dest) == nil {
					continue
				}
			}
		}
		hasReal = true
	}
	if hasReal {
		return nil
	}
	if rErr := os.Remove(backupDir); rErr != nil && !os.IsNotExist(rErr) {
		return rErr
	}
	return nil
}

func isSymlinkOnlyDir(dir string) bool {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() == ".DS_Store" {
			continue
		}
		est, err := os.Lstat(filepath.Join(dir, e.Name()))
		if err != nil || est.Mode()&os.ModeSymlink == 0 {
			return false
		}
	}
	return true
}

func removeSymlinkOnlyDir(dir string) bool {
	if !isSymlinkOnlyDir(dir) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
	return os.Remove(dir) == nil
}

func parseMergeOldName(name string) (nonce, slug string, ok bool) {
	rest, found := strings.CutPrefix(name, ".merge-old-")
	if !found {
		return "", "", false
	}
	nonce, slug, found = strings.Cut(rest, "-")
	if !found || nonce == "" || slug == "" {
		return "", "", false
	}
	return nonce, slug, true
}

// PruneOrphanViewDirs removes leftover merge scratch directories and any symlink-only
// views/<slug> directory absent from liveChannelSlugs (e.g. after restoring an older
// backup or importing a handoff) without ever touching user-placed regular files.
func (m *Manager) PruneOrphanViewDirs(liveChannelSlugs []string) {
	if !m.ViewsEnabled() || m.ViewsDir == "" {
		return
	}
	entries, err := os.ReadDir(m.ViewsDir)
	if err != nil {
		return
	}
	liveSet := make(map[string]bool, len(liveChannelSlugs))
	for _, slug := range liveChannelSlugs {
		liveSet[strings.ToLower(sanitizeChannelDir(slug))] = true
	}
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(m.ViewsDir, name)
		switch {
		case strings.HasPrefix(name, ".merge-stage-"):
			_ = os.RemoveAll(full)
		case strings.HasPrefix(name, ".merge-txn-") && strings.HasSuffix(name, ".json"):
			_ = os.Remove(full)
		case strings.HasPrefix(name, ".merge-old-"):
			_ = sweepMergeBackupDir(full, "")
		case strings.HasPrefix(name, "."):
			continue
		default:
			if !liveSet[strings.ToLower(name)] {
				_ = removeSymlinkOnlyDir(full)
			}
		}
	}
}

// CheckMergeTargetViewAvailable verifies without mutating disk that views/<targetSlug>
// is either absent, one of the merged sources, or disposable (empty/.DS_Store/broken symlinks).
func (m *Manager) CheckMergeTargetViewAvailable(sourceSlugs []string, targetSlug string) error {
	if !m.ViewsEnabled() || m.ViewsDir == "" {
		return nil
	}
	targetDir := sanitizeChannelDir(targetSlug)
	for _, s := range sourceSlugs {
		if strings.EqualFold(sanitizeChannelDir(s), targetDir) {
			return nil
		}
	}
	dstDir := filepath.Join(m.ViewsDir, targetDir)
	st, err := os.Lstat(dstDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() || !isDisposableViewsDir(dstDir) {
		return os.ErrExist
	}
	return nil
}

// CleanupStaleMergeViews sweeps leftover merge scratch dirs without DB context.
// Prefer ReconcileMergeViews(liveChannelSlugs) on daemon startup so crashes between
// the views swap and SQLite COMMIT restore pre-merge source directories cleanly.
func (m *Manager) CleanupStaleMergeViews() {
	m.ReconcileMergeViews(nil)
}

// ReconcileMergeViews reconciles interrupted channel-merge view swaps against the
// authoritative live channel slugs from SQLite:
//   - If SQLite rolled back before COMMIT, removes uncommitted symlink-only target dirs
//     and restores .merge-old-* backups back to their live views/<slug> locations.
//   - If SQLite committed before crashing, preserves views/<target> and cleans up
//     .merge-old-* backups without ever deleting user-placed regular files.
func (m *Manager) ReconcileMergeViews(liveChannelSlugs []string) {
	// Recover interrupted swaps even if this run cannot create new links.
	if m == nil || !m.EnableViewsMirror || m.ViewsDir == "" {
		return
	}
	entries, err := os.ReadDir(m.ViewsDir)
	if err != nil {
		return
	}

	var liveSet map[string]bool
	if liveChannelSlugs != nil {
		liveSet = make(map[string]bool, len(liveChannelSlugs))
		for _, slug := range liveChannelSlugs {
			liveSet[strings.ToLower(sanitizeChannelDir(slug))] = true
		}
	}

	type oldBackup struct {
		name string
		path string
		slug string
	}
	backupsByNonce := make(map[string][]oldBackup)
	var journalFiles []string
	hadMergeArtifacts := false

	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(m.ViewsDir, name)
		switch {
		case strings.HasPrefix(name, ".merge-stage-"):
			hadMergeArtifacts = true
			_ = os.RemoveAll(full)
		case strings.HasPrefix(name, ".merge-txn-") && strings.HasSuffix(name, ".json"):
			hadMergeArtifacts = true
			journalFiles = append(journalFiles, name)
		default:
			if nonce, slug, ok := parseMergeOldName(name); ok {
				hadMergeArtifacts = true
				backupsByNonce[nonce] = append(backupsByNonce[nonce], oldBackup{
					name: name,
					path: full,
					slug: slug,
				})
			}
		}
	}

	restoreBackup := func(b oldBackup, replaceSymlinkOnly bool) {
		orig := filepath.Join(m.ViewsDir, b.slug)
		if _, err := os.Lstat(orig); os.IsNotExist(err) {
			_ = os.Rename(b.path, orig)
			return
		}
		if replaceSymlinkOnly && removeSymlinkOnlyDir(orig) {
			_ = os.Rename(b.path, orig)
			return
		}
		_ = sweepMergeBackupDir(b.path, orig)
	}

	// 1. Reconcile journaled transactions first using authoritative SQLite state.
	handledNonces := make(map[string]bool, len(journalFiles))
	for _, jf := range journalFiles {
		nonce := strings.TrimSuffix(strings.TrimPrefix(jf, ".merge-txn-"), ".json")
		jPath := filepath.Join(m.ViewsDir, jf)
		if liveSet == nil {
			_ = os.Remove(jPath)
			continue
		}
		raw, rErr := os.ReadFile(jPath)
		var j mergeViewJournal
		if rErr != nil || json.Unmarshal(raw, &j) != nil || j.TargetSlug == "" {
			_ = os.Remove(jPath)
			continue
		}
		handledNonces[nonce] = true
		committed := liveSet[strings.ToLower(j.TargetSlug)]
		if committed {
			for _, src := range j.SourceSlugs {
				if !strings.EqualFold(src, j.TargetSlug) && liveSet[strings.ToLower(src)] {
					committed = false
					break
				}
			}
		}
		dstDir := filepath.Join(m.ViewsDir, j.TargetSlug)
		if committed {
			for _, b := range backupsByNonce[nonce] {
				_ = sweepMergeBackupDir(b.path, dstDir)
			}
		} else {
			_ = removeSymlinkOnlyDir(dstDir)
			for _, b := range backupsByNonce[nonce] {
				if liveSet[strings.ToLower(b.slug)] {
					restoreBackup(b, true)
				} else {
					_ = sweepMergeBackupDir(b.path, "")
				}
			}
		}
		_ = os.Remove(jPath)
	}

	// 2. Reconcile any unjournaled .merge-old-<nonce>-<slug> backups.
	for nonce, group := range backupsByNonce {
		if handledNonces[nonce] {
			continue
		}
		if liveSet == nil {
			for _, b := range group {
				_ = sweepMergeBackupDir(b.path, "")
			}
			continue
		}
		allLive := true
		for _, b := range group {
			if !liveSet[strings.ToLower(b.slug)] {
				allLive = false
				break
			}
		}
		for _, b := range group {
			if liveSet[strings.ToLower(b.slug)] {
				restoreBackup(b, allLive)
			} else {
				_ = sweepMergeBackupDir(b.path, "")
			}
		}
	}

	// 3. If an interrupted merge left an orphan symlink-only views/<slug> dir whose
	// channel does not exist in SQLite, sweep it so retrying the merge never hits 409.
	if liveSet != nil && hadMergeArtifacts {
		freshEntries, err := os.ReadDir(m.ViewsDir)
		if err == nil {
			for _, e := range freshEntries {
				name := e.Name()
				if strings.HasPrefix(name, ".") || liveSet[strings.ToLower(name)] {
					continue
				}
				_ = removeSymlinkOnlyDir(filepath.Join(m.ViewsDir, name))
			}
		}
	}
}

// ViewSymlinkPath returns the deterministic path under views/<channel-slug>/ for an attachment.
func (m *Manager) ViewSymlinkPath(channelSlug, blobHash, linkedPath, filename string, createdAt time.Time) string {
	chDir := filepath.Join(m.ViewsDir, sanitizeChannelDir(channelSlug))
	rawBase := filepath.Base(strings.TrimSpace(filename))
	rawExt := filepath.Ext(rawBase)
	rawStem := strings.TrimSuffix(rawBase, rawExt)
	if rawStem == "" && strings.HasPrefix(rawBase, ".") {
		rawStem = rawBase
		rawExt = ""
	}
	ext := sanitizeExt(rawExt)
	base := sanitizeName(rawStem)
	if len(base) > 64 {
		base = base[:64]
	}

	shortHash := blobHash
	if linkedPath != "" {
		// Equal bytes in different folders must retain distinct mirror targets.
		sum := sha256.Sum256([]byte(linkedPath))
		shortHash = hex.EncodeToString(sum[:4])
	}
	if len(shortHash) > 8 {
		shortHash = shortHash[:8]
	}
	if shortHash == "" {
		shortHash = "link"
	}
	linkName := fmt.Sprintf("%s_%s_%s%s", createdAt.UTC().Format("2006-01-02"), base, shortHash, ext)
	return filepath.Join(chDir, linkName)
}

// EnsureViewSymlink creates a human-readable symlink inside views/<channel-slug>/<date>_<filename>
// pointing at the canonical local blob (or linked file). Remote-only files have no link.
func (m *Manager) EnsureViewSymlink(channelSlug, storageMode, blobHash, linkedPath, filename string, createdAt time.Time) error {
	if !m.ViewsEnabled() {
		return nil
	}
	linkPath := m.ViewSymlinkPath(channelSlug, blobHash, linkedPath, filename, createdAt)
	chDir := filepath.Dir(linkPath)
	relTarget := m.viewTarget(chDir, storageMode, blobHash, linkedPath)
	if relTarget == "" {
		return nil
	}
	if err := os.MkdirAll(chDir, 0o755); err != nil {
		return err
	}
	if previous, err := os.Readlink(linkPath); err == nil {
		if previous == relTarget {
			return nil
		}
		// Keep the old link if symlinks are no longer available after a drive change.
		tmp := filepath.Join(chDir, ".view-"+randomHex8())
		if created, err := m.createViewSymlink(relTarget, tmp); !created {
			return err
		}
		if err := os.Rename(tmp, linkPath); err != nil {
			_ = os.Remove(tmp)
			return err
		}
		return nil
	} else if _, statErr := os.Lstat(linkPath); statErr == nil {
		return nil
	}
	_, err := m.createViewSymlink(relTarget, linkPath)
	return err
}

var unsafeNameRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
var channelDirRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func sanitizeChannelDir(slug string) string {
	trimmed := strings.TrimSpace(slug)
	if channelDirRe.MatchString(trimmed) {
		return trimmed
	}
	return sanitizeName(trimmed)
}

func sanitizeExt(ext string) string {
	if ext == "" || ext == "." {
		return ""
	}
	clean := unsafeNameRe.ReplaceAllString(strings.TrimPrefix(ext, "."), "")
	clean = strings.Trim(clean, "._-")
	if clean == "" || len(clean) > 16 {
		return ""
	}
	return "." + strings.ToLower(clean)
}

func sanitizeName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == "/" {
		return "file"
	}
	s := unsafeNameRe.ReplaceAllString(name, "_")
	s = strings.Trim(s, "._")
	if s == "" {
		return "file"
	}
	return s
}

// ClassifyAttachment determines the canonical media kind and MIME type from filename and sniffed MIME.
func ClassifyAttachment(filename, mimeType string) (kind string, normalizedMime string) {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	ext := strings.ToLower(filepath.Ext(filename))

	if mt == "" || mt == "application/octet-stream" {
		if byExt := mime.TypeByExtension(ext); byExt != "" {
			mt = strings.ToLower(strings.Split(byExt, ";")[0])
		}
	}

	// Handle common extensions whose OS MIME tables vary across platforms
	switch ext {
	case ".wav", ".wave":
		mt = "audio/wav"
	case ".flac":
		mt = "audio/flac"
	case ".aif", ".aiff":
		mt = "audio/aiff"
	case ".ogg", ".opus":
		if mt != "video/ogg" {
			mt = "audio/ogg"
		}
	case ".ogv":
		mt = "video/ogg"
	case ".m4a":
		mt = "audio/mp4"
	case ".mp3":
		mt = "audio/mpeg"
	case ".mp4", ".m4v":
		mt = "video/mp4"
	case ".mov":
		mt = "video/quicktime"
	case ".webm":
		if !strings.HasPrefix(mt, "audio/") {
			mt = "video/webm"
		}
	case ".mkv":
		mt = "video/x-matroska"
	case ".webp":
		mt = "image/webp"
	case ".avif":
		mt = "image/avif"
	case ".heic":
		mt = "image/heic"
	case ".heif":
		mt = "image/heif"
	case ".svg":
		mt = "image/svg+xml"
	case ".pdf":
		mt = "application/pdf"
	case ".epub":
		return "document", "application/epub+zip"
	case ".mid", ".midi":
		return "file", "audio/midi"
	case ".psd":
		return "file", "image/vnd.adobe.photoshop"
	case ".ttf", ".otf", ".woff", ".woff2":
		return "file", "font/" + ext[1:]
	case ".md", ".markdown":
		mt = "text/markdown"
	}

	if mt == "" {
		mt = "application/octet-stream"
	}

	switch {
	case strings.HasPrefix(mt, "image/"):
		return "image", mt
	case strings.HasPrefix(mt, "video/"):
		return "video", mt
	case strings.HasPrefix(mt, "audio/"):
		return "audio", mt
	case mt == "application/pdf" || strings.HasPrefix(mt, "text/") ||
		ext == ".doc" || ext == ".docx" || ext == ".xls" || ext == ".xlsx" || ext == ".ppt" || ext == ".pptx":
		return "document", mt
	default:
		return "file", mt
	}
}
