package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/user1303836/wzyrm/internal/config"
)

type VolumeInfo struct {
	Path             string `json:"path"`
	Label            string `json:"label"`
	Kind             string `json:"kind"` // local | external | network | cloud_sync
	FreeBytes        int64  `json:"free_bytes"`
	Current          bool   `json:"current"`
	HasExistingBlobs bool   `json:"has_existing_blobs"`
	HasBackup        bool   `json:"has_backup"`
}

type BlobEntry struct {
	Hash      string
	SizeBytes int64
}

type InspectResult struct {
	OK                  bool   `json:"ok"`
	Path                string `json:"path"`
	ResolvedBlobDir     string `json:"resolved_blob_dir,omitempty"`
	Label               string `json:"label"`
	Kind                string `json:"kind"`
	Writable            bool   `json:"writable"`
	FreeBytes           int64  `json:"free_bytes"`
	TotalFiles          int64  `json:"total_files"`
	TotalBytes          int64  `json:"total_bytes"`
	FilesToCopy         int64  `json:"files_to_copy"`
	BytesToCopy         int64  `json:"bytes_to_copy"`
	ExistingBlobs       int64  `json:"existing_blobs"`
	ExistingLibraryID   string `json:"existing_library_id,omitempty"`
	HasBackup           bool   `json:"has_backup"`
	SameVolumeAsStorage bool   `json:"same_volume_as_storage"`
	Warning             string `json:"warning,omitempty"`
	Error               string `json:"error,omitempty"`
}

func localHostLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return "This Mac"
	case "windows":
		return "This PC"
	default:
		return "This computer"
	}
}

func DiscoverVolumes(dataDir, currentBlobDir string) []VolumeInfo {
	defaultBlobDir := filepath.Clean(filepath.Join(dataDir, "blobs"))
	curClean := filepath.Clean(currentBlobDir)

	localFree, _ := DiskFreeBytes(dataDir)
	volumes := []VolumeInfo{
		{
			Path:             defaultBlobDir,
			Label:            localHostLabel(),
			Kind:             "local",
			FreeBytes:        localFree,
			Current:          curClean == defaultBlobDir,
			HasExistingBlobs: dirHasBlobs(defaultBlobDir),
			HasBackup:        dirHasBackup(dataDir),
		},
	}

	platformVols := discoverPlatformVolumes(dataDir)
	for i := range platformVols {
		vp := filepath.Clean(platformVols[i].Path)
		if curClean == vp || strings.HasPrefix(curClean, vp+string(filepath.Separator)) {
			platformVols[i].Current = true
		}
		volumes = append(volumes, platformVols[i])
	}
	return volumes
}

// ResolveStorageTarget resolves a user-selected destination folder into its canonical blob_dir,
// base directory, and snapshot directory. Passing "" or <data_dir>/blobs targets the default local store.
func ResolveStorageTarget(dataDir, targetPath string) (blobDir, baseDir, snapshotDir string, isDefault bool) {
	defaultBlobDir := filepath.Clean(filepath.Join(dataDir, "blobs"))
	trimmed := strings.TrimSpace(targetPath)
	if trimmed == "" {
		return defaultBlobDir, dataDir, filepath.Join(dataDir, "snapshots"), true
	}
	clean := filepath.Clean(config.ExpandHome(trimmed))
	if clean == defaultBlobDir {
		return defaultBlobDir, dataDir, filepath.Join(dataDir, "snapshots"), true
	}
	if strings.EqualFold(filepath.Base(clean), "blobs") {
		parent := filepath.Dir(clean)
		return clean, parent, filepath.Join(parent, "snapshots"), false
	}
	if _, err := ReadVolumeMarker(clean); err == nil && hasHexSubdir(clean) {
		return clean, clean, filepath.Join(clean, "snapshots"), false
	}
	return filepath.Join(clean, "blobs"), clean, filepath.Join(clean, "snapshots"), false
}

func SameFilesystem(pathA, pathB string) bool {
	return sameDevice(pathA, pathB)
}

