package backup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	ConfigMetaKey = "backup.config"
	StatusMetaKey = "backup.status"
	KeepSnapshots = 7
)

var (
	errBusy        = errors.New("another backup or restore is in progress")
	errInterrupted = errors.New("operation interrupted. Retry when ready")
	errSetup       = errors.New("set up encrypted backups and save your recovery key first")
	errLinked      = errors.New("some linked originals are unavailable. Reconnect the drive and retry")
	errSource      = errors.New("a library file is unavailable or has changed. Check the originals and retry")
	errSpace       = errors.New("not enough free space to safely restore this library")
	errSnapshot    = errors.New("the database snapshot is damaged or belongs to another library")
	errSecrets     = errors.New("cannot access the hub’s private backup keys")
	errState       = errors.New("could not save backup settings on the hub")
)

type BackupConfig struct {
	Provider               string `json:"provider,omitempty"`
	Destination            string `json:"destination"`
	Label                  string `json:"label,omitempty"`
	Enabled                bool   `json:"enabled"`
	IntervalHours          int    `json:"interval_hours"`
	IncludeLinkedOriginals bool   `json:"include_linked_originals"`
	SyncedFolder           bool   `json:"synced_folder"`
	SameVolumeAsStorage    bool   `json:"same_volume_as_storage"`
	LegacyAvailable        bool   `json:"legacy_available"`
	LibraryID              string `json:"library_id,omitempty"`
	Root                   string `json:"root,omitempty"`
	KeyID                  string `json:"key_id,omitempty"`
}

type Setup struct {
	BackupConfig
	RecoveryKey  string `json:"recovery_key"`
	KeySaved     bool   `json:"key_saved"`
	ConnectionID string `json:"connection_id"`
	ReviewID     string `json:"review_id"`
}

type Coverage struct {
	Items             int64 `json:"items"`
	Managed           int64 `json:"managed"`
	ManagedBytes      int64 `json:"managed_bytes"`
	LinkedBytes       int64 `json:"linked_bytes"`
	LinkedIncluded    int   `json:"linked_included"`
	LinkedExcluded    int   `json:"linked_excluded"`
	LinkedUnavailable int   `json:"linked_unavailable"`
}

