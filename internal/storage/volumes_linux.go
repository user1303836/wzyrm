//go:build linux

package storage

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func discoverPlatformVolumes(dataDir string) []VolumeInfo {
	var out []VolumeInfo
	seen := make(map[string]bool)
	mountTypes := readLinuxMountTypes()

	addDir := func(p string) {
		p = filepath.Clean(p)
		if seen[p] {
			return
		}
		st, err := os.Stat(p)
		if err != nil || !st.IsDir() {
			return
		}
		seen[p] = true
		kind := "external"
		if ft, ok := mountTypes[p]; ok {
			switch ft {
			case "cifs", "smb3", "nfs", "nfs4", "sshfs", "fuse.sshfs", "fuse.rclone", "davfs":
				kind = "network"
			}
		}
		free, _ := DiskFreeBytes(p)
		out = append(out, VolumeInfo{
			Path:             p,
			Label:            filepath.Base(p),
			Kind:             kind,
			FreeBytes:        free,
			HasExistingBlobs: dirHasBlobs(p),
			HasBackup:        dirHasBackup(p),
		})
	}

	if entries, err := os.ReadDir("/mnt"); err == nil {
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				addDir(filepath.Join("/mnt", e.Name()))
			}
		}
	}
	for _, base := range []string{"/media", "/run/media"} {
		users, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, u := range users {
			if strings.HasPrefix(u.Name(), ".") {
				continue
			}
			uDir := filepath.Join(base, u.Name())
			mounts, err := os.ReadDir(uDir)
			if err != nil {
				continue
			}
			for _, m := range mounts {
				if !strings.HasPrefix(m.Name(), ".") {
					addDir(filepath.Join(uDir, m.Name()))
				}
			}
		}
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		for _, c := range []struct{ rel, label string }{
			{"Dropbox", "Dropbox"},
			{"OneDrive", "OneDrive"},
			{"Google Drive", "Google Drive"},
		} {
			p := filepath.Join(home, c.rel)
			if st, err := os.Stat(p); err == nil && st.IsDir() && !seen[p] {
				seen[p] = true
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

func readLinuxMountTypes() map[string]string {
	res := make(map[string]string)
	f, err := os.Open("/proc/mounts")
	if err != nil {
		return res
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 3 {
			mp := strings.ReplaceAll(fields[1], `\040`, " ")
			res[filepath.Clean(mp)] = strings.ToLower(fields[2])
		}
	}
	return res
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
