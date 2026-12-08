//go:build !darwin && !linux

package storage

func cloneFileCoW(src, dst string) error {
	return ErrCoWUnsupported
}
