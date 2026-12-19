package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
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
	}
	mgr.Store = &routerStore{m: mgr}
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
		if linkedPath == "" {
			return nil, 0, ErrSourceOffline
		}
		f, err := os.Open(linkedPath)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, 0, ErrSourceOffline
			}
			return nil, 0, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, 0, err
		}
		if st.IsDir() {
			f.Close()
			return nil, 0, ErrSourceOffline
		}
		return f, st.Size(), nil
	}
	return m.Store.Open(ctx, blobHash)
}

// CheckLinkedOnline checks whether a linked file is currently accessible on disk.
func (m *Manager) CheckLinkedOnline(linkedPath string) bool {
	if linkedPath == "" {
		return false
	}
	st, err := os.Stat(linkedPath)
	return err == nil && !st.IsDir()
}

// RenameChannelViews moves the directory at the same depth, preserving relative
// symlinks. The caller holds the exclusive ingest lock until commit or undo.
func (m *Manager) RenameChannelViews(oldSlug, newSlug string) (func() error, error) {
	if !m.EnableViewsMirror || oldSlug == newSlug {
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
	if len(shortHash) > 8 {
		shortHash = shortHash[:8]
	}
	if shortHash == "" {
		if linkedPath != "" {
			sum := sha256.Sum256([]byte(linkedPath))
			shortHash = hex.EncodeToString(sum[:4])
		} else {
			shortHash = "link"
		}
	}
	linkName := fmt.Sprintf("%s_%s_%s%s", createdAt.UTC().Format("2006-01-02"), base, shortHash, ext)
	return filepath.Join(chDir, linkName)
}

// EnsureViewSymlink creates a human-readable symlink inside views/<channel-slug>/<date>_<filename>
// pointing at the canonical local blob (or linked file). Remote-only files have no link.
func (m *Manager) EnsureViewSymlink(channelSlug, storageMode, blobHash, linkedPath, filename string, createdAt time.Time) error {
	if !m.EnableViewsMirror {
		return nil
	}
	var target string
	if storageMode == "linked" {
		target = linkedPath
	} else if lp, ok := m.OriginalLocalPath(blobHash); ok {
		target = lp
	}
	if target == "" {
		return nil
	}

	linkPath := m.ViewSymlinkPath(channelSlug, blobHash, linkedPath, filename, createdAt)
	chDir := filepath.Dir(linkPath)
	if err := os.MkdirAll(chDir, 0o755); err != nil {
		return err
	}

	relTarget, err := filepath.Rel(chDir, target)
	if err != nil {
		relTarget = target
	}
	if previous, err := os.Readlink(linkPath); err == nil {
		if previous == relTarget {
			return nil
		}
		_ = os.Remove(linkPath)
	} else if _, statErr := os.Lstat(linkPath); statErr == nil {
		return nil
	}
	return os.Symlink(relTarget, linkPath)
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