type Manifest struct {
	LibraryID      string    `json:"library_id"`
	LibraryName    string    `json:"library_name,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	LatestSnapshot string    `json:"latest_snapshot"`
	DBSHA256       string    `json:"db_sha256"`
	BlobCount      int64     `json:"blob_count"`
	TotalBytes     int64     `json:"total_bytes"`
	Version        string    `json:"version"`
	Coverage       Coverage  `json:"coverage"`
}

type Progress struct {
	Phase     string `json:"phase,omitempty"`
	Completed int64  `json:"completed"`
	Total     int64  `json:"total"`
}

type BackupStatus struct {
	BackupConfig
	Host                    string     `json:"host"`
	Encrypted               bool       `json:"encrypted"`
	Running                 bool       `json:"running"`
	Progress                Progress   `json:"progress"`
	LastRunAt               *time.Time `json:"last_run_at,omitempty"`
	LastAttemptAt           *time.Time `json:"last_attempt_at,omitempty"`
	LastSuccessAt           *time.Time `json:"last_success_at,omitempty"`
	LastVerifiedAt          *time.Time `json:"last_verified_at,omitempty"`
	LastDeepVerifyAttemptAt *time.Time `json:"last_deep_verify_attempt_at,omitempty"`
	LastDeepVerifyError     string     `json:"last_deep_verify_error,omitempty"`
	LastDeepVerifyAt        *time.Time `json:"last_deep_verify_at,omitempty"`
	NextDeepVerifyAt        *time.Time `json:"next_deep_verify_at,omitempty"`
	VerificationLevel       string     `json:"verification_level"`
	LastStatus              string     `json:"last_status"`
	LastError               string     `json:"last_error,omitempty"`
	Warning                 string     `json:"warning,omitempty"`
	RetryAt                 *time.Time `json:"retry_at,omitempty"`
	ProtectedItems          int64      `json:"protected_items"`
	DatabaseBytes           int64      `json:"database_bytes"`
	ProtectedBytes          int64      `json:"protected_bytes"`
	ProtectedBlobs          int64      `json:"protected_blobs"`
	SnapshotsCount          int        `json:"snapshots_count"`
	Coverage                Coverage   `json:"coverage"`
}

type statusRecord struct {
	BackupStatus
	Failures       int
	VerifyFailures int
	Verifying      bool
	Suspect        string
	Pending        string
	Retained       []string
}

type folderReview struct {
	info    os.FileInfo
	expires time.Time
}

type Manager struct {
	cfg   *config.Config
	db    *db.DB
	store *storage.Manager

	mu       sync.Mutex
	cancel   context.CancelFunc
	progress Progress
	issued   map[string]time.Time
	folders  map[string]folderReview
	oauth    *authorizer
	diskFree func(string) (int64, bool)
}

func NewManager(cfg *config.Config, database *db.DB, store *storage.Manager) *Manager {
	return &Manager{
		cfg: cfg, db: database, store: store, oauth: newAuthorizer(cfg), diskFree: storage.DiskFreeBytes,
		issued: make(map[string]time.Time), folders: make(map[string]folderReview),
	}
}

func hostName() string {
	name, _ := os.Hostname()
	name = strings.TrimSuffix(strings.TrimSpace(name), ".local")
	if name == "" {
		return "wzyrm Hub"
	}
	return name
}

func (m *Manager) begin(ctx context.Context, phase string) (context.Context, func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return nil, nil, errBusy
	}
	ctx, m.cancel = context.WithCancel(ctx)
	m.progress = Progress{Phase: phase}
	return ctx, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.cancel()
		m.cancel = nil
		m.progress = Progress{}
	}, nil
}

func (m *Manager) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
}

func (m *Manager) advance(phase string, done, total int64) {
	m.mu.Lock()
	m.progress = Progress{Phase: phase, Completed: done, Total: total}
	m.mu.Unlock()
}

func (m *Manager) GetConfig(ctx context.Context) BackupConfig {
	var c BackupConfig
	if raw, ok, err := m.db.GetMeta(ctx, ConfigMetaKey); err == nil && ok {
		if json.Unmarshal([]byte(raw), &c) != nil {
			c = BackupConfig{}
		}
	}
	if c.IntervalHours <= 0 {
		c.IntervalHours = 24
	}
	if c.Destination != "" && c.KeyID == "" {
		c.Provider, c.LegacyAvailable, c.Enabled = folder, true, false
	}
	return c
}

func statusKey(c BackupConfig) string {
	if c.KeyID == "" {
		return StatusMetaKey
	}
	return StatusMetaKey + "." + digest([]byte(strings.Join([]string{c.LibraryID, c.Provider, c.Destination, c.KeyID}, "\x00")))
}

func (m *Manager) record(ctx context.Context, c BackupConfig) statusRecord {
	var rec statusRecord
	if raw, ok, err := m.db.GetMeta(ctx, statusKey(c)); err == nil && ok {
		if json.Unmarshal([]byte(raw), &rec) != nil || rec.Destination != c.Destination {
			rec = statusRecord{}
		}
	}
	rec.BackupConfig = c
	rec.Host, rec.Encrypted = hostName(), c.KeyID != ""
	if rec.LastStatus == "" {
		rec.LastStatus = "idle"
	}
	if rec.VerificationLevel == "" {
		rec.VerificationLevel = "unverified"
	}
	if !rec.Encrypted && rec.LastRunAt != nil {
		rec.LastAttemptAt = rec.LastRunAt
		if rec.LastStatus == "ok" {
			rec.LastSuccessAt = rec.LastRunAt
		}
	}
	rec.LastRunAt = rec.LastSuccessAt
	return rec
}

func (m *Manager) Status(ctx context.Context) BackupStatus {
	m.oauth.mu.Lock()
	m.oauth.expire()
	m.oauth.mu.Unlock()
	rec := m.record(ctx, m.GetConfig(ctx))
	st := rec.BackupStatus
	if st.LibraryID == "" {
		st.LibraryID, _ = m.db.LibraryID(ctx)
	}
	m.mu.Lock()
	st.Running = m.cancel != nil
	st.Progress = m.progress
	m.mu.Unlock()
	if rec.Verifying && !st.Running {
		st.LastDeepVerifyError = "The previous integrity check was interrupted."
	}
	if st.LastStatus == "running" && !st.Running {
		st.LastStatus = "failed"
		st.LastError = "The previous backup was interrupted. Retry when the destination is available."
	}
	return st
}

func (m *Manager) save(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil || m.db.SetMeta(ctx, key, string(b)) != nil {
		return errState
	}
	return nil
}

func (m *Manager) IssueKey() string {
	key := NewRecoveryKey()
	k, _ := parseKey(key)
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, expiry := range m.issued {
		if time.Now().After(expiry) {
			delete(m.issued, id)
		}
	}
	m.issued[k.id] = time.Now().Add(time.Hour)
	return key
}

func (m *Manager) Configure(ctx context.Context, req Setup) (BackupStatus, error) {
	op, done, err := m.begin(ctx, "configuring")
	if err != nil {
		return BackupStatus{}, err
	}
	err = m.configure(op, req)
	done()
	return m.Status(ctx), err
}

func (m *Manager) SetConfig(ctx context.Context, update BackupConfig) (BackupStatus, error) {
	return m.Configure(ctx, Setup{BackupConfig: update})
}

func (m *Manager) configure(ctx context.Context, req Setup) error {
	c := m.GetConfig(ctx)
	oldID := c.KeyID
	if req.RecoveryKey != "" {
		k, err := parseKey(req.RecoveryKey)
		if err != nil {
			return err
		}
		m.mu.Lock()
		issued := m.issued[k.id]
		m.mu.Unlock()
		if !req.KeySaved || !time.Now().Before(issued) {
			return errSetup
		}
		lib, err := m.db.LibraryID(ctx)
		if err != nil {
			return errState
		}
		if req.LibraryID != "" && req.LibraryID != lib {
			return db.ErrLibraryChanged
		}
		c = BackupConfig{Provider: req.Provider, Destination: req.Destination, Label: strings.TrimSpace(req.Label), IntervalHours: 24, SyncedFolder: req.SyncedFolder, LibraryID: lib, KeyID: k.id}
		secret := hubSecret{Key: req.RecoveryKey}
		if c.Provider == folder {
			if err := m.initFolder(&c, req.ReviewID); err != nil {
				return err
			}
		} else {
			secret.Cloud, err = m.oauth.connection(req.ConnectionID, c.Provider)
			if err != nil {
				return err
			}
			c.Destination, c.Label = secret.Cloud.ID, secret.Cloud.Account
		}
		if err := m.writeSecret(c.KeyID, secret); err != nil {
			return err
		}
	} else if c.KeyID == "" {
		return errSetup
	} else if req.ConnectionID != "" {
		cloud, err := m.oauth.connection(req.ConnectionID, c.Provider)
		if err != nil {
			return err
		}
		if cloud.ID != c.Destination {
			return errAccount
		}
		secret, err := m.readSecret(c.KeyID)
		if err != nil {
			return err
		}
		secret.Cloud, c.Label = cloud, cloud.Account
		if err := m.writeSecret(c.KeyID, secret); err != nil {
			return err
		}
	} else if req.Provider != "" && req.Provider != c.Provider {
		return errSetup
	} else if req.Destination != "" && req.Destination != c.Destination {
		if c.Provider != folder {
			return errSetup
		}
		if path, err := m.checkFolder(req.Destination); err != nil || path != c.Destination {
			return errSetup
		}
	}
	c.Enabled, c.IncludeLinkedOriginals = req.Enabled, req.IncludeLinkedOriginals
	if req.IntervalHours > 0 {
		c.IntervalHours = min(24*365, req.IntervalHours)
	}
	if err := m.save(ctx, ConfigMetaKey, c); err != nil {
		if c.KeyID != oldID {
			_ = m.forgetSecret(c.KeyID)
		}
		return err
	}
	m.mu.Lock()
	delete(m.issued, c.KeyID)
	delete(m.folders, req.ReviewID)
	m.mu.Unlock()
	m.oauth.forget(req.ConnectionID)
	if oldID != "" && oldID != c.KeyID {
		m.forgetSecret(oldID)
	}
	return nil
}

func (m *Manager) Disconnect(ctx context.Context) error {
	ctx, done, err := m.begin(ctx, "disconnecting")
	if err != nil {
		return err
	}
	defer done()
	c := m.GetConfig(ctx)
	if err := m.save(ctx, ConfigMetaKey, BackupConfig{}); err != nil {
		return err
	}
	return m.forgetSecret(c.KeyID)
}

func (m *Manager) ShouldRunScheduled(ctx context.Context) bool {
	st := m.Status(ctx)
	if !st.Enabled || !st.Encrypted || st.Running || st.Destination == "" {
		return false
	}
	if st.RetryAt != nil {
		return !time.Now().Before(*st.RetryAt)
	}
	return st.LastStatus == "failed" || st.LastSuccessAt == nil || time.Since(*st.LastSuccessAt) >= time.Duration(st.IntervalHours)*time.Hour
}

func (m *Manager) ShouldVerify(ctx context.Context) bool {
	st := m.Status(ctx)
	return st.Enabled && st.Encrypted && !st.Running && st.LastStatus == "ok" && st.NextDeepVerifyAt != nil && !time.Now().Before(*st.NextDeepVerifyAt)
}

type hubSecret struct {
	Key   string
	Cloud cloudAccount
}

func (m *Manager) secretRoot() (*os.Root, error) {
	dir := filepath.Join(m.cfg.DataDir, "backup-secrets")
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return nil, errSecrets
	}
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || restrictSecretDir(dir) != nil {
		return nil, errSecrets
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errSecrets
	}
	return r, nil
}

func (m *Manager) writeSecret(id string, v hubSecret) error {
	if !hexID.MatchString(id) {
		return errSecrets
	}
	root, err := m.secretRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	raw, err := json.Marshal(v)
	if err != nil || writeAtomic(root, id, raw) != nil {
		return errSecrets
	}
	return nil
}

func (m *Manager) readSecret(id string) (hubSecret, error) {
	var v hubSecret
	if !hexID.MatchString(id) {
		return v, errSecrets
	}
	root, err := m.secretRoot()
	if err != nil {
		return v, err
	}
	defer root.Close()
	raw, err := root.ReadFile(id)
	if err != nil || json.Unmarshal(raw, &v) != nil {
		return v, errSecrets
	}
	if k, err := parseKey(v.Key); err != nil || k.id != id {
		return v, errSecrets
	}
	return v, nil
}

func (m *Manager) forgetSecret(id string) error {
	if id == "" {
		return nil
	}
	if !hexID.MatchString(id) {
		return errSecrets
	}
	root, err := m.secretRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(id); err != nil && !os.IsNotExist(err) {
		return errSecrets
	}
	return nil
}