func InspectDestination(dataDir, currentBlobDir, targetPath, mode string, blobs []BlobEntry) InspectResult {
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode != "backup" {
		mode = "storage"
	}

	rawPath := strings.TrimSpace(targetPath)
	var inspectDir, resolvedBlobDir string
	isDefault := false
	if mode == "storage" {
		resolvedBlobDir, inspectDir, _, isDefault = ResolveStorageTarget(dataDir, rawPath)
		if isDefault {
			inspectDir = resolvedBlobDir
		}
	} else {
		if rawPath == "" {
			return InspectResult{OK: false, Error: "destination path required"}
		}
		inspectDir = filepath.Clean(config.ExpandHome(rawPath))
		if strings.EqualFold(filepath.Base(inspectDir), "wzyrm-backup") {
			resolvedBlobDir = filepath.Join(inspectDir, "blobs")
		} else {
			resolvedBlobDir = filepath.Join(inspectDir, "wzyrm-backup", "blobs")
		}
	}

	res := InspectResult{
		Path:            inspectDir,
		ResolvedBlobDir: resolvedBlobDir,
		Label:           deriveVolumeLabel(dataDir, inspectDir, isDefault),
		Kind:            classifyDestinationKind(dataDir, inspectDir, isDefault),
		HasBackup:       dirHasBackup(inspectDir),
	}

	// Refuse unmounted macOS /Volumes/<missing> mount points so we never fabricate a local folder on /.
	if isUnmountedVolumePath(inspectDir) {
		res.Error = "storage volume is not mounted"
		return res
	}

	if err := probeWritableDir(inspectDir); err != nil {
		res.Writable = false
		res.Error = fmt.Sprintf("destination is not writable: %v", err)
		return res
	}
	res.Writable = true

	if free, ok := DiskFreeBytes(nearestExistingDir(inspectDir)); ok {
		res.FreeBytes = free
	}
	res.SameVolumeAsStorage = SameFilesystem(inspectDir, currentBlobDir)
	res.ExistingLibraryID = readBackupManifestLibraryID(inspectDir)

	for _, b := range blobs {
		res.TotalFiles++
		res.TotalBytes += b.SizeBytes
		if len(b.Hash) == 64 && isHexString(b.Hash) {
			cand := filepath.Join(resolvedBlobDir, b.Hash[0:2], b.Hash[2:4], b.Hash)
			if st, err := os.Stat(cand); err == nil && !st.IsDir() && (b.SizeBytes <= 0 || st.Size() == b.SizeBytes) {
				res.ExistingBlobs++
				continue
			}
		}
		res.FilesToCopy++
		res.BytesToCopy += b.SizeBytes
	}

	if mode == "backup" && res.SameVolumeAsStorage {
		res.Warning = "This backup destination is on the same drive as your library. Choose a separate drive for stronger protection."
	} else if mode == "storage" && res.Kind == "cloud_sync" {
		res.Warning = "Cloud-synced folders work best for backups. Live storage performs best on local or NAS drives."
	} else if res.FreeBytes > 0 && res.BytesToCopy > res.FreeBytes {
		res.Warning = "Destination may not have enough free space for all files."
	}

	res.OK = true
	return res
}

func isUnmountedVolumePath(p string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	clean := filepath.Clean(p)
	if !strings.HasPrefix(clean, "/Volumes/") {
		return false
	}
	rest := strings.TrimPrefix(clean, "/Volumes/")
	volName := strings.SplitN(rest, "/", 2)[0]
	if volName == "" {
		return true
	}
	mountRoot := filepath.Join("/Volumes", volName)
	st, err := os.Stat(mountRoot)
	return err != nil || !st.IsDir()
}

func probeWritableDir(target string) error {
	dir := nearestExistingDir(target)
	if dir == "" {
		return fmt.Errorf("parent directory does not exist")
	}
	tmp, err := os.CreateTemp(dir, ".wzyrm-write-probe-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.WriteString("ok")
	cerr := tmp.Close()
	_ = os.Remove(name)
	if werr != nil {
		return werr
	}
	return cerr
}

func nearestExistingDir(p string) string {
	cur := filepath.Clean(p)
	for {
		if st, err := os.Stat(cur); err == nil && st.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func deriveVolumeLabel(dataDir, target string, isDefault bool) string {
	if isDefault {
		return localHostLabel()
	}
	clean := filepath.Clean(target)
	if strings.HasPrefix(clean, "/Volumes/") {
		parts := strings.Split(strings.TrimPrefix(clean, "/Volumes/"), "/")
		if len(parts) > 0 && parts[0] != "" {
			return parts[0]
		}
	}
	base := filepath.Base(clean)
	if base == "" || base == "/" || base == "." {
		return clean
	}
	return base
}

func classifyDestinationKind(dataDir, target string, isDefault bool) string {
	if isDefault {
		return "local"
	}
	clean := filepath.Clean(target)
	lower := strings.ToLower(clean)
	if strings.Contains(lower, "com~apple~clouddocs") || strings.Contains(lower, "/dropbox") || strings.Contains(lower, "/onedrive") || strings.Contains(lower, "/google drive") {
		return "cloud_sync"
	}
	for _, v := range discoverPlatformVolumes(dataDir) {
		vp := filepath.Clean(v.Path)
		if clean == vp || strings.HasPrefix(clean, vp+string(filepath.Separator)) {
			return v.Kind
		}
	}
	if SameFilesystem(clean, dataDir) {
		return "local"
	}
	return "external"
}

func dirHasBlobs(dir string) bool {
	if hasHexSubdir(dir) {
		return true
	}
	return hasHexSubdir(filepath.Join(dir, "blobs"))
}

func hasHexSubdir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() && len(e.Name()) == 2 && isHexString(e.Name()) {
			return true
		}
	}
	return false
}

func dirHasBackup(dir string) bool {
	for _, cand := range []string{
		filepath.Join(dir, "manifest.json"),
		filepath.Join(dir, "wzyrm-backup", "manifest.json"),
	} {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

func readBackupManifestLibraryID(dir string) string {
	for _, cand := range []string{
		filepath.Join(dir, "manifest.json"),
		filepath.Join(dir, "wzyrm-backup", "manifest.json"),
	} {
		raw, err := os.ReadFile(cand)
		if err != nil {
			continue
		}
		var mf struct {
			LibraryID string `json:"library_id"`
		}
		if json.Unmarshal(raw, &mf) == nil && strings.TrimSpace(mf.LibraryID) != "" {
			return strings.TrimSpace(mf.LibraryID)
		}
	}
	return ""
}
