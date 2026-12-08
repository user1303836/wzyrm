//go:build darwin

package storage

import "golang.org/x/sys/unix"

func cloneFileCoW(src, dst string) error {
	if err := unix.Clonefile(src, dst, 0); err != nil {
		return ErrCoWUnsupported
	}
	return nil
}
