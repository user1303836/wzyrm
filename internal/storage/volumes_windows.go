//go:build windows

package storage

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var procGetDriveTypeW = kernel32DLL.NewProc("GetDriveTypeW")

const (
	driveRemovable = 2
	driveFixed     = 3
	driveRemote    = 4
)

func discoverPlatformVolumes(dataDir string) []VolumeInfo {
	var out []VolumeInfo
	dataVol := strings.ToUpper(filepath.VolumeName(dataDir))

	for ch := byte('A'); ch <= byte('Z'); ch++ {
		root := string([]byte{ch, ':', '\\'})
		if strings.ToUpper(root[:2]) == dataVol {
			continue
		}
		ptr, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		dt, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(ptr)))
		var kind string
		switch dt {
		case driveRemote:
			kind = "network"
		case driveRemovable, driveFixed:
			kind = "external"
		default:
			continue
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			continue
		}
		free, _ := DiskFreeBytes(root)
		out = append(out, VolumeInfo{
			Path:             root,
			Label:            "Drive " + root[:2],
			Kind:             kind,
			FreeBytes:        free,
			HasExistingBlobs: dirHasBlobs(root),
			HasBackup:        dirHasBackup(root),
		})
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		for _, c := range []struct{ rel, label string }{
			{"Dropbox", "Dropbox"},
			{"OneDrive", "OneDrive"},
			{"Google Drive", "Google Drive"},
		} {
			p := filepath.Join(home, c.rel)
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				free, _ := DiskFreeBytes(p)
				out = append(out, VolumeInfo{
					Path:             p,
					Label:            c.label,
					Kind:             "cloud_sync",
					FreeBytes:        free,
					HasExistingBlobs: dirHasBlobs(p),
					HasBackup:        dirHasBackup(p),
				})
			}
		}
	}
	return out
}

func sameDevice(pathA, pathB string) bool {
	va := strings.ToUpper(filepath.VolumeName(filepath.Clean(pathA)))
	vb := strings.ToUpper(filepath.VolumeName(filepath.Clean(pathB)))
	return va != "" && va == vb
}
