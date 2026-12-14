//go:build darwin || linux || freebsd || openbsd || netbsd

package storage

import (
	"math"
	"syscall"
)

func DiskFreeBytes(path string) (int64, bool) {
	if path == "" {
		return 0, false
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, false
	}
	if st.Bsize <= 0 {
		return 0, false
	}
	bsize := uint64(st.Bsize)
	avail := uint64(st.Bavail)
	if avail > math.MaxInt64/bsize {
		return math.MaxInt64, true
	}
	return int64(avail * bsize), true
}
