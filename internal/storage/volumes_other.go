//go:build !darwin && !linux && !windows

package storage

func discoverPlatformVolumes(dataDir string) []VolumeInfo {
	return nil
}

func sameDevice(pathA, pathB string) bool {
	return false
}
