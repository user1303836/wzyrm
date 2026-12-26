package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	DefaultDiskFreeReserveBytes int64 = 512 << 20  // 512 MiB
	MaxArchiveUploadBytes       int64 = 10 << 30   // 10 GiB hard cap
	MaxMultipartArchiveFiles          = 20_000
	maxMultipartArchiveParts          = 25_000
	maxMultipartNonFileBytes    int64 = 1 << 20
	multipartDiskCheckStepBytes int64 = 64 << 20
	maxArchiveFilenameLen             = 180
)

var (
	ErrDiskSpaceLow    = errors.New("insufficient free disk space")
	ErrOffsetMismatch  = errors.New("upload offset mismatch")
	ErrArchiveTooLarge = errors.New("archive upload exceeds size limit")
)

type ArchiveSummary struct {
	ArchiveID                 string             `json:"archive_id"`
	Format                    string             `json:"format"`
	Label                     string             `json:"label"`
	Guilds                    []ArchiveGuildInfo `json:"guilds"`
	Categories                []CategoryInfo     `json:"categories,omitempty"`
	Channels                  []ChannelInfo      `json:"channels"`
	DMs                       []DMChannelSummary `json:"dms"`
	Authors                   []AuthorInfo       `json:"authors"`
	MessageCountEstimate      int                `json:"message_count_estimate"`
	HasLocalMedia             bool               `json:"has_local_media"`
	ExpiredAttachmentEstimate int                `json:"expired_attachment_estimate"`
	Warnings                  []string           `json:"warnings"`
}

type ArchiveGuildInfo struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	IconURL      string         `json:"icon_url,omitempty"`
	Owner        bool           `json:"owner,omitempty"`
	ChannelCount int            `json:"channel_count,omitempty"`
	Categories   []CategoryInfo `json:"categories,omitempty"`
	Channels     []ChannelInfo  `json:"channels,omitempty"`
}

