//go:build !windows

package backup

import "os"

func restrictSecretDir(dir string) error {
	return os.Chmod(dir, 0o700)
}
