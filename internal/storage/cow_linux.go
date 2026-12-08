//go:build linux

package storage

import (
	"os"

	"golang.org/x/sys/unix"
)

func cloneFileCoW(src, dst string) error {
	sf, err := os.Open(src)
	if err != nil {
		return err
	}
	defer sf.Close()

	df, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}

	if err := unix.IoctlFileClone(int(df.Fd()), int(sf.Fd())); err != nil {
		df.Close()
		_ = os.Remove(dst)
		return ErrCoWUnsupported
	}
	return df.Close()
}
