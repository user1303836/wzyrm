//go:build darwin

package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func discoverPlatformVolumes(dataDir string) []VolumeInfo {
	var out []VolumeInfo

	entries, err := os.ReadDir("/Volumes")
	if err == nil {
		for _, e := range entries {
			name := e.Name()
			if !e.IsDir() || strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join("/Volumes", name)
			kind := classifyDarwinMount(full)
			if kind == "" {
				continue
			}
			free, _ := DiskFreeBytes(full)
			out = append(out, VolumeInfo{
				Path:             full,
				Label:            name,
				Kind:             kind,
				FreeBytes:        free,
				HasExistingBlobs: dirHasBlobs(full),
				HasBackup:        dirHasBackup(full),
			})
		}
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		cloudCandidates := []struct {
			rel   string
			label string
		}{
			{"Library/Mobile Documents/com~apple~CloudDocs", "iCloud Drive"},
			{"Dropbox", "Dropbox"},
			{"OneDrive", "OneDrive"},
			{"Google Drive", "Google Drive"},
		}
		for _, c := range cloudCandidates {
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

	_ = dataDir
	return out
}

type darwinDiskInfo struct {
	Internal                 *bool
	OSInternalMedia          bool
	SystemImage              bool
	Writable                 bool
	DeviceIdentifier         string
	RecoveryDeviceIdentifier string
	BooterDeviceIdentifier   string
}

func readDarwinDiskInfo(path string) (darwinDiskInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var info darwinDiskInfo
	plist, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", path).Output()
	if err != nil {
		return info, err
	}
	convert := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", "-")
	convert.Stdin = bytes.NewReader(plist)
	data, err := convert.Output()
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(data, &info)
	return info, err
}

func classifyDarwinMount(path string) string {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) != nil {
		return ""
	}
	return darwinMountKind(path, &fs, readDarwinDiskInfo)
}

func darwinMountKind(path string, fs *unix.Statfs_t, lookup func(string) (darwinDiskInfo, error)) string {
	if fs.Flags&(unix.MNT_DONTBROWSE|unix.MNT_ROOTFS|unix.MNT_RDONLY) != 0 || unix.ByteSliceToString(fs.Mntonname[:]) != path {
		return ""
	}
	switch strings.ToLower(unix.ByteSliceToString(fs.Fstypename[:])) {
	case "smbfs", "nfs", "afpfs", "webdav", "fuse", "macfuse", "osxfuse":
		return "network"
	}
	// A writable APFS mount under /Volumes can belong to the startup disk.
	info, err := lookup(path)
	if err != nil || info.Internal == nil || *info.Internal || info.OSInternalMedia || info.SystemImage || !info.Writable {
		return ""
	}
	id := info.DeviceIdentifier
	if id == "" || id == info.RecoveryDeviceIdentifier || id == info.BooterDeviceIdentifier {
		return ""
	}
	return "external"
}

func sameDevice(pathA, pathB string) bool {
	a := nearestExistingDir(pathA)
	b := nearestExistingDir(pathB)
	if a == "" || b == "" {
		return false
	}
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return false
	}
	ta, okA := sa.Sys().(*syscall.Stat_t)
	tb, okB := sb.Sys().(*syscall.Stat_t)
	return okA && okB && ta.Dev == tb.Dev
}
