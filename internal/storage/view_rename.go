package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type ViewAttachmentInfo struct {
	ID          string
	AttachedAt  time.Time
	ChannelSlug string
	StorageMode string
	BlobHash    string
	LinkedPath  string
	Filename    string
	CreatedAt   time.Time
}

func (m *Manager) viewTarget(dir, mode, hash, linkedPath string) string {
	if mode == "linked" {
		// A canonical external path and the hub may use different aliases for a mount.
		return linkedPath
	}
	target, _ := m.OriginalLocalPath(hash)
	if target != "" {
		if rel, err := filepath.Rel(dir, target); err == nil {
			return rel
		}
	}
	return target
}

func (m *Manager) viewPath(a ViewAttachmentInfo, at time.Time) string {
	return m.ViewSymlinkPath(a.ChannelSlug, a.BlobHash, a.LinkedPath, a.Filename, at)
}

// An attachment added later can have a different mirror date from its parent.
func (m *Manager) findView(a ViewAttachmentInfo, target string) (string, time.Time, error) {
	var previous string
	for _, at := range []time.Time{a.AttachedAt, a.CreatedAt} {
		base := m.viewPath(a, at)
		if base == previous {
			break
		}
		previous = base
		// A blocker may have disappeared since this link was created.
		for path := range viewCandidates(base, a.ID) {
			match, err := matchesView(path, target)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", at, err
			}
			if match {
				return path, at, nil
			}
		}
	}
	return "", a.CreatedAt, nil
}

func (m *Manager) FindViewSymlink(a ViewAttachmentInfo) string {
	if !m.ViewsEnabled() {
		return ""
	}
	dir := filepath.Dir(m.viewPath(a, a.CreatedAt))
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return ""
	}
	target := m.viewTarget(dir, a.StorageMode, a.BlobHash, a.LinkedPath)
	path, _, _ := m.findView(a, target)
	return path
}

// RenameViewSymlink runs under the exclusive ingest lock through commit or undo.
// Only the link moves. Its target may be relative or on an unmounted drive.
func (m *Manager) RenameViewSymlink(a ViewAttachmentInfo, name string, peers []ViewAttachmentInfo) (func() error, error) {
	if !m.ViewsEnabled() {
		return nil, nil
	}
	dir := filepath.Dir(m.viewPath(a, a.CreatedAt))
	if st, err := os.Lstat(dir); err == nil && !st.IsDir() {
		return nil, fmt.Errorf("channel view %q is not a directory", a.ChannelSlug)
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	target := m.viewTarget(dir, a.StorageMode, a.BlobHash, a.LinkedPath)
	old, at, err := m.findView(a, target)
	if err != nil {
		return nil, err
	}
	if old != "" {
		target, err = os.Readlink(old)
		if err != nil {
			return nil, err
		}
	} else if target == "" {
		return nil, nil
	} else if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	next := m.ViewSymlinkPath(a.ChannelSlug, a.BlobHash, a.LinkedPath, name, at)
	next, exists, err := viewDestination(next, a.ID, target)
	if err != nil || old == next {
		return nil, err
	}
	shared := false
	if old != "" {
		src, err := os.Lstat(old)
		if err != nil {
			return nil, err
		}
		for _, peer := range peers {
			path, _, err := m.findView(peer, target)
			if err != nil {
				return nil, err
			}
			if path == "" {
				continue
			}
			if st, err := os.Lstat(path); err == nil && os.SameFile(st, src) {
				shared = true
				break
			}
		}
		if exists {
			// Case-only renames can resolve to the same link on macOS.
			dst, err := os.Lstat(next)
			if err != nil {
				return nil, err
			}
			if os.SameFile(src, dst) {
				exists = false
				shared = false
			}
		}
	}
	switch {
	case old == "" || shared:
		if exists {
			return nil, nil
		}
		if created, err := m.createViewSymlink(target, next); !created {
			return nil, err
		}
		return func() error { return os.Remove(next) }, nil
	case exists:
		if err := os.Remove(old); err != nil {
			return nil, err
		}
		return func() error {
			_, err := m.createViewSymlink(target, old)
			return err
		}, nil
	default:
		if err := os.Rename(old, next); err != nil {
			return nil, err
		}
		return func() error { return os.Rename(next, old) }, nil
	}
}
