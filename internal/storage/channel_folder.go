package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

type ChannelFolder struct {
	Path     string
	Identity string
}

var (
	ErrInvalidFolder     = errors.New("Choose an existing folder on the hub using its full path.")
	ErrProtectedFolder   = errors.New("Choose a folder outside system folders and the hub’s own storage.")
	ErrFolderUnavailable = errors.New("The channel folder is unavailable. Reconnect the drive or check the folder and its permissions on the hub.")
)

func protectedFolder(dir string) bool {
	if filepath.Dir(dir) == dir {
		return true
	}
	path := strings.ToLower(filepath.ToSlash(strings.TrimPrefix(dir, filepath.VolumeName(dir))))
	switch path {
	case "/users", "/home", "/root", "/volumes", "/mnt", "/media", "/tmp", "/private", "/private/tmp",
		"/var", "/private/var", "/var/tmp", "/private/var/tmp", "/var/folders", "/private/var/folders":
		return true
	}
	for _, base := range []string{
		"/etc", "/private/etc", "/system", "/library", "/applications", "/bin", "/sbin", "/usr", "/boot", "/dev", "/proc", "/sys", "/run",
		"/var/db", "/private/var/db", "/var/lib", "/var/run", "/private/var/run", "/var/log", "/private/var/log",
		"/windows", "/program files", "/program files (x86)", "/programdata",
	} {
		if path == base || strings.HasPrefix(path, base+"/") {
			return true
		}
	}
	return false
}

func (m *Manager) openFolder(path string) (*os.Root, string, error) {
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) || strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return nil, "", ErrInvalidFolder
	}
	for _, part := range strings.Split(filepath.ToSlash(path), "/") {
		if part == ".." {
			return nil, "", ErrInvalidFolder
		}
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return nil, "", ErrInvalidFolder
	}
	if protectedFolder(real) || blobDirsOverlap(real, m.DataDir) || blobDirsOverlap(real, m.CurrentBlobDir()) {
		return nil, "", ErrProtectedFolder
	}
	root, err := os.OpenRoot(real)
	if err != nil {
		return nil, "", ErrInvalidFolder
	}
	dir, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, "", ErrFolderUnavailable
	}
	defer dir.Close()
	opened, err := dir.Stat()
	atPath, pathErr := os.Lstat(real)
	canonical, resolveErr := filepath.EvalSymlinks(real)
	if err != nil || pathErr != nil || resolveErr != nil || canonical != real || !os.SameFile(opened, atPath) {
		root.Close()
		return nil, "", ErrFolderUnavailable
	}
	id, err := folderIdentity(dir)
	if err != nil {
		root.Close()
		return nil, "", ErrFolderUnavailable
	}
	return root, id, nil
}

func (m *Manager) BindChannelFolder(path string) (ChannelFolder, error) {
	root, id, err := m.openFolder(path)
	if err != nil {
		return ChannelFolder{}, err
	}
	defer root.Close()
	// Exercise the exact no-replace operation required for uploads on this volume.
	probe := ".wzyrm-tmp-" + rand.Text()
	f, err := root.OpenFile(probe, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		log.Printf("test channel folder write: %v", err)
		return ChannelFolder{}, ErrFolderUnavailable
	}
	defer root.Remove(probe)
	if err = f.Close(); err == nil {
		err = root.Link(probe, probe+"-link")
		if err == nil {
			err = root.Remove(probe + "-link")
		}
	}
	if err != nil {
		log.Printf("test channel folder link: %v", err)
		return ChannelFolder{}, errors.New("Choose a writable folder on a drive that supports hard links.")
	}
	return ChannelFolder{Path: root.Name(), Identity: id}, nil
}

// A directory left behind at a mount point must never receive the drive's files.
func (m *Manager) OpenChannelFolder(folder ChannelFolder) (*os.Root, error) {
	root, id, err := m.openFolder(folder.Path)
	if err != nil {
		return nil, ErrFolderUnavailable
	}
	if root.Name() != folder.Path || id != folder.Identity {
		root.Close()
		return nil, ErrFolderUnavailable
	}
	return root, nil
}

