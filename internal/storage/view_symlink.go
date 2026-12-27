package storage

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
)

// ViewsEnabled reports the effective state without changing the saved preference.
func (m *Manager) ViewsEnabled() bool {
	return m != nil && m.EnableViewsMirror && !m.viewsUnavailable.Load()
}

func (m *Manager) probeViews() {
	if !m.ViewsEnabled() {
		return
	}
	path := filepath.Join(m.ViewsDir, ".symlink-probe-"+randomHex8())
	created, err := m.createViewSymlink(".probe-target", path)
	if created {
		err = os.Remove(path)
	}
	if err != nil {
		log.Printf("views/ symlink check failed: %v", err)
	}
}

func symlinkUnavailable(err error) bool {
	// Go maps EPERM and ENOTSUP to the portable errors, but not these Win32 codes.
	const (
		privilegeNotHeld    = syscall.Errno(1314)
		symlinkNotSupported = syscall.Errno(1464)
		invalidFunction     = syscall.Errno(1)
	)
	return errors.Is(err, os.ErrPermission) || errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, privilegeNotHeld) || errors.Is(err, symlinkNotSupported) ||
		(runtime.GOOS == "windows" && errors.Is(err, invalidFunction))
}

// A skipped link needs neither undo nor a staged directory swap. Only a failure
// from symlink creation itself can disable the mirror for this manager.
func (m *Manager) createViewSymlink(target, path string) (created bool, err error) {
	if !m.ViewsEnabled() {
		return false, nil
	}
	symlink := m.symlink
	if symlink == nil {
		symlink = os.Symlink
	}
	err = symlink(target, path)
	if err == nil {
		return true, nil
	}
	if !symlinkUnavailable(err) {
		return false, err
	}
	if m.viewsUnavailable.CompareAndSwap(false, true) {
		log.Printf("views/ mirror disabled until restart because symlinks are unavailable (%v). On Windows, enable Developer Mode to use the mirror. Use --no-views to skip this check.", err)
	}
	return false, nil
}
