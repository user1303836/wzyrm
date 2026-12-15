package backup

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/storage"
)

const folder = "folder"

var (
	errFolder   = errors.New("backup folder unavailable. Reconnect the drive or check the folder on the hub")
	errOverlap  = errors.New("choose a separate folder outside your live library")
	errQuota    = errors.New("storage is full. Free up space and retry")
	errAuth     = errors.New("sign-in expired. Reconnect your backup account")
	errProvider = errors.New("could not reach the backup provider. Check your connection and retry")
	errAccount  = errors.New("this is a different account. Reconnect the original account or set up a new backup")
)

type Object struct {
	Name     string
	ID       string
	Size     int64
	Revision string
}

// Destinations see opaque names and at most one encrypted block per request.
type Destination interface {
	List(context.Context) (map[string]Object, error)
	Get(context.Context, Object) ([]byte, error)
	Put(context.Context, string, []byte) (Object, error)
	Delete(context.Context, Object) error
	Close() error
}

func readBlock(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, blockSize+overhead+1))
	if err != nil || len(data) > blockSize+overhead {
		return nil, errIntegrity
	}
	return data, nil
}

type atomicDir interface {
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Remove(string) error
	Rename(string, string) error
}

func writeAtomic(root atomicDir, name string, data []byte) error {
	tmp := "tmp-" + randomID()
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

func syncedFolder(path string) bool {
	clean := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	for _, marker := range []string{"com~apple~clouddocs", "/icloud drive", "/dropbox", "/onedrive", "/google drive", "/googledrive", "/cloudstorage/"} {
		if strings.Contains(clean, marker) {
			return true
		}
	}
	return false
}

func within(path, base string) bool {
	rel, err := filepath.Rel(base, path)
	return err == nil && filepath.IsLocal(rel)
}

func (m *Manager) sameVolume(path string) bool {
	return storage.SameFilesystem(path, m.cfg.DataDir) || storage.SameFilesystem(path, m.store.CurrentBlobDir())
}

func (m *Manager) checkFolder(raw string) (string, error) {
	path := filepath.Clean(config.ExpandHome(strings.TrimSpace(raw)))
	if !filepath.IsAbs(path) {
		return "", errFolder
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errFolder
	}
	if st, err := os.Stat(real); err != nil || !st.IsDir() {
		return "", errFolder
	}
	for _, base := range []string{m.cfg.DataDir, m.cfg.TempDir(), m.store.CurrentBlobDir()} {
		if abs, err := filepath.EvalSymlinks(base); err == nil {
			if within(real, abs) || within(abs, real) {
				return "", errOverlap
			}
		}
	}
	return real, nil
}

func (m *Manager) initFolder(c *BackupConfig, reviewID string) error {
	path, err := m.checkFolder(c.Destination)
	if err != nil {
		return err
	}
	parent, err := os.OpenRoot(path)
	if err != nil {
		return errFolder
	}
	defer parent.Close()
	if reviewID != "" {
		m.mu.Lock()
		review := m.folders[reviewID]
		m.mu.Unlock()
		if info, err := parent.Stat("."); err != nil || time.Now().After(review.expires) || !os.SameFile(info, review.info) {
			return errors.New("the backup folder changed or the review expired. Choose the folder again")
		}
	}
	c.Destination = path
	c.SyncedFolder = c.SyncedFolder || syncedFolder(path)
	c.SameVolumeAsStorage = m.sameVolume(path)
	root := ResolveBackupRoot(path)
	c.Root = root
	_, legacyErr := readManifest(root)
	c.LegacyAvailable = legacyErr == nil
	rel, err := filepath.Rel(path, root)
	if err != nil || !filepath.IsLocal(rel) {
		return errFolder
	}
	for _, dir := range []string{rel, filepath.Join(rel, "encrypted")} {
		if dir != "." {
			if err := parent.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
				return errFolder
			}
		}
		if st, err := parent.Lstat(dir); err != nil || !st.IsDir() {
			return errFolder
		}
	}
	// A missing marker after setup must never cause a substitute directory to be made.
	marker := filepath.Join(rel, "encrypted", "hub-"+c.KeyID)
	if err := parent.Mkdir(marker, 0o700); err != nil && !os.IsExist(err) {
		return errFolder
	}
	if st, err := parent.Lstat(marker); err != nil || !st.IsDir() {
		return errFolder
	}
	return nil
}

type folderRoot interface {
	atomicDir
	FS() fs.FS
	Name() string
	Open(string) (*os.File, error)
	Lstat(string) (os.FileInfo, error)
	Close() error
}

type folderDestination struct{ folderRoot }

func openFolder(root, keyID string) (Destination, error) {
	r, err := os.OpenRoot(filepath.Join(root, "encrypted"))
	if err != nil {
		return nil, errFolder
	}
	if keyID != "" {
		if st, err := r.Lstat("hub-" + keyID); err != nil || !st.IsDir() {
			r.Close()
			return nil, errFolder
		}
	}
	return &folderDestination{r}, nil
}

func folderObject(info os.FileInfo) Object {
	return Object{Name: info.Name(), Size: info.Size(), Revision: strconv.FormatInt(info.ModTime().UnixNano(), 10)}
}

func (d *folderDestination) List(ctx context.Context) (map[string]Object, error) {
	entries, err := fs.ReadDir(d.FS(), ".")
	if err != nil {
		return nil, errFolder
	}
	result := make(map[string]Object)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !objectName.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil, errFolder
		}
		result[entry.Name()] = folderObject(info)
	}
	return result, nil
}

func (d *folderDestination) Get(ctx context.Context, o Object) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := d.Open(o.Name)
	if err != nil {
		return nil, errMissing
	}
	defer f.Close()
	return readBlock(f)
}

func (d *folderDestination) Put(ctx context.Context, name string, data []byte) (Object, error) {
	if err := ctx.Err(); err != nil {
		return Object{}, err
	}
	if err := writeAtomic(d.folderRoot, name, data); err != nil {
		if free, ok := storage.DiskFreeBytes(d.Name()); ok && free < int64(len(data)) {
			return Object{}, errQuota
		}
		return Object{}, errFolder
	}
	info, err := d.Lstat(name)
	if err != nil {
		return Object{}, errFolder
	}
	return folderObject(info), nil
}

func (d *folderDestination) Delete(ctx context.Context, o Object) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := d.Remove(o.Name); err != nil {
		return errFolder
	}
	return nil
}
