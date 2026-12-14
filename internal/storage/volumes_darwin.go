//go:build darwin

package storage

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func discoverPlatformVolumes(dataDir string) []VolumeInfo {
	var out []VolumeInfo

	rootStat, rootErr := os.Stat("/")
	var rootDev uint64
	if rootErr == nil {
		if st, ok := rootStat.Sys().(*syscall.Stat_t); ok {
			rootDev = uint64(st.Dev)
		}
	}

	entries, err := os.ReadDir("/Volumes")
	if err == nil {
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, ".") {
				continue
			}
			full := filepath.Join("/Volumes", name)
			if target, lerr := os.Readlink(full); lerr == nil && filepath.Clean(target) == "/" {
				continue
			}
			st, serr := os.Stat(full)
			if serr != nil || !st.IsDir() {
				continue
			}
			if rootErr == nil {
				if sys, ok := st.Sys().(*syscall.Stat_t); ok && uint64(sys.Dev) == rootDev {
					continue
				}
			}
			kind := classifyDarwinMount(full)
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

func classifyDarwinMount(path string) string {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(path, &fs); err != nil {
		return "external"
	}
	buf := make([]byte, 0, len(fs.Fstypename))
	for _, b := range fs.Fstypename {
		if b == 0 {
			break
		}
		buf = append(buf, byte(b))
	}
	ft := strings.ToLower(string(buf))
	switch ft {
	case "smbfs", "nfs", "afpfs", "webdav", "fuse", "macfuse", "osxfuse":
		return "network"
	default:
		return "external"
	}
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
