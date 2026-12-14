//go:build !darwin && !linux && !freebsd && !openbsd && !netbsd && !windows

package storage

func DiskFreeBytes(path string) (int64, bool) {
	return 0, false
}