type StagedArchive struct {
	ID          string          `json:"id"`
	Filename    string          `json:"filename,omitempty"`
	ArchivePath string          `json:"archive_path"`
	MediaDir    string          `json:"media_dir,omitempty"`
	LocalOnly   bool            `json:"local_only,omitempty"`
	TotalSize   int64           `json:"total_size,omitempty"`
	Offset      int64           `json:"offset,omitempty"`
	Completed   bool            `json:"completed,omitempty"`
	Summary     *ArchiveSummary `json:"summary,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type MultipartArchiveFile struct {
	RelPath string
	Open    func() (io.ReadCloser, error)
}

type archiveLockEntry struct {
	mu   sync.Mutex
	refs int
}

type ArchiveStore struct {
	dataDir     string
	diskReserve int64
	diskFreeFn  func(string) (int64, bool)

	mu       sync.Mutex
	archives map[string]*StagedArchive
	locks    map[string]*archiveLockEntry
}

func NewArchiveStore(dataDir string) *ArchiveStore {
	return &ArchiveStore{
		dataDir:     dataDir,
		diskReserve: DefaultDiskFreeReserveBytes,
		diskFreeFn:  storage.DiskFreeBytes,
		archives:    make(map[string]*StagedArchive),
		locks:       make(map[string]*archiveLockEntry),
	}
}

func (s *ArchiveStore) SetDiskSpaceGuard(reserve int64, freeFn func(string) (int64, bool)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.diskReserve = reserve
	if freeFn != nil {
		s.diskFreeFn = freeFn
	} else {
		s.diskFreeFn = storage.DiskFreeBytes
	}
}

func (s *ArchiveStore) archivesRoot() string {
	return filepath.Join(ImportTempDir(s.dataDir), "archives")
}

func (s *ArchiveStore) archiveDir(aid string) (string, error) {
	safe, err := sanitizeImportFileID(aid)
	if err != nil {
		return "", err
	}
	return filepath.Join(s.archivesRoot(), safe), nil
}

func (s *ArchiveStore) lockArchive(aid string) func() {
	s.mu.Lock()
	e, ok := s.locks[aid]
	if !ok {
		e = &archiveLockEntry{}
		s.locks[aid] = e
	}
	e.refs++
	s.mu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		s.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(s.locks, aid)
		}
		s.mu.Unlock()
	}
}

func (s *ArchiveStore) checkDiskSpace(dir string, extraBytes int64) error {
	s.mu.Lock()
	reserve := s.diskReserve
	freeFn := s.diskFreeFn
	s.mu.Unlock()
	if reserve <= 0 || freeFn == nil {
		return nil
	}
	probeDir := dir
	if _, err := os.Stat(probeDir); err != nil {
		probeDir = s.dataDir
	}
	free, ok := freeFn(probeDir)
	if !ok {
		return nil
	}
	need := reserve
	if extraBytes > 0 {
		need += extraBytes
	}
	if free < need {
		return fmt.Errorf("%w: need %d bytes free, have %d", ErrDiskSpaceLow, need, free)
	}
	return nil
}

func sanitizeArchiveRelPath(raw string) (string, error) {
	if hasControlChars(raw) {
		return "", fmt.Errorf("%w: control characters not allowed in archive path", ErrUnsafePath)
	}
	if !utf8.ValidString(raw) {
		return "", fmt.Errorf("%w: invalid UTF-8 in archive path", ErrUnsafePath)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty filename", ErrUnsafePath)
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("%w: unsafe archive filename", ErrUnsafePath)
	}
	if len(trimmed) >= 2 && trimmed[1] == ':' && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) {
		return "", fmt.Errorf("%w: drive path not allowed", ErrUnsafePath)
	}
	norm := strings.ReplaceAll(trimmed, "\\", "/")
	norm = strings.TrimLeft(norm, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: parent traversal not allowed", ErrUnsafePath)
		}
	}
	cleaned := path.Clean(norm)
	cleaned = strings.TrimPrefix(cleaned, "./")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: unsafe archive path", ErrUnsafePath)
	}
	return cleaned, nil
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := 0
	for i, r := range s {
		rl := utf8.RuneLen(r)
		if rl < 0 {
			rl = 1
		}
		if i+rl > maxBytes {
			break
		}
		end = i + rl
	}
	return s[:end]
}

func sanitizeSingleArchiveName(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(raw, ""))
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(cleaned), "\\", "/"))
	base = strings.Trim(base, "/\\ ")
	if base == "" || base == "." || base == ".." {
		return "archive.json"
	}
	if len(base) > maxArchiveFilenameLen {
		ext := filepath.Ext(base)
		if len(ext) >= maxArchiveFilenameLen || len(ext) == len(base) {
			base = truncateUTF8Bytes(base, maxArchiveFilenameLen)
		} else {
			stem := truncateUTF8Bytes(base[:len(base)-len(ext)], maxArchiveFilenameLen-len(ext))
			base = stem + ext
		}
		base = strings.Trim(base, "/\\ ")
		if base == "" || base == "." || base == ".." {
			return "archive.json"
		}
	}
	return base
}

func (s *ArchiveStore) saveMeta(a *StagedArchive) error {
	dir, err := s.archiveDir(a.ID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "meta.json.tmp")
	dst := filepath.Join(dir, "meta.json")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func (s *ArchiveStore) Get(aid string) (*StagedArchive, bool) {
	if _, err := sanitizeImportFileID(aid); err != nil {
		return nil, false
	}
	s.mu.Lock()
	if a, ok := s.archives[aid]; ok {
		cp := *a
		s.mu.Unlock()
		return &cp, true
	}
	s.mu.Unlock()

	dir, err := s.archiveDir(aid)
	if err != nil {
		return nil, false
	}
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, false
	}
	var a StagedArchive
	if err := json.Unmarshal(raw, &a); err != nil || a.ID != aid {
		return nil, false
	}
	s.mu.Lock()
	s.archives[aid] = &a
	cp := a
	s.mu.Unlock()
	return &cp, true
}

func (s *ArchiveStore) InitChunked(filename string, totalSize int64) (*StagedArchive, error) {
	if totalSize < 0 {
		return nil, errors.New("total_size must be non-negative")
	}
	if totalSize > MaxArchiveUploadBytes {
		return nil, fmt.Errorf("%w: total_size %d exceeds max %d", ErrArchiveTooLarge, totalSize, MaxArchiveUploadBytes)
	}
	if err := os.MkdirAll(s.archivesRoot(), 0o700); err != nil {
		return nil, err
	}
	if err := s.checkDiskSpace(s.archivesRoot(), totalSize); err != nil {
		return nil, err
	}

	aid := newRandomHexID("imparc_")
	dir, err := s.archiveDir(aid)
	if err != nil {
		return nil, err
	}
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	safeName := sanitizeSingleArchiveName(filename)
	targetPath := filepath.Join(dataDir, safeName)
	f, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	_ = f.Close()

	now := time.Now().UTC()
	a := &StagedArchive{
		ID:          aid,
		Filename:    safeName,
		ArchivePath: targetPath,
		MediaDir:    dataDir,
		TotalSize:   totalSize,
		Offset:      0,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.saveMeta(a); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	s.mu.Lock()
	s.archives[aid] = a
	cp := *a
	s.mu.Unlock()
	return &cp, nil
}

func (s *ArchiveStore) AppendChunk(aid string, offset int64, body io.Reader, contentLength int64) (int64, error) {
	if _, err := sanitizeImportFileID(aid); err != nil {
		return 0, ErrNotFound
	}
	unlock := s.lockArchive(aid)
	defer unlock()

	a, ok := s.Get(aid)
	if !ok {
		return 0, ErrNotFound
	}
	if a.LocalOnly {
		return 0, errors.New("cannot append chunks to a local-path archive")
	}
	if a.Completed {
		return a.Offset, errors.New("archive already completed")
	}
	if offset != a.Offset {
		return a.Offset, fmt.Errorf("%w: expected offset %d, got %d", ErrOffsetMismatch, a.Offset, offset)
	}
	maxTotal := MaxArchiveUploadBytes
	if a.TotalSize > 0 && a.TotalSize < maxTotal {
		maxTotal = a.TotalSize
	}
	remaining := maxTotal - offset
	if remaining < 0 {
		return a.Offset, fmt.Errorf("%w: offset %d exceeds size limit %d", ErrArchiveTooLarge, offset, maxTotal)
	}
	if contentLength > 0 && contentLength > remaining {
		return a.Offset, fmt.Errorf("%w: chunk size %d exceeds remaining %d bytes (limit %d)", ErrArchiveTooLarge, contentLength, remaining, maxTotal)
	}
	expectedExtra := contentLength
	if expectedExtra < 0 {
		expectedExtra = 0
	}
	if err := s.checkDiskSpace(filepath.Dir(a.ArchivePath), expectedExtra); err != nil {
		return a.Offset, err
	}

	f, err := os.OpenFile(a.ArchivePath, os.O_WRONLY, 0o600)
	if err != nil {
		return a.Offset, err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		_ = f.Close()
		return a.Offset, err
	}
	n, copyErr := io.Copy(f, io.LimitReader(body, remaining+1))
	if copyErr == nil && n > remaining {
		_ = f.Truncate(offset)
		_ = f.Close()
		return a.Offset, fmt.Errorf("%w: upload exceeded declared size limit %d bytes", ErrArchiveTooLarge, maxTotal)
	}
	if copyErr != nil {
		_ = f.Truncate(offset)
		_ = f.Close()
		return a.Offset, copyErr
	}
	if closeErr := f.Close(); closeErr != nil {
		_ = os.Truncate(a.ArchivePath, offset)
		return a.Offset, closeErr
	}

	a.Offset += n
	a.UpdatedAt = time.Now().UTC()
	if err := s.saveMeta(a); err != nil {
		return a.Offset, err
	}
	s.mu.Lock()
	s.archives[aid] = a
	s.mu.Unlock()
	return a.Offset, nil
}

func (s *ArchiveStore) SaveMultipart(files []MultipartArchiveFile) (*StagedArchive, error) {
	if len(files) == 0 {
		return nil, errors.New("at least one archive file is required")
	}
	if err := os.MkdirAll(s.archivesRoot(), 0o700); err != nil {
		return nil, err
	}
	if err := s.checkDiskSpace(s.archivesRoot(), 0); err != nil {
		return nil, err
	}

	aid := newRandomHexID("imparc_")
	dir, err := s.archiveDir(aid)
	if err != nil {
		return nil, err
	}
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}

	cleanupOnErr := func() { _ = os.RemoveAll(dir) }

	var writtenRel []string
	var totalBytes int64
	for _, mf := range files {
		rel, err := sanitizeArchiveRelPath(mf.RelPath)
		if err != nil {
			cleanupOnErr()
			return nil, err
		}
		dst := filepath.Join(dataDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			cleanupOnErr()
			return nil, err
		}
		rc, err := mf.Open()
		if err != nil {
			cleanupOnErr()
			return nil, err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			_ = rc.Close()
			cleanupOnErr()
			return nil, err
		}
		remaining := MaxArchiveUploadBytes - totalBytes
		if remaining < 0 {
			_ = out.Close()
			_ = rc.Close()
			cleanupOnErr()
			return nil, fmt.Errorf("%w: multipart upload exceeded %d bytes", ErrArchiveTooLarge, MaxArchiveUploadBytes)
		}
		n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
		closeOut := out.Close()
		_ = rc.Close()
		if copyErr != nil {
			cleanupOnErr()
			return nil, copyErr
		}
		if n > remaining {
			cleanupOnErr()
			return nil, fmt.Errorf("%w: multipart upload exceeded %d bytes", ErrArchiveTooLarge, MaxArchiveUploadBytes)
		}
		if closeOut != nil {
			cleanupOnErr()
			return nil, closeOut
		}
		totalBytes += n
		if err := s.checkDiskSpace(dataDir, 0); err != nil {
			cleanupOnErr()
			return nil, err
		}
		writtenRel = append(writtenRel, rel)
	}

	archivePath, mediaDir, mainName := resolveStagedArchiveRoot(dataDir, writtenRel)
	now := time.Now().UTC()
	a := &StagedArchive{
		ID:          aid,
		Filename:    mainName,
		ArchivePath: archivePath,
		MediaDir:    mediaDir,
		TotalSize:   totalBytes,
		Offset:      totalBytes,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.saveMeta(a); err != nil {
		cleanupOnErr()
		return nil, err
	}
	s.mu.Lock()
	s.archives[aid] = a
	cp := *a
	s.mu.Unlock()
	return &cp, nil
}

// SaveMultipartReader streams multipart file parts directly to ephemeral archive storage
// without buffering full uploads in RAM, preserving safe relative paths for folder uploads.
func (s *ArchiveStore) SaveMultipartReader(mr *multipart.Reader) (*StagedArchive, error) {
	if err := os.MkdirAll(s.archivesRoot(), 0o700); err != nil {
		return nil, err
	}
	if err := s.checkDiskSpace(s.archivesRoot(), 0); err != nil {
		return nil, err
	}

	aid := newRandomHexID("imparc_")
	dir, err := s.archiveDir(aid)
	if err != nil {
		return nil, err
	}
	dataDir := filepath.Join(dir, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	cleanupOnErr := func() { _ = os.RemoveAll(dir) }

	var writtenRel []string
	var totalBytes int64
	var nonFileBytes int64
	var lastDiskCheck int64
	totalParts := 0
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanupOnErr()
			return nil, err
		}
		totalParts++
		if totalParts > maxMultipartArchiveParts {
			_ = part.Close()
			cleanupOnErr()
			return nil, fmt.Errorf("%w: multipart upload exceeded %d parts", ErrArchiveTooLarge, maxMultipartArchiveParts)
		}
		name := part.FormName()
		if name != "file" && name != "files" {
			remMeta := maxMultipartNonFileBytes - nonFileBytes
			if remMeta < 0 {
				_ = part.Close()
				cleanupOnErr()
				return nil, fmt.Errorf("%w: multipart metadata exceeded limit", ErrArchiveTooLarge)
			}
			dn, derr := io.Copy(io.Discard, io.LimitReader(part, remMeta+1))
			_ = part.Close()
			if derr != nil {
				cleanupOnErr()
				return nil, derr
			}
			if dn > remMeta {
				cleanupOnErr()
				return nil, fmt.Errorf("%w: multipart metadata exceeded limit", ErrArchiveTooLarge)
			}
			nonFileBytes += dn
			continue
		}
		if len(writtenRel) >= MaxMultipartArchiveFiles {
			_ = part.Close()
			cleanupOnErr()
			return nil, fmt.Errorf("%w: multipart upload exceeded %d files", ErrArchiveTooLarge, MaxMultipartArchiveFiles)
		}
		rawFilename := rawMultipartFilename(part)
		rel, err := sanitizeArchiveRelPath(rawFilename)
		if err != nil {
			_ = part.Close()
			cleanupOnErr()
			return nil, err
		}
		dst := filepath.Join(dataDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			_ = part.Close()
			cleanupOnErr()
			return nil, err
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			_ = part.Close()
			cleanupOnErr()
			return nil, err
		}
		remaining := MaxArchiveUploadBytes - totalBytes
		if remaining < 0 {
			_ = out.Close()
			_ = part.Close()
			cleanupOnErr()
			return nil, fmt.Errorf("%w: multipart upload exceeded %d bytes", ErrArchiveTooLarge, MaxArchiveUploadBytes)
		}
		n, copyErr := io.Copy(out, io.LimitReader(part, remaining+1))
		closeOut := out.Close()
		_ = part.Close()
		if copyErr != nil {
			cleanupOnErr()
			return nil, copyErr
		}
		if n > remaining {
			cleanupOnErr()
			return nil, fmt.Errorf("%w: multipart upload exceeded %d bytes", ErrArchiveTooLarge, MaxArchiveUploadBytes)
		}
		if closeOut != nil {
			cleanupOnErr()
			return nil, closeOut
		}
		totalBytes += n
		if totalBytes-lastDiskCheck >= multipartDiskCheckStepBytes {
			if err := s.checkDiskSpace(dataDir, 0); err != nil {
				cleanupOnErr()
				return nil, err
			}
			lastDiskCheck = totalBytes
		}
		writtenRel = append(writtenRel, rel)
	}

	if len(writtenRel) == 0 {
		cleanupOnErr()
		return nil, errors.New("at least one archive file is required")
	}

	archivePath, mediaDir, mainName := resolveStagedArchiveRoot(dataDir, writtenRel)
	now := time.Now().UTC()
	a := &StagedArchive{
		ID:          aid,
		Filename:    mainName,
		ArchivePath: archivePath,
		MediaDir:    mediaDir,
		TotalSize:   totalBytes,
		Offset:      totalBytes,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.saveMeta(a); err != nil {
		cleanupOnErr()
		return nil, err
	}
	s.mu.Lock()
	s.archives[aid] = a
	cp := *a
	s.mu.Unlock()
	return &cp, nil
}

func rawMultipartFilename(p *multipart.Part) string {
	if cd := p.Header.Get("Content-Disposition"); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := strings.TrimSpace(params["filename"]); fn != "" {
				return fn
			}
		}
	}
	return p.FileName()
}

func resolveStagedArchiveRoot(dataDir string, relPaths []string) (archivePath, mediaDir, mainName string) {
	if len(relPaths) == 1 {
		full := filepath.Join(dataDir, filepath.FromSlash(relPaths[0]))
		return full, filepath.Dir(full), path.Base(relPaths[0])
	}

	// If every uploaded file shares a single top-level directory (browser folder upload),
	// step into it so DCE/Data Package parsers locate JSON + *_Files/ siblings directly.
	rootDir := dataDir
	firstSeg := ""
	sharedTop := true
	for _, rel := range relPaths {
		idx := strings.IndexByte(rel, '/')
		if idx <= 0 {
			sharedTop = false
			break
		}
		seg := rel[:idx]
		if firstSeg == "" {
			firstSeg = seg
		} else if seg != firstSeg {
			sharedTop = false
			break
		}
	}
	if sharedTop && firstSeg != "" {
		rootDir = filepath.Join(dataDir, firstSeg)
	}

	var topJSONs []string
	var topZIPs []string
	entries, err := os.ReadDir(rootDir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if ext == ".json" {
				topJSONs = append(topJSONs, filepath.Join(rootDir, e.Name()))
			} else if ext == ".zip" {
				topZIPs = append(topZIPs, filepath.Join(rootDir, e.Name()))
			}
		}
	}
	if len(topZIPs) == 1 && len(topJSONs) == 0 {
		return topZIPs[0], rootDir, filepath.Base(topZIPs[0])
	}
	if len(topJSONs) == 1 {
		return topJSONs[0], rootDir, filepath.Base(topJSONs[0])
	}
	return rootDir, rootDir, filepath.Base(rootDir)
}

func (s *ArchiveStore) RegisterLocalPath(localPath, mediaDir string) (*StagedArchive, error) {
	cleanPath := filepath.Clean(strings.TrimSpace(localPath))
	if cleanPath == "" || !filepath.IsAbs(cleanPath) {
		return nil, fmt.Errorf("%w: local_path must be an absolute path", ErrUnsafePath)
	}
	st, err := os.Stat(cleanPath)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() && !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: local_path must be a regular file or directory", ErrUnsafePath)
	}
	cleanMedia := strings.TrimSpace(mediaDir)
	if cleanMedia != "" {
		cleanMedia = filepath.Clean(cleanMedia)
		if !filepath.IsAbs(cleanMedia) {
			return nil, fmt.Errorf("%w: media_dir must be an absolute path", ErrUnsafePath)
		}
		mst, err := os.Stat(cleanMedia)
		if err != nil || !mst.IsDir() {
			return nil, errors.New("media_dir must be an existing directory")
		}
	} else if st.IsDir() {
		cleanMedia = cleanPath
	} else {
		cleanMedia = filepath.Dir(cleanPath)
	}

	aid := newRandomHexID("imparc_")
	now := time.Now().UTC()
	a := &StagedArchive{
		ID:          aid,
		Filename:    filepath.Base(cleanPath),
		ArchivePath: cleanPath,
		MediaDir:    cleanMedia,
		LocalOnly:   true,
		TotalSize:   st.Size(),
		Offset:      st.Size(),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.saveMeta(a); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.archives[aid] = a
	cp := *a
	s.mu.Unlock()
	return &cp, nil
}

func (s *ArchiveStore) Complete(ctx context.Context, aid string, provider SourceProvider) (*ArchiveSummary, error) {
	if _, err := sanitizeImportFileID(aid); err != nil {
		return nil, ErrNotFound
	}
	unlock := s.lockArchive(aid)
	defer unlock()

	a, ok := s.Get(aid)
	if !ok {
		return nil, ErrNotFound
	}
	if !a.LocalOnly && a.TotalSize > 0 && a.Offset != a.TotalSize {
		return nil, fmt.Errorf("%w: archive upload incomplete (%d of %d bytes)", ErrOffsetMismatch, a.Offset, a.TotalSize)
	}
	creds := Credentials{
		Mode:        ModeArchiveJSON,
		ArchivePath: a.ArchivePath,
		MediaDir:    a.MediaDir,
	}
	probe, err := provider.Probe(ctx, creds)
	if err != nil {
		return nil, err
	}

	guilds := make([]ArchiveGuildInfo, 0, len(probe.Guilds))
	allCategories := make([]CategoryInfo, 0)
	catSeen := make(map[string]struct{})
	for _, g := range probe.Guilds {
		gi := ArchiveGuildInfo{
			ID:           g.ID,
			Name:         g.Name,
			IconURL:      g.IconURL,
			Owner:        g.Owner,
			ChannelCount: g.ChannelCount,
		}
		if tree, tErr := provider.ListGuildContainers(ctx, creds, g.ID, true); tErr == nil {
			gi.Categories = tree.Categories
			gi.Channels = tree.Channels
			for _, cat := range tree.Categories {
				if _, dup := catSeen[cat.ID]; !dup {
					catSeen[cat.ID] = struct{}{}
					allCategories = append(allCategories, cat)
				}
			}
		}
		guilds = append(guilds, gi)
	}

	chans := probe.Channels
	if chans == nil {
		chans = []ChannelInfo{}
	}
	dms := probe.DMs
	if dms == nil {
		dms = []DMChannelSummary{}
	}
	authors := probe.Authors
	if authors == nil {
		authors = []AuthorInfo{}
	}
	warnings := probe.Warnings
	if warnings == nil {
		warnings = []string{}
	}

	summary := &ArchiveSummary{
		ArchiveID:                 a.ID,
		Format:                    probe.Format,
		Label:                     probe.Label,
		Guilds:                    guilds,
		Categories:                allCategories,
		Channels:                  chans,
		DMs:                       dms,
		Authors:                   authors,
		MessageCountEstimate:      probe.MessageCountEstimate,
		HasLocalMedia:             probe.HasLocalMedia,
		ExpiredAttachmentEstimate: probe.ExpiredAttachmentEstimate,
		Warnings:                  warnings,
	}

	a.Completed = true
	a.Summary = summary
	a.UpdatedAt = time.Now().UTC()
	if err := s.saveMeta(a); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.archives[aid] = a
	s.mu.Unlock()
	return summary, nil
}

func (s *ArchiveStore) Delete(aid string) error {
	if _, err := sanitizeImportFileID(aid); err != nil {
		return ErrNotFound
	}
	unlock := s.lockArchive(aid)
	defer unlock()

	s.mu.Lock()
	delete(s.archives, aid)
	s.mu.Unlock()

	dir, err := s.archiveDir(aid)
	if err != nil {
		return err
	}
	// Only removes our staging metadata/copies under tmp/imports/archives/<aid>;
	// LocalOnly user files live outside this directory and are never touched.
	return os.RemoveAll(dir)
}