type StagedFolderFile struct {
	root            *os.Root
	temp, published string
	info            os.FileInfo
	Hash            string
	Size            int64
}

func StageFolderFile(ctx context.Context, root *os.Root, src io.Reader) (*StagedFolderFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	staged := &StagedFolderFile{root: root, temp: ".wzyrm-tmp-" + rand.Text()}
	f, err := root.OpenFile(staged.temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		log.Printf("stage channel file: %v", err)
		return nil, ErrFolderUnavailable
	}
	opened, err := f.Stat()
	if err != nil {
		f.Close()
		_ = root.Remove(staged.temp)
		return nil, ErrFolderUnavailable
	}
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	h := sha256.New()
	staged.Size, err = io.Copy(io.MultiWriter(f, h), src)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close(), ctx.Err())
	// Windows can defer updating the last write time until the writer closes.
	staged.info, _ = root.Lstat(staged.temp)
	if staged.info == nil || !os.SameFile(opened, staged.info) {
		return nil, ErrFolderUnavailable
	}
	if err != nil || staged.info.Size() != staged.Size {
		log.Printf("finish channel file: %v", err)
		_ = root.Remove(staged.temp)
		return nil, ErrFolderUnavailable
	}
	staged.Hash = hex.EncodeToString(h.Sum(nil))
	return staged, nil
}

func (f *StagedFolderFile) matches(name string) bool {
	info, err := f.root.Lstat(name)
	return err == nil && os.SameFile(info, f.info) && info.Size() == f.Size && info.ModTime().Equal(f.info.ModTime())
}

// Publish runs only after the transaction checks the capture receipt and destination.
// Link, unlike Rename, cannot replace a conflicting file or dangling symlink.
func (f *StagedFolderFile) Publish(ctx context.Context, filename string, reserved func(path string, caseInsensitive bool) (bool, error)) (string, error) {
	name := SafeFilename(filename)
	if strings.HasPrefix(name, ".") {
		name = "_" + name
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	dir, err := f.root.Stat(".")
	atPath, pathErr := os.Lstat(f.root.Name())
	if err != nil || pathErr != nil || !os.SameFile(dir, atPath) || !f.matches(f.temp) {
		return "", ErrFolderUnavailable
	}
	caseInsensitive := f.matches(strings.ToUpper(f.temp))
	for n := 1; n <= 10000; n++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if n > 1 {
			name = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
		path := filepath.Join(f.root.Name(), name)
		if reserved != nil {
			if _, err := f.root.Lstat(name); err == nil {
				continue
			}
			if taken, err := reserved(path, caseInsensitive); err != nil {
				return "", err
			} else if taken {
				continue
			}
		}
		err := f.root.Link(f.temp, name)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			log.Printf("publish channel file: %v", err)
			return "", ErrFolderUnavailable
		}
		if !f.matches(name) {
			return "", ErrFolderUnavailable
		}
		f.published = name
		return path, nil
	}
	return "", ErrFolderUnavailable
}

func (f *StagedFolderFile) Finish(committed bool) {
	if !committed && f.published != "" && f.matches(f.published) {
		_ = f.root.Remove(f.published)
	}
	if f.matches(f.temp) {
		_ = f.root.Remove(f.temp)
	}
}

// HashFolderFile pins the open directory and refuses links and files changed during the scan.
func HashFolderFile(ctx context.Context, root *os.Root, name string) (string, int64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return "", 0, ErrSourceOffline
	}
	f, err := root.Open(name)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) {
		return "", 0, ErrSourceOffline
	}
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, info.Size()+1))
	if err != nil {
		return "", 0, err
	}
	after, err := os.Lstat(filepath.Join(root.Name(), name))
	if err != nil || !os.SameFile(info, after) || n != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return "", 0, ErrSourceOffline
	}
	return hex.EncodeToString(hash.Sum(nil)), n, ctx.Err()
}
