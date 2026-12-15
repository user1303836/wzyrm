package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
)

var snapshotFilename = regexp.MustCompile(`^wzyrm-[0-9]{8}-[0-9]{6}(_[0-9]{6,})?\.db$`)

func readManifest(root string) (Manifest, error) {
	f, err := os.Open(filepath.Join(root, "manifest.json"))
	if err != nil {
		return Manifest{}, err
	}
	defer f.Close()
	var mf Manifest
	if err := json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&mf); err != nil {
		return Manifest{}, err
	}
	if mf.LibraryID == "" || !snapshotFilename.MatchString(mf.LatestSnapshot) {
		return Manifest{}, errors.New("not a wzyrm backup manifest")
	}
	return mf, nil
}

func ResolveBackupRoot(rawPath string) string {
	clean := filepath.Clean(config.ExpandHome(strings.TrimSpace(rawPath)))
	if clean == "" || clean == "." {
		return ""
	}
	if strings.EqualFold(filepath.Base(clean), "wzyrm-backup") {
		return clean
	}
	if _, err := readManifest(clean); err == nil {
		return clean
	}
	return filepath.Join(clean, "wzyrm-backup")
}

func backupBlobPath(dir, hash string) (string, error) {
	if _, err := hex.DecodeString(hash); err != nil || len(hash) != sha256.Size*2 {
		return "", errors.New("invalid original file hash in snapshot")
	}
	return filepath.Join(dir, hash[:2], hash[2:4], hash), nil
}

func availableName(dir, stem, ext string) (string, error) {
	// Retention can remove the first name in a second while later copies still exist.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var next uint64
	for _, e := range entries {
		if e.Name() == stem+ext {
			next = max(next, 1)
		} else if suffix, ok := strings.CutPrefix(e.Name(), stem+"_"); ok {
			if digits, ok := strings.CutSuffix(suffix, ext); ok {
				if n, err := strconv.ParseUint(digits, 10, 32); err == nil {
					next = max(next, n+1)
				}
			}
		}
	}
	if next == 0 {
		return stem + ext, nil
	}
	return fmt.Sprintf("%s_%06d%s", stem, next, ext), nil
}

func listSnapshots(snapsDir, latest string) []SnapshotInfo {
	entries, err := os.ReadDir(snapsDir)
	if err != nil {
		return []SnapshotInfo{}
	}
	var out []SnapshotInfo
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !snapshotFilename.MatchString(name) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, SnapshotInfo{
			Filename:  name,
			CreatedAt: info.ModTime().UTC(),
			SizeBytes: info.Size(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Filename == latest || b.Filename == latest {
			return a.Filename == latest && b.Filename != latest
		}
		return a.Filename > b.Filename
	})
	return out
}

func (m *Manager) inspectLegacy(ctx context.Context, root string, result *InspectResult) error {
	mf, err := readManifest(root)
	if err != nil && !os.IsNotExist(err) {
		return errSnapshot
	}
	dir := filepath.Join(root, "snapshots")
	result.LibraryID = mf.LibraryID
	result.LibraryName = "wzyrm library"
	for _, s := range listSnapshots(dir, mf.LatestSnapshot) {
		path := filepath.Join(dir, s.Filename)
		id, err := db.CheckSnapshotIntegrity(ctx, path)
		if err != nil || id == "" || result.LibraryID != "" && id != result.LibraryID {
			result.Warning = "One or more damaged snapshots could not be opened."
			continue
		}
		files, err := db.SnapshotContents(ctx, path)
		if err != nil {
			return errSnapshot
		}
		result.LibraryID = id
		s.LibraryName = result.LibraryName
		s.Coverage.Items = files.Items
		s.Coverage.LinkedExcluded = len(files.Linked)
		for _, linked := range files.Linked {
			s.Coverage.LinkedBytes += linked.SizeBytes
		}
		for _, f := range files.Managed {
			s.TotalBytes += f.SizeBytes
			s.BlobCount++
		}
		s.Coverage.Managed = s.BlobCount
		s.Coverage.ManagedBytes = s.TotalBytes
		s.RequiredBytes = m.required(s.SizeBytes, s.TotalBytes, result.existingBytes)
		result.Snapshots = append(result.Snapshots, s)
	}
	if len(result.Snapshots) == 0 {
		return errMissing
	}
	return nil
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func copyLegacy(ctx context.Context, root *os.Root, name, path, sum string, size int64) error {
	f, err := root.Open(name)
	if err != nil {
		return errMissing
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() != size {
		return errIntegrity
	}
	h := sha256.New()
	return stage(path, func(dst io.Writer) error {
		n, err := io.Copy(io.MultiWriter(h, dst), io.LimitReader(contextReader{ctx, f}, size+1))
		if err != nil || n != size || sum != "" && !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), sum) {
			return errIntegrity
		}
		return nil
	})
}

func (m *Manager) stageLegacy(ctx context.Context, s SnapshotInfo, id, dir, path string) ([]db.ManagedBlobInfo, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, errFolder
	}
	defer root.Close()
	mf, err := readManifest(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, errSnapshot
	}
	sum := ""
	if mf.LatestSnapshot == s.Filename {
		sum = mf.DBSHA256
	}
	snap := filepath.Join(dir, "snapshot.db")
	if err := copyLegacy(ctx, root, filepath.Join("snapshots", s.Filename), snap, sum, s.SizeBytes); err != nil {
		return nil, err
	}
	files, err := checkSnapshot(ctx, snap, id, nil)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, f := range files {
		total += f.SizeBytes
	}
	if int64(len(files)) != s.BlobCount || total != s.TotalBytes {
		return nil, errIntegrity
	}
	for i, f := range files {
		m.advance("verifying_files", int64(i), int64(len(files)))
		name, err := backupBlobPath("blobs", f.Hash)
		if err != nil {
			return nil, errIntegrity
		}
		if err := copyLegacy(ctx, root, name, filepath.Join(dir, f.Hash), f.Hash, f.SizeBytes); err != nil {
			return nil, err
		}
	}
	return files, nil
}
