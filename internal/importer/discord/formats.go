package discord

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

func synthMsgID(prefix, scope string, idx int) string {
	sum := sha256.Sum256([]byte(scope))
	return fmt.Sprintf("%s-%s-%d", prefix, hex.EncodeToString(sum[:6]), idx+1)
}

const (
	FormatDCEJSON            = "dce_json"
	FormatDiscrubJSON        = "discrub_json"
	FormatDiscrubZIP         = "discrub_zip"
	FormatDiscordDataPackage = "discord_data_package"
	FormatSecondSkin         = "second_skin"

	DefaultMaxZipEntryBytes          int64 = 128 * 1024 * 1024
	DefaultMaxTotalArchiveParseBytes int64 = 512 * 1024 * 1024
	DefaultMaxZipEntries                   = 50000
	DefaultMaxJSONArchiveBytes       int64 = 256 * 1024 * 1024
	defaultMaxArchiveDirFiles              = 5000
	maxArchiveWarnings                     = 200
)

type archiveParseLimits struct {
	MaxZipEntryBytes   int64
	MaxTotalParseBytes int64
	MaxZipEntries      int
	MaxJSONBytes       int64
	MaxDirFiles        int
}

func defaultParseLimits(maxZipBytes int64) archiveParseLimits {
	lim := archiveParseLimits{
		MaxZipEntryBytes:   maxZipBytes,
		MaxTotalParseBytes: DefaultMaxTotalArchiveParseBytes,
		MaxZipEntries:      DefaultMaxZipEntries,
		MaxJSONBytes:       DefaultMaxJSONArchiveBytes,
		MaxDirFiles:        defaultMaxArchiveDirFiles,
	}
	if lim.MaxZipEntryBytes <= 0 {
		lim.MaxZipEntryBytes = DefaultMaxZipEntryBytes
	}
	return lim
}

var errArchiveBudgetExceeded = fmt.Errorf("%w: cumulative archive parse budget exceeded", importer.ErrUnsafePath)
var (
	reJumpURL          = regexp.MustCompile(`https?://(?:(?:ptb|canary)\.)?discord(?:app)?\.com/channels/(@me|\d+)/(\d+)/(\d+)`)
	reSecondSkinEmbed  = regexp.MustCompile(`^<discord\.embeds\.Embed object at 0x[0-9a-fA-F]+>$`)
	reMessageRefMsgID  = regexp.MustCompile(`message_id=(\d+)`)
	reMessageRefChanID = regexp.MustCompile(`channel_id=(\d+)`)
	reMessageRefGuild  = regexp.MustCompile(`guild_id=(\d+)`)
)

type parsedArchive struct {
	Format          string
	Label           string
	SourcePath      string
	MediaRootDir    string
	ZipPath         string
	Guilds          []importer.GuildSummary
	Categories      map[string][]importer.CategoryInfo
	Channels        []importer.ChannelInfo
	DMs             []importer.DMChannelSummary
	Authors         []importer.AuthorInfo
	Messages        []importer.NormalizedMessage
	Threads         map[string]importer.ThreadInfo
	HasLocalMedia      bool
	ExpiredAttCount    int
	Warnings           []string
	warningSet         map[string]struct{}
	suppressedWarnings int
}

func (pa *parsedArchive) addWarning(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	if pa.warningSet == nil {
		pa.warningSet = make(map[string]struct{})
		for _, existing := range pa.Warnings {
			pa.warningSet[existing] = struct{}{}
		}
	}
	if _, dup := pa.warningSet[msg]; dup {
		return
	}
	pa.warningSet[msg] = struct{}{}
	if len(pa.Warnings) < maxArchiveWarnings {
		pa.Warnings = append(pa.Warnings, msg)
	} else {
		pa.suppressedWarnings++
	}
}

type rootFileReadCloser struct {
	f    *os.File
	root *os.Root
}

func (r *rootFileReadCloser) Read(p []byte) (int, error) { return r.f.Read(p) }

func (r *rootFileReadCloser) Close() error {
	err1 := r.f.Close()
	err2 := r.root.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

type limitedZipReadCloser struct {
	rc        io.ReadCloser
	zr        *zip.ReadCloser
	remaining int64
	entryName string
}

func (l *limitedZipReadCloser) Read(p []byte) (int, error) {
	if l.remaining <= 0 {
		var probe [1]byte
		n, err := l.rc.Read(probe[:])
		if n > 0 {
			return 0, fmt.Errorf("%w: zip entry %q exceeded decompression limit", importer.ErrUnsafePath, l.entryName)
		}
		if err == nil {
			return 0, io.EOF
		}
		return 0, err
	}
	if int64(len(p)) > l.remaining {
		p = p[:l.remaining]
	}
	n, err := l.rc.Read(p)
	l.remaining -= int64(n)
	return n, err
}

func (l *limitedZipReadCloser) Close() error {
	err1 := l.rc.Close()
	err2 := l.zr.Close()
	if err1 != nil {
		return err1
	}
	return err2
}

// sanitizeLocalRelPath normalizes Windows separators and rejects NUL/control bytes,
// traversal, drive-letter, UNC, and absolute paths before os.OpenRoot containment.
func sanitizeLocalRelPath(raw string) (string, error) {
	if strings.IndexByte(raw, 0) >= 0 {
		return "", fmt.Errorf("%w: NUL byte in path %q", importer.ErrUnsafePath, raw)
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: empty relative path", importer.ErrUnsafePath)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return "", fmt.Errorf("%w: control character in path %q", importer.ErrUnsafePath, raw)
		}
	}
	if strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, "//") {
		return "", fmt.Errorf("%w: UNC path %q", importer.ErrUnsafePath, raw)
	}
	if len(s) >= 2 && s[1] == ':' && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) {
		return "", fmt.Errorf("%w: absolute drive path %q", importer.ErrUnsafePath, raw)
	}
	norm := strings.ReplaceAll(s, "\\", "/")
	if strings.HasPrefix(norm, "/") || filepath.IsAbs(norm) {
		return "", fmt.Errorf("%w: absolute path %q", importer.ErrUnsafePath, raw)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: parent traversal in %q", importer.ErrUnsafePath, raw)
		}
	}
	cleaned := path.Clean(norm)
	cleaned = strings.TrimPrefix(cleaned, "./")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: unsafe path %q", importer.ErrUnsafePath, raw)
	}
	return cleaned, nil
}

func openConfinedRootFile(baseDir, rawRel string) (io.ReadCloser, int64, error) {
	rel, err := sanitizeLocalRelPath(rawRel)
	if err != nil {
		return nil, 0, err
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return nil, 0, fmt.Errorf("open media root: %w", err)
	}
	// Stat BEFORE Open so a FIFO/device special file never hangs Open().
	info, statErr := root.Stat(rel)
	if statErr != nil {
		_ = root.Close()
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, 0, statErr
		}
		return nil, 0, fmt.Errorf("%w: %v", importer.ErrUnsafePath, statErr)
	}
	if !info.Mode().IsRegular() {
		_ = root.Close()
		return nil, 0, fmt.Errorf("%w: not a regular file", importer.ErrUnsafePath)
	}
	f, err := root.Open(rel)
	if err != nil {
		_ = root.Close()
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, err
		}
		return nil, 0, fmt.Errorf("%w: %v", importer.ErrUnsafePath, err)
	}
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() {
		_ = f.Close()
		_ = root.Close()
		return nil, 0, fmt.Errorf("%w: not a regular file", importer.ErrUnsafePath)
	}
	return &rootFileReadCloser{f: f, root: root}, finfo.Size(), nil
}

func validateConfinedLocalFile(baseDir, rawRel string) (rel string, exists bool, err error) {
	rel, err = sanitizeLocalRelPath(rawRel)
	if err != nil {
		return "", false, err
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return "", false, err
	}
	defer root.Close()
	info, statErr := root.Stat(rel)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return rel, false, nil
		}
		// os.OpenRoot rejects escaping symlinks with an error other than ErrNotExist.
		return "", false, fmt.Errorf("%w: %v", importer.ErrUnsafePath, statErr)
	}
	if !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("%w: path is not a regular file", importer.ErrUnsafePath)
	}
	return rel, true, nil
}

func validateZipEntry(f *zip.File) (string, error) {
	if f.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: symlink zip entry %q", importer.ErrUnsafePath, f.Name)
	}
	rel, err := sanitizeLocalRelPath(f.Name)
	if err != nil {
		return "", err
	}
	return rel, nil
}

func readZipEntryLimited(f *zip.File, maxBytes int64) ([]byte, error) {
	if _, err := validateZipEntry(f); err != nil {
		return nil, err
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxZipEntryBytes
	}
	if f.UncompressedSize64 > uint64(maxBytes) {
		return nil, fmt.Errorf("%w: zip entry %q size %d exceeds limit %d", importer.ErrUnsafePath, f.Name, f.UncompressedSize64, maxBytes)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: zip entry %q decompressed size exceeds limit %d", importer.ErrUnsafePath, f.Name, maxBytes)
	}
	return data, nil
}

func openZipEntryStream(zipPath, entryName string, maxBytes int64) (io.ReadCloser, int64, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxZipEntryBytes
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, 0, err
	}
	for _, f := range zr.File {
		if f.Name != entryName {
			continue
		}
		if _, err := validateZipEntry(f); err != nil {
			_ = zr.Close()
			return nil, 0, err
		}
		if f.UncompressedSize64 > uint64(maxBytes) {
			_ = zr.Close()
			return nil, 0, fmt.Errorf("%w: zip entry %q exceeds limit %d", importer.ErrUnsafePath, f.Name, maxBytes)
		}
		rc, err := f.Open()
		if err != nil {
			_ = zr.Close()
			return nil, 0, err
		}
		return &limitedZipReadCloser{
			rc:        rc,
			zr:        zr,
			remaining: maxBytes,
			entryName: f.Name,
		}, int64(f.UncompressedSize64), nil
	}
	_ = zr.Close()
	return nil, 0, importer.ErrNotFound
}

func parseArchivePath(archivePath, mediaDir string, maxZipBytes int64, now time.Time) (*parsedArchive, error) {
	return parseArchivePathWithLimits(archivePath, mediaDir, defaultParseLimits(maxZipBytes), now)
}

func parseArchivePathWithLimits(archivePath, mediaDir string, limits archiveParseLimits, now time.Time) (*parsedArchive, error) {
	info, err := os.Stat(archivePath)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return parseArchiveDirectory(archivePath, mediaDir, limits, now)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: archive path must be a regular file or directory", importer.ErrUnsafePath)
	}
	if strings.EqualFold(filepath.Ext(archivePath), ".zip") || isZipMagic(archivePath) {
		return parseZipArchive(archivePath, limits, now)
	}
	return parseSingleJSONFile(archivePath, mediaDir, limits.MaxJSONBytes, now)
}

func isZipMagic(p string) bool {
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [4]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return hdr[0] == 'P' && hdr[1] == 'K' && hdr[2] == 3 && hdr[3] == 4
}

func parseArchiveDirectory(dir, mediaDir string, limits archiveParseLimits, now time.Time) (*parsedArchive, error) {
	if idx := findFileCaseInsensitive(dir, "messages", "index.json"); idx != "" {
		return parseDataPackageDir(dir, filepath.Dir(idx), limits, now)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	maxFiles := limits.MaxDirFiles
	if maxFiles <= 0 {
		maxFiles = defaultMaxArchiveDirFiles
	}
	var jsonFiles []string
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 || !strings.EqualFold(filepath.Ext(e.Name()), ".json") {
			continue
		}
		if e.Type() != 0 && !e.Type().IsRegular() {
			continue
		}
		jsonFiles = append(jsonFiles, filepath.Join(dir, e.Name()))
		if len(jsonFiles) > maxFiles {
			return nil, fmt.Errorf("%w: archive directory exceeds %d JSON files", importer.ErrUnsafePath, maxFiles)
		}
	}
	sort.Strings(jsonFiles)
	if len(jsonFiles) == 0 {
		return nil, fmt.Errorf("no supported Discord export files found in %s", dir)
	}
	baseMedia := firstNonEmpty(mediaDir, dir)
	merged := &parsedArchive{
		Label:        filepath.Base(dir),
		SourcePath:   dir,
		MediaRootDir: baseMedia,
		Categories:   make(map[string][]importer.CategoryInfo),
		Threads:      make(map[string]importer.ThreadInfo),
	}
	totalBudget := limits.MaxTotalParseBytes
	if totalBudget <= 0 {
		totalBudget = DefaultMaxTotalArchiveParseBytes
	}
	var usedBytes int64
	for _, jf := range jsonFiles {
		fi, err := os.Stat(jf)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		remaining := totalBudget - usedBytes
		if remaining <= 0 || fi.Size() > remaining {
			return nil, fmt.Errorf("%w: archive directory exceeds total parse budget %d bytes", importer.ErrUnsafePath, totalBudget)
		}
		perFileCap := min(limits.MaxJSONBytes, remaining)
		sub, err := parseSingleJSONFile(jf, baseMedia, perFileCap, now)
		if err != nil {
			if errors.Is(err, importer.ErrUnsafePath) {
				return nil, err
			}
			merged.addWarning(fmt.Sprintf("skipped %s: %v", filepath.Base(jf), err))
			continue
		}
		usedBytes += fi.Size()
		if merged.Format == "" {
			merged.Format = sub.Format
		}
		mergeParsedArchives(merged, sub)
	}
	if merged.Format == "" {
		return nil, fmt.Errorf("no valid Discord JSON exports found in %s", dir)
	}
	finalizeParsedArchive(merged)
	return merged, nil
}

func findFileCaseInsensitive(base string, parts ...string) string {
	cur := base
	for _, want := range parts {
		entries, err := os.ReadDir(cur)
		if err != nil {
			return ""
		}
		found := ""
		for _, e := range entries {
			if strings.EqualFold(e.Name(), want) {
				found = filepath.Join(cur, e.Name())
				break
			}
		}
		if found == "" {
			return ""
		}
		cur = found
	}
	return cur
}

func parseZipArchive(zipPath string, limits archiveParseLimits, now time.Time) (*parsedArchive, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	maxEntries := limits.MaxZipEntries
	if maxEntries <= 0 {
		maxEntries = DefaultMaxZipEntries
	}
	if len(zr.File) > maxEntries {
		return nil, fmt.Errorf("%w: zip archive has %d entries (max %d)", importer.ErrUnsafePath, len(zr.File), maxEntries)
	}

	hasDataPkgIndex := false
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		norm := strings.ToLower(strings.ReplaceAll(f.Name, "\\", "/"))
		if norm == "messages/index.json" || strings.HasSuffix(norm, "/messages/index.json") {
			hasDataPkgIndex = true
			break
		}
	}
	if hasDataPkgIndex {
		return parseDataPackageZip(zipPath, zr, limits, now)
	}
	return parseDiscrubZip(zipPath, zr, limits, now)
}

func parseSingleJSONFile(filePath, mediaDir string, maxJSONBytes int64, now time.Time) (*parsedArchive, error) {
	// Stat BEFORE Open so FIFOs/devices never block Open().
	info, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: archive path is not a regular file", importer.ErrUnsafePath)
	}
	if maxJSONBytes <= 0 {
		maxJSONBytes = DefaultMaxJSONArchiveBytes
	}
	if info.Size() > maxJSONBytes {
		return nil, fmt.Errorf("%w: JSON archive size %d exceeds limit %d", importer.ErrUnsafePath, info.Size(), maxJSONBytes)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: archive path is not a regular file", importer.ErrUnsafePath)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxJSONBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxJSONBytes {
		return nil, fmt.Errorf("%w: JSON archive exceeds limit %d", importer.ErrUnsafePath, maxJSONBytes)
	}
	baseDir := firstNonEmpty(mediaDir, filepath.Dir(filePath))
	format, err := detectJSONFormat(data)
	if err != nil {
		return nil, err
	}
	switch format {
	case FormatDCEJSON:
		return parseDCEJSONBytes(data, filePath, baseDir, now)
	case FormatDiscrubJSON:
		return parseDiscrubJSONBytes(data, filePath, baseDir, "", nil, now)
	case FormatSecondSkin:
		return parseSecondSkinJSONBytes(data, filePath, now)
	default:
		return nil, errors.New(errMsgUnknownExport)
	}
}

func skipJSONAfterOpen(dec *json.Decoder, openDelim json.Delim) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
	}
	_ = openDelim
	return nil
}

func skipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); ok && (d == '{' || d == '[') {
		return skipJSONAfterOpen(dec, d)
	}
	return nil
}

const (
	errMsgEmptyArchiveJSON = "This file is empty. Export a Discord channel or server as JSON or ZIP and try again."
	errMsgUnknownExport    = "This file doesn't look like a supported Discord export (expected DiscordChatExporter JSON, Discrub ZIP/JSON, Discord Data Package ZIP, or second-skin JSON)."
)

// detectJSONFormat streams top-level JSON tokens with O(1) RAM instead of unmarshaling the full tree.
func detectJSONFormat(data []byte) (string, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return "", errors.New(errMsgEmptyArchiveJSON)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	rootTok, err := dec.Token()
	if err != nil {
		return "", errors.New(errMsgUnknownExport)
	}
	switch rootTok {
	case json.Delim('{'):
		var hasGuild, hasChan, hasMsgs bool
		checked := 0
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return "", err
			}
			key, ok := kt.(string)
			if !ok {
				return "", errors.New("invalid JSON object key")
			}
			switch key {
			case "guild":
				hasGuild = true
				if err := skipJSONValue(dec); err != nil {
					return "", err
				}
				if hasGuild && hasChan && hasMsgs {
					return FormatDCEJSON, nil
				}
				continue
			case "channel":
				hasChan = true
				if err := skipJSONValue(dec); err != nil {
					return "", err
				}
				if hasGuild && hasChan && hasMsgs {
					return FormatDCEJSON, nil
				}
				continue
			case "messages":
				hasMsgs = true
				if err := skipJSONValue(dec); err != nil {
					return "", err
				}
				if hasGuild && hasChan && hasMsgs {
					return FormatDCEJSON, nil
				}
				continue
			}

			if checked >= 8 {
				if err := skipJSONValue(dec); err != nil {
					return "", err
				}
				continue
			}
			checked++
			vt, err := dec.Token()
			if err != nil {
				return "", err
			}
			_, keyIsSnowflake := ParseSnowflake(key)
			switch v := vt.(type) {
			case string:
				if keyIsSnowflake == nil {
					return FormatSecondSkin, nil
				}
			case json.Delim:
				if v == '{' {
					foundSS := false
					for dec.More() {
						skt, err := dec.Token()
						if err != nil {
							return "", err
						}
						sk, _ := skt.(string)
						if sk == "message_id" || sk == "jump_url" || (keyIsSnowflake == nil && sk == "content") {
							foundSS = true
						}
						if err := skipJSONValue(dec); err != nil {
							return "", err
						}
					}
					if _, err := dec.Token(); err != nil {
						return "", err
					}
					if foundSS {
						return FormatSecondSkin, nil
					}
				} else if v == '[' {
					if err := skipJSONAfterOpen(dec, v); err != nil {
						return "", err
					}
				}
			}
		}
		if hasGuild && hasChan && hasMsgs {
			return FormatDCEJSON, nil
		}
		return "", errors.New(errMsgUnknownExport)

	case json.Delim('['):
		if !dec.More() {
			return FormatDiscrubJSON, nil
		}
		et, err := dec.Token()
		if err != nil {
			return "", err
		}
		if _, isStr := et.(string); isStr {
			return FormatSecondSkin, nil
		}
		if et == json.Delim('{') {
			var hasMsgID, hasJump, hasID, hasChanID, hasAuthorMap, hasAuthorStr, hasContent bool
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return "", err
				}
				k, _ := kt.(string)
				switch k {
				case "message_id":
					hasMsgID = true
					if err := skipJSONValue(dec); err != nil {
						return "", err
					}
				case "jump_url":
					hasJump = true
					if err := skipJSONValue(dec); err != nil {
						return "", err
					}
				case "id":
					hasID = true
					if err := skipJSONValue(dec); err != nil {
						return "", err
					}
				case "channel_id":
					hasChanID = true
					if err := skipJSONValue(dec); err != nil {
						return "", err
					}
				case "content":
					hasContent = true
					if err := skipJSONValue(dec); err != nil {
						return "", err
					}
				case "author":
					at, err := dec.Token()
					if err != nil {
						return "", err
					}
					switch a := at.(type) {
					case string:
						hasAuthorStr = true
					case json.Delim:
						if a == '{' {
							hasAuthorMap = true
							if err := skipJSONAfterOpen(dec, a); err != nil {
								return "", err
							}
						} else if a == '[' {
							if err := skipJSONAfterOpen(dec, a); err != nil {
								return "", err
							}
						}
					}
				default:
					if err := skipJSONValue(dec); err != nil {
						return "", err
					}
				}
			}
			if hasMsgID || hasJump {
				return FormatSecondSkin, nil
			}
			if hasID && (hasChanID || hasAuthorMap) {
				return FormatDiscrubJSON, nil
			}
			if hasAuthorStr || hasContent {
				return FormatSecondSkin, nil
			}
		}
		return "", errors.New(errMsgUnknownExport)
	default:
		return "", errors.New(errMsgUnknownExport)
	}
}

// --- Format 1: DiscordChatExporter (DCE) JSON ---

type dceExport struct {
	Guild struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		IconURL string `json:"iconUrl"`
	} `json:"guild"`
	Channel struct {
		ID         string `json:"id"`
		Type       string `json:"type"`
		CategoryID string `json:"categoryId"`
		Category   string `json:"category"`
		Name       string `json:"name"`
		Topic      string `json:"topic"`
	} `json:"channel"`
	Messages []dceMessage `json:"messages"`
}

type dceAuthor struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Nickname  string `json:"nickname"`
	IsBot     bool   `json:"isBot"`
	AvatarURL string `json:"avatarUrl"`
}

type dceAttachment struct {
	ID            string  `json:"id"`
	URL           string  `json:"url"`
	FileName      string  `json:"fileName"`
	FileSizeBytes int64   `json:"fileSizeBytes"`
	DurationSecs  float64 `json:"durationSecs"`
	Waveform      string  `json:"waveform"`
}

type dceSticker struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Format    string `json:"format"`
	SourceURL string `json:"sourceUrl"`
}

type dceSnapshotPayload struct {
	Content     string          `json:"content"`
	Attachments []dceAttachment `json:"attachments"`
	Embeds      []dceEmbed      `json:"embeds"`
	Stickers    []dceSticker    `json:"stickers"`
}

type dceMessageSnapshot struct {
	Content     string              `json:"content"`
	Attachments []dceAttachment     `json:"attachments"`
	Embeds      []dceEmbed          `json:"embeds"`
	Stickers    []dceSticker        `json:"stickers"`
	Message     *dceSnapshotPayload `json:"message"`
}

type dceEmbedField struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	IsInline bool   `json:"isInline"`
	Inline   bool   `json:"inline"`
}

type dceEmbed struct {
	Type        string `json:"type"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Author      *struct {
		Name string `json:"name"`
	} `json:"author"`
	Footer *struct {
		Text string `json:"text"`
	} `json:"footer"`
	Fields []dceEmbedField `json:"fields"`
	Thumbnail *struct {
		URL string `json:"url"`
	} `json:"thumbnail"`
	Image *struct {
		URL string `json:"url"`
	} `json:"image"`
	Images []struct {
		URL string `json:"url"`
	} `json:"images"`
	Video *struct {
		URL string `json:"url"`
	} `json:"video"`
}

func parseDCEPoll(raw json.RawMessage) *importer.NormalizedPoll {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	// First try raw Discord snake_case shape.
	var rp rawPoll
	if err := json.Unmarshal(trimmed, &rp); err == nil {
		if np := rp.toNormalized(); np != nil {
			hasAnswers := len(np.Answers) > 0 && (np.Answers[0].Text != "" || np.Answers[0].ID != 0 || np.Answers[0].Emoji != "")
			if hasAnswers || !bytes.Contains(trimmed, []byte(`"pollMedia"`)) && !bytes.Contains(trimmed, []byte(`"answerId"`)) {
				return np
			}
		}
	}
	// Fall back to DCE camelCase shape.
	var dp struct {
		Question struct {
			Text string `json:"text"`
		} `json:"question"`
		Answers []struct {
			AnswerID  int `json:"answerId"`
			ID        int `json:"id"`
			PollMedia struct {
				Text  string `json:"text"`
				Emoji *struct {
					Name string `json:"name"`
				} `json:"emoji"`
			} `json:"pollMedia"`
			Text  string `json:"text"`
			Emoji *struct {
				Name string `json:"name"`
			} `json:"emoji"`
			Votes int `json:"votes"`
		} `json:"answers"`
		Expiry           string `json:"expiry"`
		AllowMultiselect bool   `json:"allowMultiselect"`
		Results          *struct {
			IsFinalized  bool `json:"isFinalized"`
			AnswerCounts []struct {
				ID    int `json:"id"`
				Count int `json:"count"`
			} `json:"answerCounts"`
		} `json:"results"`
	}
	if err := json.Unmarshal(trimmed, &dp); err != nil {
		return nil
	}
	q := strings.TrimSpace(dp.Question.Text)
	if q == "" && len(dp.Answers) == 0 {
		return nil
	}
	voteByID := make(map[int]int)
	totalVotes := 0
	finalized := false
	if dp.Results != nil {
		finalized = dp.Results.IsFinalized
		for _, c := range dp.Results.AnswerCounts {
			voteByID[c.ID] = c.Count
			if c.Count > 0 {
				totalVotes += c.Count
			}
		}
	}
	answers := make([]importer.NormalizedPollAnswer, 0, len(dp.Answers))
	for i, a := range dp.Answers {
		aid := a.AnswerID
		if aid == 0 {
			aid = a.ID
		}
		if aid == 0 {
			aid = i + 1
		}
		text := firstNonEmpty(a.PollMedia.Text, a.Text)
		emoji := ""
		if a.PollMedia.Emoji != nil {
			emoji = a.PollMedia.Emoji.Name
		} else if a.Emoji != nil {
			emoji = a.Emoji.Name
		}
		votes := voteByID[aid]
		if votes == 0 && a.Votes > 0 {
			votes = a.Votes
			totalVotes += a.Votes
		}
		answers = append(answers, importer.NormalizedPollAnswer{
			ID:    aid,
			Text:  text,
			Emoji: emoji,
			Votes: votes,
		})
	}
	return &importer.NormalizedPoll{
		Question:    q,
		Answers:     answers,
		TotalVotes:  totalVotes,
		Finalized:   finalized,
		MultiSelect: dp.AllowMultiselect,
		Expiry:      dp.Expiry,
	}
}

type dceMessage struct {
	ID              string          `json:"id"`
	Type            string          `json:"type"`
	Timestamp       string          `json:"timestamp"`
	TimestampEdited *string         `json:"timestampEdited"`
	IsPinned        bool            `json:"isPinned"`
	Content         string          `json:"content"`
	Author          dceAuthor       `json:"author"`
	Attachments []dceAttachment `json:"attachments"`
	Embeds      []dceEmbed      `json:"embeds"`
	Stickers    []dceSticker    `json:"stickers"`
	Reactions   []struct {
		Emoji struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"emoji"`
		Count int `json:"count"`
	} `json:"reactions"`
	Mentions  []dceAuthor `json:"mentions"`
	Reference *struct {
		Type      string `json:"type"`
		MessageID string `json:"messageId"`
		ChannelID string `json:"channelId"`
		GuildID   string `json:"guildId"`
	} `json:"reference"`
	MessageSnapshots []dceMessageSnapshot `json:"messageSnapshots"`
	Poll             json.RawMessage      `json:"poll"`
}

func dceMessageTypeInt(t string) int {
	s := strings.TrimSpace(t)
	if s == "" {
		return 0
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	switch strings.ToLower(s) {
	case "default":
		return 0
	case "recipientadd":
		return 1
	case "recipientremove":
		return 2
	case "call":
		return 3
	case "channelnamechange":
		return 4
	case "channeliconchange":
		return 5
	case "channelpinnedmessage":
		return 6
	case "guildmemberjoin", "userjoin":
		return 7
	case "userpremiumguildsubscription", "guildboost":
		return 8
	case "userpremiumguildsubscriptiontier1":
		return 9
	case "userpremiumguildsubscriptiontier2":
		return 10
	case "userpremiumguildsubscriptiontier3":
		return 11
	case "channelfollowadd":
		return 12
	case "threadcreated":
		return 18
	case "reply":
		return 19
	case "applicationcommand", "chatinputcommand":
		return 20
	case "threadstartermessage":
		return 21
	case "guildinvitereminder":
		return 22
	case "contextmenucommand":
		return 23
	case "automoderationaction":
		return 24
	default:
		return 0
	}
}

func dceChannelTypeInt(t string) int {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "directmessage":
		return 1
	case "guildvoicechat":
		return 2
	case "directmessagegroup":
		return 3
	case "guildnews":
		return 5
	case "guildnewsthread":
		return 10
	case "guildpublicthread":
		return 11
	case "guildprivatethread":
		return 12
	case "guildstagevoice":
		return 13
	case "guildforum":
		return 15
	case "guildmedia":
		return 16
	default:
		return 0
	}
}

func parseDCEJSONBytes(data []byte, filePath, mediaRoot string, now time.Time) (*parsedArchive, error) {
	var exp dceExport
	if err := json.Unmarshal(data, &exp); err != nil {
		return nil, fmt.Errorf("parse DCE JSON: %w", err)
	}

	pa := &parsedArchive{
		Format:       FormatDCEJSON,
		Label:        firstNonEmpty(exp.Guild.Name, exp.Channel.Name, filepath.Base(filePath)),
		SourcePath:   filePath,
		MediaRootDir: mediaRoot,
		Categories:   make(map[string][]importer.CategoryInfo),
		Threads:      make(map[string]importer.ThreadInfo),
	}

	chType := dceChannelTypeInt(exp.Channel.Type)
	isDM := chType == 1 || chType == 3 || exp.Guild.ID == "" || exp.Guild.ID == "0"
	guildID := exp.Guild.ID
	if isDM {
		guildID = ""
		pa.DMs = append(pa.DMs, importer.DMChannelSummary{
			ID:   exp.Channel.ID,
			Name: firstNonEmpty(exp.Channel.Name, "Direct Message"),
			Type: chType,
		})
	} else {
		pa.Guilds = append(pa.Guilds, importer.GuildSummary{
			ID:           guildID,
			Name:         firstNonEmpty(exp.Guild.Name, "Discord Server"),
			IconURL:      sanitizeHTTPURL(exp.Guild.IconURL),
			ChannelCount: 1,
		})
		catID := exp.Channel.CategoryID
		if exp.Channel.CategoryID != "" || exp.Channel.Category != "" {
			catID = firstNonEmpty(exp.Channel.CategoryID, "cat-"+exp.Channel.Category)
			pa.Categories[guildID] = append(pa.Categories[guildID], importer.CategoryInfo{
				ID:   catID,
				Name: firstNonEmpty(exp.Channel.Category, "General"),
			})
		}
		pa.Channels = append(pa.Channels, importer.ChannelInfo{
			ID:           exp.Channel.ID,
			GuildID:      guildID,
			CategoryID:   catID,
			Name:         firstNonEmpty(exp.Channel.Name, exp.Channel.ID),
			Topic:        exp.Channel.Topic,
			Type:         chType,
			MessageCount: len(exp.Messages),
		})
	}

	msgByID := make(map[string]dceMessage, len(exp.Messages))
	for _, m := range exp.Messages {
		if m.ID != "" {
			msgByID[m.ID] = m
		}
	}

	resolveMaps := importer.ResolveMaps{
		Users:    make(map[string]string),
		Channels: map[string]string{exp.Channel.ID: exp.Channel.Name},
	}

	for msgIdx, m := range exp.Messages {
		if strings.TrimSpace(m.ID) == "" {
			m.ID = synthMsgID("dce", exp.Channel.ID+"|"+filepath.Base(filePath), msgIdx)
		}
		if m.Author.ID != "" {
			resolveMaps.Users[m.Author.ID] = firstNonEmpty(m.Author.Nickname, m.Author.Name)
		}
		var mentionIDs []string
		for _, u := range m.Mentions {
			if u.ID != "" {
				mentionIDs = append(mentionIDs, u.ID)
				resolveMaps.Users[u.ID] = firstNonEmpty(u.Nickname, u.Name)
			}
		}

		rawContent := m.Content
		rawAtts := slices.Clone(m.Attachments)
		rawEmbeds := slices.Clone(m.Embeds)
		rawStickers := slices.Clone(m.Stickers)
		forwarded := len(m.MessageSnapshots) > 0
		appendSnap := func(c string, a []dceAttachment, e []dceEmbed, st []dceSticker) {
			if c != "" {
				if rawContent != "" {
					rawContent += "\n\n" + c
				} else {
					rawContent = c
				}
			}
			rawAtts = append(rawAtts, a...)
			rawEmbeds = append(rawEmbeds, e...)
			rawStickers = append(rawStickers, st...)
		}
		for _, snap := range m.MessageSnapshots {
			appendSnap(snap.Content, snap.Attachments, snap.Embeds, snap.Stickers)
			if snap.Message != nil {
				appendSnap(snap.Message.Content, snap.Message.Attachments, snap.Message.Embeds, snap.Message.Stickers)
			}
		}

		poll := parseDCEPoll(m.Poll)
		msgType := dceMessageTypeInt(m.Type)
		if isEmptySystemMessage(msgType, rawContent, len(rawAtts), len(rawEmbeds), len(rawStickers), poll != nil) {
			continue
		}

		content := importer.NormalizeDiscordMarkdown(rawContent, resolveMaps)
		ts := parseDiscordTimestamp(m.Timestamp)
		var low22 uint32
		if sf, err := ParseSnowflake(m.ID); err == nil {
			low22 = SnowflakeLow22(sf)
			if ts.IsZero() {
				ts = SnowflakeTime(sf)
			}
		}
		var editedAt *time.Time
		if m.TimestampEdited != nil && *m.TimestampEdited != "" {
			if et := parseDiscordTimestamp(*m.TimestampEdited); !et.IsZero() {
				editedAt = &et
			}
		}

		embeds := make([]importer.NormalizedEmbed, 0, len(rawEmbeds))
		for _, e := range rawEmbeds {
			safeURL := sanitizeHTTPURL(e.URL)
			ne := importer.NormalizedEmbed{
				Type:        e.Type,
				URL:         safeURL,
				Title:       e.Title,
				Description: e.Description,
				Domain:      importer.ExtractDomain(safeURL),
			}
			if e.Author != nil {
				ne.AuthorName = e.Author.Name
			}
			if e.Footer != nil {
				ne.Footer = e.Footer.Text
			}
			if len(e.Fields) > 0 {
				ne.Fields = make([]importer.EmbedField, 0, len(e.Fields))
				for _, f := range e.Fields {
					if f.Name == "" && f.Value == "" {
						continue
					}
					ne.Fields = append(ne.Fields, importer.EmbedField{
						Name:   f.Name,
						Value:  f.Value,
						Inline: f.IsInline || f.Inline,
					})
				}
			}
			if e.Thumbnail != nil {
				ne.ThumbURL = sanitizeHTTPURL(e.Thumbnail.URL)
			}
			if e.Image != nil {
				ne.ImageURL = sanitizeHTTPURL(e.Image.URL)
			} else if len(e.Images) > 0 {
				ne.ImageURL = sanitizeHTTPURL(e.Images[0].URL)
			}
			if e.Video != nil {
				ne.VideoURL = sanitizeHTTPURL(e.Video.URL)
			}
			embeds = append(embeds, ne)
		}

		atts := make([]importer.NormalizedAttachment, 0, len(rawAtts))
		seenRef := make(map[string]struct{}, len(rawAtts))
		for i, a := range rawAtts {
			attID := firstNonEmpty(a.ID, strconv.Itoa(i))
			var durMs int64
			if a.DurationSecs > 0 {
				durMs = int64(math.Round(a.DurationSecs * 1000))
			}
			na := importer.NormalizedAttachment{
				Ref:        uniqueAttRef(seenRef, m.ID+":"+attID, i),
				ID:         attID,
				Filename:   firstNonEmpty(a.FileName, path.Base(strings.ReplaceAll(a.URL, "\\", "/"))),
				Size:       a.FileSizeBytes,
				DurationMs: durMs,
				Waveform:   decodeDiscordWaveform(a.Waveform),
			}
			rawURL := strings.TrimSpace(a.URL)
			if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
				expAt, expired := ParseCDNExpiry(rawURL, now)
				na.URL = rawURL
				na.BaseURL = StripCDNQuery(rawURL)
				na.ExpiresAt = expAt
				if expired {
					na.MediaStatus = importer.MediaStatusCDNExpired
					pa.ExpiredAttCount++
				} else {
					na.MediaStatus = importer.MediaStatusCDNLive
				}
			} else if rawURL != "" {
				// Local relative path from DCE --media: normalize \ -> / and confine strictly via os.OpenRoot.
				rel, exists, vErr := validateConfinedLocalFile(mediaRoot, rawURL)
				if vErr != nil {
					na.LocalRelPath = rawURL
					na.MediaStatus = importer.MediaStatusCDNExpired
					pa.addWarning(fmt.Sprintf("blocked unsafe local attachment path %q on message %s: %v", rawURL, m.ID, vErr))
				} else if exists {
					na.LocalRelPath = rel
					na.MediaStatus = importer.MediaStatusLocal
					pa.HasLocalMedia = true
				} else {
					na.LocalRelPath = rel
					na.MediaStatus = importer.MediaStatusCDNExpired
					pa.addWarning(fmt.Sprintf("local media file %q not found under media directory", rel))
				}
			}
			atts = append(atts, na)
		}

		stickers := make([]importer.NormalizedSticker, 0, len(rawStickers))
		for _, s := range rawStickers {
			stickers = append(stickers, importer.NormalizedSticker{
				ID:   s.ID,
				Name: s.Name,
				URL:  sanitizeHTTPURL(s.SourceURL),
			})
		}
		reactions := make([]importer.NormalizedReaction, 0, len(m.Reactions))
		for _, r := range m.Reactions {
			reactions = append(reactions, importer.NormalizedReaction{
				Emoji:   r.Emoji.Name,
				EmojiID: r.Emoji.ID,
				Count:   r.Count,
			})
		}

		var replyTo *importer.NormalizedReplyRef
		if !forwarded && m.Reference != nil && m.Reference.MessageID != "" && !strings.EqualFold(strings.TrimSpace(m.Reference.Type), "forward") {
			replyTo = &importer.NormalizedReplyRef{
				MessageID: m.Reference.MessageID,
				ChannelID: firstNonEmpty(m.Reference.ChannelID, exp.Channel.ID),
				GuildID:   firstNonEmpty(m.Reference.GuildID, guildID),
			}
			if refMsg, ok := msgByID[m.Reference.MessageID]; ok {
				replyTo.AuthorID = refMsg.Author.ID
				replyTo.AuthorName = firstNonEmpty(refMsg.Author.Nickname, refMsg.Author.Name)
				replyTo.Excerpt = truncateExcerpt(importer.NormalizeDiscordMarkdown(refMsg.Content, resolveMaps), 140)
			}
		}

		links, domains := importer.ExtractLinks(content, embeds)
		jumpGuild := firstNonEmpty(guildID, "@me")
		pa.Messages = append(pa.Messages, importer.NormalizedMessage{
			ID:          m.ID,
			Provider:    "discord",
			GuildID:     guildID,
			ChannelID:   exp.Channel.ID,
			ChannelName: exp.Channel.Name,
			Author: importer.AuthorInfo{
				ID:          m.Author.ID,
				Username:    m.Author.Name,
				GlobalName:  m.Author.Nickname,
				DisplayName: firstNonEmpty(m.Author.Nickname, m.Author.Name),
				AvatarURL:   sanitizeHTTPURL(m.Author.AvatarURL),
				Bot:         m.Author.IsBot,
			},
			Content:        content,
			RawContent:     rawContent,
			Timestamp:      ts,
			EditedAt:       editedAt,
			Pinned:         m.IsPinned,
			MessageType:    msgType,
			SnowflakeLow22: low22,
			JumpURL:        fmt.Sprintf("https://discord.com/channels/%s/%s/%s", jumpGuild, exp.Channel.ID, m.ID),
			MentionIDs:     mentionIDs,
			Links:          links,
			Domains:        domains,
			Attachments:    atts,
			Embeds:         embeds,
			Stickers:       stickers,
			Reactions:      reactions,
			Poll:           poll,
			ReplyTo:        replyTo,
			Forwarded:      forwarded,
		})
	}

	if !isDM && len(pa.Channels) == 1 {
		pa.Channels[0].MessageCount = len(pa.Messages)
	}
	finalizeParsedArchive(pa)
	return pa, nil
}

// --- Format 2: Discrub JSON & ZIP ---

type zipMediaEntry struct {
	entryName string
	baseLower string
}

type zipMediaIndex struct {
	count    int
	byToken  map[string]string
	byExact  map[string]string
	bySuffix map[string]string
}

func buildZipMediaIndex(entries []zipMediaEntry) *zipMediaIndex {
	if len(entries) == 0 {
		return nil
	}
	idx := &zipMediaIndex{
		count:    len(entries),
		byToken:  make(map[string]string, len(entries)),
		byExact:  make(map[string]string, len(entries)),
		bySuffix: make(map[string]string, len(entries)*2),
	}
	for _, e := range entries {
		if _, ok := idx.byExact[e.baseLower]; !ok {
			idx.byExact[e.baseLower] = e.entryName
		}
		// Index suffixes after '_' or '-' delimiters for positional prefixes (e.g. "0_art.png").
		for i := 0; i < len(e.baseLower); i++ {
			if e.baseLower[i] == '_' || e.baseLower[i] == '-' {
				suf := e.baseLower[i+1:]
				if suf != "" {
					if _, ok := idx.bySuffix[suf]; !ok {
						idx.bySuffix[suf] = e.entryName
					}
				}
			}
		}
		// Index alphanumeric/digit tokens of length >= 6 for O(1) attachment-ID matching.
		start := -1
		for i := 0; i <= len(e.baseLower); i++ {
			isAlnum := i < len(e.baseLower) && ((e.baseLower[i] >= '0' && e.baseLower[i] <= '9') || (e.baseLower[i] >= 'a' && e.baseLower[i] <= 'z'))
			if isAlnum {
				if start < 0 {
					start = i
				}
			} else if start >= 0 {
				tok := e.baseLower[start:i]
				if len(tok) >= 6 {
					if _, ok := idx.byToken[tok]; !ok {
						idx.byToken[tok] = e.entryName
					}
				}
				start = -1
			}
		}
	}
	return idx
}

func (idx *zipMediaIndex) match(att importer.NormalizedAttachment) string {
	if idx == nil || idx.count == 0 {
		return ""
	}
	idLower := strings.ToLower(strings.TrimSpace(att.ID))
	if len(idLower) >= 6 {
		if hit, ok := idx.byToken[idLower]; ok {
			return hit
		}
	}
	fnLower := strings.ToLower(strings.TrimSpace(att.Filename))
	if fnLower != "" {
		if hit, ok := idx.byExact[fnLower]; ok {
			return hit
		}
		if hit, ok := idx.bySuffix[fnLower]; ok {
			return hit
		}
	}
	return ""
}

func matchDiscrubZipMedia(att importer.NormalizedAttachment, entries []zipMediaEntry) string {
	return buildZipMediaIndex(entries).match(att)
}

func parseDiscrubZip(zipPath string, zr *zip.ReadCloser, limits archiveParseLimits, now time.Time) (*parsedArchive, error) {
	pa := &parsedArchive{
		Format:     FormatDiscrubZIP,
		Label:      strings.TrimSuffix(filepath.Base(zipPath), filepath.Ext(zipPath)),
		SourcePath: zipPath,
		ZipPath:    zipPath,
		Categories: make(map[string][]importer.CategoryInfo),
		Threads:    make(map[string]importer.ThreadInfo),
	}

	var mediaEntries []zipMediaEntry
	var jsonFiles []*zip.File

	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			pa.addWarning(fmt.Sprintf("skipped symlink entry %q in ZIP archive", f.Name))
			continue
		}
		rel, err := validateZipEntry(f)
		if err != nil {
			pa.addWarning(fmt.Sprintf("skipped unsafe zip entry %q: %v", f.Name, err))
			continue
		}
		if strings.EqualFold(path.Ext(rel), ".json") {
			jsonFiles = append(jsonFiles, f)
			continue
		}
		mediaEntries = append(mediaEntries, zipMediaEntry{
			entryName: f.Name,
			baseLower: strings.ToLower(path.Base(rel)),
		})
	}

	mediaIdx := buildZipMediaIndex(mediaEntries)
	sort.Slice(jsonFiles, func(i, j int) bool { return jsonFiles[i].Name < jsonFiles[j].Name })

	totalBudget := limits.MaxTotalParseBytes
	if totalBudget <= 0 {
		totalBudget = DefaultMaxTotalArchiveParseBytes
	}
	var usedBytes int64
	foundMessages := false
	for _, f := range jsonFiles {
		remaining := totalBudget - usedBytes
		if remaining <= 0 {
			return nil, fmt.Errorf("%w: zip archive exceeded cumulative parse limit %d bytes", importer.ErrUnsafePath, totalBudget)
		}
		entryCap := min(limits.MaxZipEntryBytes, remaining)
		data, err := readZipEntryLimited(f, entryCap)
		if err != nil {
			if errors.Is(err, importer.ErrUnsafePath) {
				return nil, err
			}
			pa.addWarning(fmt.Sprintf("could not read %s: %v", f.Name, err))
			continue
		}
		usedBytes += int64(len(data))
		trimmed := bytes.TrimSpace(data)
		if len(trimmed) == 0 || trimmed[0] != '[' {
			continue
		}
		sub, err := parseDiscrubJSONBytes(data, f.Name, "", zipPath, mediaIdx, now)
		if err != nil {
			pa.addWarning(fmt.Sprintf("skipped %s: %v", f.Name, err))
			continue
		}
		foundMessages = true
		mergeParsedArchives(pa, sub)
	}
	if !foundMessages {
		return nil, fmt.Errorf("no Discrub message JSON files found in %s", filepath.Base(zipPath))
	}
	pa.Format = FormatDiscrubZIP
	finalizeParsedArchive(pa)
	return pa, nil
}

func parseDiscrubJSONBytes(data []byte, filePath, mediaRoot, zipPath string, mediaIdx *zipMediaIndex, now time.Time) (*parsedArchive, error) {
	var rawMsgs []rawMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&rawMsgs); err != nil {
		return nil, fmt.Errorf("parse Discrub JSON: %w", err)
	}

	pa := &parsedArchive{
		Format:       FormatDiscrubJSON,
		Label:        strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath)),
		SourcePath:   filePath,
		MediaRootDir: mediaRoot,
		ZipPath:      zipPath,
		Categories:   make(map[string][]importer.CategoryInfo),
		Threads:      make(map[string]importer.ThreadInfo),
	}

	chSeen := make(map[string]*importer.ChannelInfo)
	unmappedCount := 0
	for msgIdx, rm := range rawMsgs {
		if strings.TrimSpace(rm.ID) == "" {
			rm.ID = synthMsgID("discrub", firstNonEmpty(rm.ChannelID, filepath.Base(filePath)), msgIdx)
		}
		msg := rm.toNormalized(rm.GuildID, importer.ResolveMaps{}, now)
		if isEmptySystemMessage(msg.MessageType, msg.Content, len(msg.Attachments), len(msg.Embeds), len(msg.Stickers), msg.Poll != nil) {
			continue
		}
		if msg.ChannelID == "" {
			msg.ChannelID = "discrub-channel"
		}
		for i := range msg.Attachments {
			att := &msg.Attachments[i]
			if zipPath != "" {
				if entry := mediaIdx.match(*att); entry != "" {
					att.ZipEntryPath = entry
					att.MediaStatus = importer.MediaStatusLocal
					pa.HasLocalMedia = true
					continue
				}
				if mediaIdx != nil && mediaIdx.count > 0 {
					unmappedCount++
				}
			}
			if att.MediaStatus == importer.MediaStatusCDNExpired {
				pa.ExpiredAttCount++
			}
		}
		pa.Messages = append(pa.Messages, msg)
		if ch, ok := chSeen[msg.ChannelID]; ok {
			ch.MessageCount++
		} else {
			chSeen[msg.ChannelID] = &importer.ChannelInfo{
				ID:           msg.ChannelID,
				GuildID:      msg.GuildID,
				Name:         firstNonEmpty(msg.ChannelName, inferChannelNameFromFilename(filePath), msg.ChannelID),
				Type:         0,
				MessageCount: 1,
			}
		}
	}

	if unmappedCount > 0 {
		pa.Warnings = append(pa.Warnings, fmt.Sprintf("%d attachment(s) were not matched in ZIP media folders and fell back to remote CDN URLs", unmappedCount))
	}

	guildSeen := make(map[string]bool)
	for _, ch := range chSeen {
		if ch.GuildID == "" {
			pa.DMs = append(pa.DMs, importer.DMChannelSummary{
				ID:   ch.ID,
				Name: ch.Name,
				Type: 1,
			})
		} else {
			pa.Channels = append(pa.Channels, *ch)
			if !guildSeen[ch.GuildID] {
				guildSeen[ch.GuildID] = true
				pa.Guilds = append(pa.Guilds, importer.GuildSummary{
					ID:   ch.GuildID,
					Name: "Discord Server " + ch.GuildID,
				})
			}
		}
	}
	finalizeParsedArchive(pa)
	return pa, nil
}

func inferChannelNameFromFilename(p string) string {
	base := strings.TrimSuffix(path.Base(strings.ReplaceAll(p, "\\", "/")), path.Ext(p))
	if idx := strings.LastIndex(base, "_page_"); idx > 0 {
		base = base[:idx]
	}
	return strings.TrimSpace(base)
}

// --- Format 3: Discord Official Data Package (ZIP or Directory) ---

type dataPkgChannelMeta struct {
	ID    string `json:"id"`
	Type  any    `json:"type"`
	Name  string `json:"name"`
	Guild *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"guild"`
	Recipients []string `json:"recipients"`
}

func (c dataPkgChannelMeta) typeInt() int {
	switch v := c.Type.(type) {
	case float64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	case string:
		switch strings.ToUpper(strings.TrimSpace(v)) {
		case "DM":
			return 1
		case "GROUP_DM":
			return 3
		case "GUILD_TEXT":
			return 0
		case "PUBLIC_THREAD":
			return 11
		case "PRIVATE_THREAD":
			return 12
		default:
			n, _ := strconv.Atoi(v)
			return n
		}
	default:
		return 0
	}
}

func parseDataPackageZip(zipPath string, zr *zip.ReadCloser, limits archiveParseLimits, now time.Time) (*parsedArchive, error) {
	files := make(map[string]*zip.File)
	var msgPrefix string
	var accountUserFile *zip.File

	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if _, err := validateZipEntry(f); err != nil {
			continue
		}
		norm := strings.ReplaceAll(f.Name, "\\", "/")
		lower := strings.ToLower(norm)
		files[lower] = f
		if lower == "messages/index.json" {
			msgPrefix = "messages/"
		} else if strings.HasSuffix(lower, "/messages/index.json") {
			msgPrefix = lower[:len(lower)-len("index.json")]
		}
		if lower == "account/user.json" || strings.HasSuffix(lower, "/account/user.json") {
			accountUserFile = f
		}
	}

	totalBudget := limits.MaxTotalParseBytes
	if totalBudget <= 0 {
		totalBudget = DefaultMaxTotalArchiveParseBytes
	}
	var usedBytes int64
	readFile := func(key string) ([]byte, error) {
		f, ok := files[key]
		if !ok {
			return nil, os.ErrNotExist
		}
		remaining := totalBudget - usedBytes
		if remaining <= 0 {
			return nil, fmt.Errorf("%w (%d bytes)", errArchiveBudgetExceeded, totalBudget)
		}
		b, err := readZipEntryLimited(f, min(limits.MaxZipEntryBytes, remaining))
		if err != nil {
			if errors.Is(err, importer.ErrUnsafePath) && remaining < limits.MaxZipEntryBytes {
				return nil, fmt.Errorf("%w (%d bytes)", errArchiveBudgetExceeded, totalBudget)
			}
			return nil, err
		}
		usedBytes += int64(len(b))
		return b, nil
	}

	selfAuthor := importer.AuthorInfo{ID: "self", Username: "Me"}
	if accountUserFile != nil {
		remaining := totalBudget - usedBytes
		if remaining > 0 {
			if b, err := readZipEntryLimited(accountUserFile, min(limits.MaxZipEntryBytes, remaining)); err == nil {
				usedBytes += int64(len(b))
				selfAuthor = parseDataPkgAccountUser(b, selfAuthor)
			}
		}
	}

	indexBytes, err := readFile(msgPrefix + "index.json")
	if err != nil {
		return nil, fmt.Errorf("read data package index.json: %w", err)
	}
	var indexMap map[string]*string
	if err := json.Unmarshal(indexBytes, &indexMap); err != nil {
		return nil, fmt.Errorf("parse data package index.json: %w", err)
	}

	// Discover channel folders under msgPrefix.
	chanDirs := make(map[string]string) // channelID -> lower folder prefix ending with /
	for lower := range files {
		if !strings.HasPrefix(lower, msgPrefix) {
			continue
		}
		rest := strings.TrimPrefix(lower, msgPrefix)
		slash := strings.IndexByte(rest, '/')
		if slash <= 0 {
			continue
		}
		folder := rest[:slash]
		cid := strings.TrimPrefix(folder, "c")
		chanDirs[cid] = msgPrefix + folder + "/"
	}

	return buildDataPackageArchive(filepath.Base(zipPath), zipPath, selfAuthor, indexMap, chanDirs, readFile, now)
}

func readConfinedRootBytes(root *os.Root, rel string, maxBytes int64) ([]byte, error) {
	cleanRel, err := sanitizeLocalRelPath(rel)
	if err != nil {
		return nil, err
	}
	// Stat BEFORE Open so a FIFO/device special file never hangs Open().
	info, statErr := root.Stat(cleanRel)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, statErr
		}
		return nil, fmt.Errorf("%w: %v", importer.ErrUnsafePath, statErr)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: file %q is not a regular file", importer.ErrUnsafePath, cleanRel)
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxZipEntryBytes
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("%w: file %q size %d exceeds limit %d", importer.ErrUnsafePath, cleanRel, info.Size(), maxBytes)
	}
	f, err := root.Open(cleanRel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", importer.ErrUnsafePath, err)
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !finfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: file %q is not a regular file", importer.ErrUnsafePath, cleanRel)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%w: file %q exceeds size limit %d", importer.ErrUnsafePath, cleanRel, maxBytes)
	}
	return data, nil
}

func parseDataPackageDir(rootDir, messagesDir string, limits archiveParseLimits, now time.Time) (*parsedArchive, error) {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, fmt.Errorf("open data package root: %w", err)
	}
	defer root.Close()

	relFromRoot := func(absPath string) (string, error) {
		rel, err := filepath.Rel(rootDir, absPath)
		if err != nil {
			return "", err
		}
		return sanitizeLocalRelPath(rel)
	}

	totalBudget := limits.MaxTotalParseBytes
	if totalBudget <= 0 {
		totalBudget = DefaultMaxTotalArchiveParseBytes
	}
	var usedBytes int64
	readFile := func(relKey string) ([]byte, error) {
		remaining := totalBudget - usedBytes
		if remaining <= 0 {
			return nil, fmt.Errorf("%w (%d bytes)", errArchiveBudgetExceeded, totalBudget)
		}
		b, err := readConfinedRootBytes(root, relKey, min(limits.MaxJSONBytes, remaining))
		if err != nil {
			if errors.Is(err, importer.ErrUnsafePath) && remaining < limits.MaxJSONBytes {
				return nil, fmt.Errorf("%w (%d bytes)", errArchiveBudgetExceeded, totalBudget)
			}
			return nil, err
		}
		usedBytes += int64(len(b))
		return b, nil
	}

	selfAuthor := importer.AuthorInfo{ID: "self", Username: "Me"}
	if acct := findFileCaseInsensitive(rootDir, "account", "user.json"); acct != "" {
		if rel, err := relFromRoot(acct); err == nil {
			if b, err := readFile(rel); err == nil {
				selfAuthor = parseDataPkgAccountUser(b, selfAuthor)
			}
		}
	}
	indexPath := findFileCaseInsensitive(messagesDir, "index.json")
	indexRel, err := relFromRoot(indexPath)
	if err != nil {
		return nil, err
	}
	indexBytes, err := readFile(indexRel)
	if err != nil {
		return nil, err
	}
	var indexMap map[string]*string
	if err := json.Unmarshal(indexBytes, &indexMap); err != nil {
		return nil, err
	}

	msgRelDir, err := relFromRoot(messagesDir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(messagesDir)
	if err != nil {
		return nil, err
	}
	chanDirs := make(map[string]string)
	for _, e := range entries {
		if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		cid := strings.TrimPrefix(e.Name(), "c")
		chanDirs[cid] = path.Join(msgRelDir, e.Name()) + "/"
	}
	return buildDataPackageArchive(filepath.Base(rootDir), rootDir, selfAuthor, indexMap, chanDirs, readFile, now)
}

func parseDataPkgAccountUser(b []byte, fallback importer.AuthorInfo) importer.AuthorInfo {
	var raw struct {
		ID         json.Number `json:"id"`
		Username   string      `json:"username"`
		GlobalName string      `json:"global_name"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return fallback
	}
	return importer.AuthorInfo{
		ID:          firstNonEmpty(raw.ID.String(), fallback.ID),
		Username:    firstNonEmpty(raw.Username, fallback.Username),
		GlobalName:  raw.GlobalName,
		DisplayName: firstNonEmpty(raw.GlobalName, raw.Username, fallback.Username),
	}
}

func buildDataPackageArchive(
	label, sourcePath string,
	selfAuthor importer.AuthorInfo,
	indexMap map[string]*string,
	chanDirs map[string]string,
	readFile func(key string) ([]byte, error),
	now time.Time,
) (*parsedArchive, error) {
	pa := &parsedArchive{
		Format:     FormatDiscordDataPackage,
		Label:      label,
		SourcePath: sourcePath,
		Categories: make(map[string][]importer.CategoryInfo),
		Threads:    make(map[string]importer.ThreadInfo),
		Warnings: []string{
			"Discord Official Data Packages contain only messages sent by your own account; messages from other participants are not included.",
		},
	}

	guildSeen := make(map[string]bool)
	cids := make([]string, 0, len(chanDirs))
	for cid := range chanDirs {
		cids = append(cids, cid)
	}
	sort.Strings(cids)

	for _, cid := range cids {
		prefix := chanDirs[cid]
		var meta dataPkgChannelMeta
		if cb, err := readFile(prefix + "channel.json"); err == nil {
			dec := json.NewDecoder(bytes.NewReader(cb))
			dec.UseNumber()
			_ = dec.Decode(&meta)
		}
		channelID := firstNonEmpty(meta.ID, cid)
		indexName := ""
		if ptr := indexMap[channelID]; ptr != nil {
			indexName = *ptr
		} else if ptr := indexMap[cid]; ptr != nil {
			indexName = *ptr
		}

		chType := meta.typeInt()
		guildID := ""
		guildName := ""
		if meta.Guild != nil {
			guildID = meta.Guild.ID
			guildName = meta.Guild.Name
		}
		chName := firstNonEmpty(meta.Name, indexName, channelID)
		isDM := chType == 1 || chType == 3 || guildID == ""

		var msgs []importer.NormalizedMessage
		mb, jErr := readFile(prefix + "messages.json")
		if errors.Is(jErr, errArchiveBudgetExceeded) {
			return nil, jErr
		}
		if jErr == nil {
			parsed, expCnt, pErr := parseDataPkgMessagesJSON(mb, guildID, channelID, chName, selfAuthor, now)
			if pErr != nil {
				pa.addWarning(fmt.Sprintf("channel %s messages.json: %v", channelID, pErr))
			} else {
				msgs = parsed
				pa.ExpiredAttCount += expCnt
			}
		} else {
			cb, cErr := readFile(prefix + "messages.csv")
			if errors.Is(cErr, errArchiveBudgetExceeded) {
				return nil, cErr
			}
			if cErr == nil {
				parsed, expCnt, pErr := parseDataPkgMessagesCSV(cb, guildID, channelID, chName, selfAuthor, now)
				if pErr != nil {
					pa.addWarning(fmt.Sprintf("channel %s messages.csv: %v", channelID, pErr))
				} else {
					msgs = parsed
					pa.ExpiredAttCount += expCnt
				}
			}
		}

		if isDM {
			pa.DMs = append(pa.DMs, importer.DMChannelSummary{
				ID:   channelID,
				Name: chName,
				Type: max(chType, 1),
			})
		} else {
			if !guildSeen[guildID] {
				guildSeen[guildID] = true
				pa.Guilds = append(pa.Guilds, importer.GuildSummary{
					ID:   guildID,
					Name: firstNonEmpty(guildName, "Discord Server "+guildID),
				})
			}
			pa.Channels = append(pa.Channels, importer.ChannelInfo{
				ID:           channelID,
				GuildID:      guildID,
				Name:         chName,
				Type:         chType,
				MessageCount: len(msgs),
			})
		}
		pa.Messages = append(pa.Messages, msgs...)
	}

	if pa.ExpiredAttCount > 0 {
		pa.Warnings = append(pa.Warnings, fmt.Sprintf("%d attachment URL(s) have expired Discord CDN signatures; attach a Bot token to refresh server attachments.", pa.ExpiredAttCount))
	}
	finalizeParsedArchive(pa)
	return pa, nil
}

func parseDataPkgMessagesJSON(data []byte, guildID, channelID, chName string, author importer.AuthorInfo, now time.Time) ([]importer.NormalizedMessage, int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var rows []map[string]any
	if err := dec.Decode(&rows); err != nil {
		return nil, 0, err
	}
	out := make([]importer.NormalizedMessage, 0, len(rows))
	expiredCount := 0
	for idx, row := range rows {
		id := extractCaseInsensitiveString(row, "id")
		if strings.TrimSpace(id) == "" {
			id = synthMsgID("dpkg", channelID, idx)
		}
		tsRaw := extractCaseInsensitiveString(row, "timestamp")
		contents := extractCaseInsensitiveString(row, "contents")
		attURLs := extractCaseInsensitiveAttachments(row, "attachments")
		msg, exp := buildDataPkgMessage(id, tsRaw, contents, attURLs, guildID, channelID, chName, author, now)
		expiredCount += exp
		out = append(out, msg)
	}
	return out, expiredCount, nil
}

func parseDataPkgMessagesCSV(data []byte, guildID, channelID, chName string, author importer.AuthorInfo, now time.Time) ([]importer.NormalizedMessage, int, error) {
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, 0, err
	}
	if len(records) == 0 {
		return nil, 0, nil
	}
	idxID, idxTS, idxContent, idxAtt := 0, 1, 2, 3
	startRow := 0
	if len(records[0]) >= 3 && strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(records[0][0], "\xef\xbb\xbf")), "id") {
		startRow = 1
		for i, col := range records[0] {
			switch strings.ToLower(strings.TrimSpace(strings.TrimPrefix(col, "\xef\xbb\xbf"))) {
			case "id":
				idxID = i
			case "timestamp":
				idxTS = i
			case "contents":
				idxContent = i
			case "attachments":
				idxAtt = i
			}
		}
	}

	out := make([]importer.NormalizedMessage, 0, len(records)-startRow)
	expiredCount := 0
	for rowIdx, rec := range records[startRow:] {
		get := func(idx int) string {
			if idx >= 0 && idx < len(rec) {
				return rec[idx]
			}
			return ""
		}
		id := strings.TrimSpace(get(idxID))
		if id == "" {
			id = synthMsgID("dpkg-csv", channelID, rowIdx)
		}
		tsRaw := strings.TrimSpace(get(idxTS))
		contents := stripExcelQuoteEscape(get(idxContent))
		attField := strings.TrimSpace(get(idxAtt))
		var attURLs []string
		if attField != "" {
			attURLs = strings.Fields(attField)
		}
		msg, exp := buildDataPkgMessage(id, tsRaw, contents, attURLs, guildID, channelID, chName, author, now)
		expiredCount += exp
		out = append(out, msg)
	}
	return out, expiredCount, nil
}

// stripExcelQuoteEscape removes Discord Data Package CSV's leading single-quote formula escape.
func stripExcelQuoteEscape(s string) string {
	if len(s) >= 2 && s[0] == '\'' {
		switch s[1] {
		case '=', '+', '-', '@', '\t', '\r':
			return s[1:]
		}
	}
	return s
}

func buildDataPkgMessage(id, tsRaw, rawContent string, attURLs []string, guildID, channelID, chName string, author importer.AuthorInfo, now time.Time) (importer.NormalizedMessage, int) {
	ts := parseDiscordTimestamp(tsRaw)
	var low22 uint32
	if sf, err := ParseSnowflake(id); err == nil {
		low22 = SnowflakeLow22(sf)
		if ts.IsZero() {
			ts = SnowflakeTime(sf)
		}
	}
	content := importer.NormalizeDiscordMarkdown(rawContent, importer.ResolveMaps{
		Channels: map[string]string{channelID: chName},
	})
	links, domains := importer.ExtractLinks(content, nil)

	atts := make([]importer.NormalizedAttachment, 0, len(attURLs))
	expiredCount := 0
	for i, rawURL := range attURLs {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" {
			continue
		}
		expAt, expired := ParseCDNExpiry(rawURL, now)
		status := importer.MediaStatusCDNLive
		if expired {
			status = importer.MediaStatusCDNExpired
			expiredCount++
		}
		atts = append(atts, importer.NormalizedAttachment{
			Ref:         fmt.Sprintf("%s:%d", id, i),
			ID:          strconv.Itoa(i),
			Filename:    filenameFromURL(rawURL, i),
			URL:         rawURL,
			BaseURL:     StripCDNQuery(rawURL),
			ExpiresAt:   expAt,
			MediaStatus: status,
		})
	}
	jumpGuild := firstNonEmpty(guildID, "@me")
	return importer.NormalizedMessage{
		ID:             id,
		Provider:       "discord",
		GuildID:        guildID,
		ChannelID:      channelID,
		ChannelName:    chName,
		Author:         author,
		Content:        content,
		RawContent:     rawContent,
		Timestamp:      ts,
		SnowflakeLow22: low22,
		JumpURL:        fmt.Sprintf("https://discord.com/channels/%s/%s/%s", jumpGuild, channelID, id),
		Links:          links,
		Domains:        domains,
		Attachments:    atts,
	}, expiredCount
}

func extractCaseInsensitiveString(m map[string]any, key string) string {
	for k, v := range m {
		if strings.EqualFold(k, key) {
			switch x := v.(type) {
			case string:
				return x
			case json.Number:
				return x.String()
			}
		}
	}
	return ""
}

func extractCaseInsensitiveAttachments(m map[string]any, key string) []string {
	for k, v := range m {
		if !strings.EqualFold(k, key) || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			return strings.Fields(x)
		case []any:
			var out []string
			for _, item := range x {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
			return out
		}
	}
	return nil
}

func filenameFromURL(rawURL string, idx int) string {
	u, err := url.Parse(rawURL)
	if err == nil {
		base := path.Base(u.Path)
		if base != "" && base != "/" && base != "." {
			if dec, err := url.PathUnescape(base); err == nil && dec != "" {
				return dec
			}
			return base
		}
	}
	return fmt.Sprintf("attachment_%d", idx+1)
}

// --- Format 4: second-skin JSON (full-list, full-map, list, map) ---

func parseSecondSkinJSONBytes(data []byte, filePath string, now time.Time) (*parsedArchive, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("parse second-skin JSON: %w", err)
	}

	pa := &parsedArchive{
		Format:     FormatSecondSkin,
		Label:      strings.TrimSuffix(filepath.Base(filePath), filepath.Ext(filePath)),
		SourcePath: filePath,
		Categories: make(map[string][]importer.CategoryInfo),
		Threads:    make(map[string]importer.ThreadInfo),
	}

	type rawEntry struct {
		key     string
		val     any
		fromMap bool
	}
	var entries []rawEntry
	switch v := root.(type) {
	case []any:
		for i, item := range v {
			entries = append(entries, rawEntry{key: strconv.Itoa(i), val: item, fromMap: false})
		}
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			entries = append(entries, rawEntry{key: k, val: v[k], fromMap: true})
		}
	default:
		return nil, errors.New("unsupported second-skin JSON root")
	}

	lostEmbedCount := 0
	chSeen := make(map[string]*importer.ChannelInfo)
	guildSeen := make(map[string]bool)

	for idx, entry := range entries {
		var obj map[string]any
		switch x := entry.val.(type) {
		case map[string]any:
			obj = x
		case string:
			obj = map[string]any{"content": x}
		default:
			continue
		}

		msgID := ""
		if rawID, ok := obj["message_id"]; ok && rawID != nil {
			if s, err := ParseSnowflakeAny(rawID); err == nil {
				msgID = s
			}
		}
		if msgID == "" {
			if rawID, ok := obj["id"]; ok && rawID != nil {
				if s, err := ParseSnowflakeAny(rawID); err == nil {
					msgID = s
				}
			}
		}
		if msgID == "" && entry.fromMap {
			if _, err := ParseSnowflake(entry.key); err == nil {
				msgID = entry.key
			}
		}

		rawJumpURL := stringField(obj, "jump_url")
		jumpURL := sanitizeHTTPURL(rawJumpURL)
		guildID := snowflakeField(obj, "guild_id")
		channelID := snowflakeField(obj, "channel_id")
		if m := reJumpURL.FindStringSubmatch(jumpURL); len(m) == 4 {
			if m[1] != "@me" && guildID == "" {
				guildID = m[1]
			}
			if channelID == "" {
				channelID = m[2]
			}
			if msgID == "" {
				msgID = m[3]
			}
		}
		if msgID == "" {
			msgID = synthMsgID("ss", filepath.Base(filePath)+"|"+channelID, idx)
		}
		if channelID == "" {
			channelID = "second-skin-channel"
		}

		author := parseSecondSkinAuthor(obj)
		rawContent := stringField(obj, "content")
		if rawContent == "" {
			rawContent = stringField(obj, "clean_content")
		}
		content := importer.NormalizeDiscordMarkdown(rawContent, importer.ResolveMaps{})

		ts := parseDiscordTimestamp(firstNonEmpty(stringField(obj, "timestamp"), stringField(obj, "created_at")))
		var low22 uint32
		if sf, err := ParseSnowflake(msgID); err == nil {
			low22 = SnowflakeLow22(sf)
			if ts.IsZero() {
				ts = SnowflakeTime(sf)
			}
		}

		var atts []importer.NormalizedAttachment
		if rawAtts, ok := obj["attachments"].([]any); ok {
			for i, item := range rawAtts {
				uStr := ""
				switch a := item.(type) {
				case string:
					uStr = strings.TrimSpace(a)
				case map[string]any:
					uStr = strings.TrimSpace(stringField(a, "url"))
				}
				if uStr == "" {
					continue
				}
				expAt, expired := ParseCDNExpiry(uStr, now)
				status := importer.MediaStatusCDNLive
				if expired {
					status = importer.MediaStatusCDNExpired
					pa.ExpiredAttCount++
				}
				atts = append(atts, importer.NormalizedAttachment{
					Ref:         fmt.Sprintf("%s:%d", msgID, i),
					ID:          strconv.Itoa(i),
					Filename:    filenameFromURL(uStr, i),
					URL:         uStr,
					BaseURL:     StripCDNQuery(uStr),
					ExpiresAt:   expAt,
					MediaStatus: status,
				})
			}
		}

		var embeds []importer.NormalizedEmbed
		if rawEmbeds, ok := obj["embeds"].([]any); ok {
			for _, item := range rawEmbeds {
				switch e := item.(type) {
				case string:
					if reSecondSkinEmbed.MatchString(strings.TrimSpace(e)) {
						lostEmbedCount++
					}
				case map[string]any:
					u := sanitizeHTTPURL(stringField(e, "url"))
					embeds = append(embeds, importer.NormalizedEmbed{
						Type:        stringField(e, "type"),
						URL:         u,
						Title:       stringField(e, "title"),
						Description: stringField(e, "description"),
						Domain:      importer.ExtractDomain(u),
					})
				}
			}
		}

		var replyTo *importer.NormalizedReplyRef
		if refRaw, ok := obj["reference"]; ok && refRaw != nil {
			switch r := refRaw.(type) {
			case string:
				if m := reMessageRefMsgID.FindStringSubmatch(r); len(m) == 2 {
					replyTo = &importer.NormalizedReplyRef{MessageID: m[1]}
					if cm := reMessageRefChanID.FindStringSubmatch(r); len(cm) == 2 {
						replyTo.ChannelID = cm[1]
					}
					if gm := reMessageRefGuild.FindStringSubmatch(r); len(gm) == 2 {
						replyTo.GuildID = gm[1]
					}
				}
			case map[string]any:
				if rmid := snowflakeField(r, "message_id"); rmid != "" {
					replyTo = &importer.NormalizedReplyRef{
						MessageID: rmid,
						ChannelID: snowflakeField(r, "channel_id"),
						GuildID:   snowflakeField(r, "guild_id"),
					}
				}
			}
		}

		pinned, _ := obj["pinned"].(bool)
		links, domains := importer.ExtractLinks(content, embeds)

		chName := firstNonEmpty(stringField(obj, "channel"), stringField(obj, "channel_name"), channelID)
		pa.Messages = append(pa.Messages, importer.NormalizedMessage{
			ID:             msgID,
			Provider:       "discord",
			GuildID:        guildID,
			ChannelID:      channelID,
			ChannelName:    chName,
			Author:         author,
			Content:        content,
			RawContent:     rawContent,
			Timestamp:      ts,
			Pinned:         pinned,
			SnowflakeLow22: low22,
			JumpURL:        jumpURL,
			Links:          links,
			Domains:        domains,
			Attachments:    atts,
			Embeds:         embeds,
			ReplyTo:        replyTo,
		})

		if ch, ok := chSeen[channelID]; ok {
			ch.MessageCount++
		} else {
			chSeen[channelID] = &importer.ChannelInfo{
				ID:           channelID,
				GuildID:      guildID,
				Name:         chName,
				MessageCount: 1,
			}
		}
		if guildID != "" && !guildSeen[guildID] {
			guildSeen[guildID] = true
			pa.Guilds = append(pa.Guilds, importer.GuildSummary{
				ID:   guildID,
				Name: firstNonEmpty(stringField(obj, "guild"), stringField(obj, "guild_name"), "Discord Server "+guildID),
			})
		}
	}

	for _, ch := range chSeen {
		if ch.GuildID == "" {
			pa.DMs = append(pa.DMs, importer.DMChannelSummary{
				ID:   ch.ID,
				Name: ch.Name,
				Type: 1,
			})
		} else {
			pa.Channels = append(pa.Channels, *ch)
		}
	}

	if lostEmbedCount > 0 {
		pa.Warnings = append(pa.Warnings, fmt.Sprintf("second-skin export lost %d rich embed object(s) (serialized as Python object repr strings).", lostEmbedCount))
	}
	if pa.ExpiredAttCount > 0 {
		pa.Warnings = append(pa.Warnings, fmt.Sprintf("%d attachment CDN URL(s) are expired; attach a Bot token to refresh server attachments.", pa.ExpiredAttCount))
	}

	finalizeParsedArchive(pa)
	return pa, nil
}

func parseSecondSkinAuthor(obj map[string]any) importer.AuthorInfo {
	authorID := snowflakeField(obj, "author_id")
	switch a := obj["author"].(type) {
	case string:
		return importer.AuthorInfo{
			ID:          firstNonEmpty(authorID, a),
			Username:    a,
			DisplayName: a,
		}
	case map[string]any:
		id := firstNonEmpty(snowflakeField(a, "id"), authorID)
		name := firstNonEmpty(stringField(a, "name"), stringField(a, "username"))
		disp := firstNonEmpty(stringField(a, "display_name"), stringField(a, "global_name"), name)
		bot, _ := a["bot"].(bool)
		return importer.AuthorInfo{
			ID:          firstNonEmpty(id, name),
			Username:    name,
			GlobalName:  stringField(a, "global_name"),
			DisplayName: disp,
			Bot:         bot,
		}
	default:
		return importer.AuthorInfo{ID: firstNonEmpty(authorID, "unknown"), Username: firstNonEmpty(authorID, "unknown")}
	}
}

func stringField(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func snowflakeField(m map[string]any, key string) string {
	if v, ok := m[key]; ok && v != nil {
		if s, err := ParseSnowflakeAny(v); err == nil {
			return s
		}
	}
	return ""
}

func mergeParsedArchives(dst, src *parsedArchive) {
	dst.HasLocalMedia = dst.HasLocalMedia || src.HasLocalMedia
	dst.ExpiredAttCount += src.ExpiredAttCount
	for _, w := range src.Warnings {
		dst.addWarning(w)
	}
	dst.suppressedWarnings += src.suppressedWarnings
	dst.Messages = append(dst.Messages, src.Messages...)
	for gid, cats := range src.Categories {
		for _, c := range cats {
			exists := false
			for _, ex := range dst.Categories[gid] {
				if ex.ID == c.ID {
					exists = true
					break
				}
			}
			if !exists {
				dst.Categories[gid] = append(dst.Categories[gid], c)
			}
		}
	}
	for _, g := range src.Guilds {
		exists := false
		for _, ex := range dst.Guilds {
			if ex.ID == g.ID {
				exists = true
				break
			}
		}
		if !exists {
			dst.Guilds = append(dst.Guilds, g)
		}
	}
	for _, ch := range src.Channels {
		exists := false
		for i, ex := range dst.Channels {
			if ex.ID == ch.ID {
				dst.Channels[i].MessageCount += ch.MessageCount
				exists = true
				break
			}
		}
		if !exists {
			dst.Channels = append(dst.Channels, ch)
		}
	}
	for _, dm := range src.DMs {
		exists := false
		for _, ex := range dst.DMs {
			if ex.ID == dm.ID {
				exists = true
				break
			}
		}
		if !exists {
			dst.DMs = append(dst.DMs, dm)
		}
	}
	for tid, ti := range src.Threads {
		dst.Threads[tid] = ti
	}
}

func finalizeParsedArchive(pa *parsedArchive) {
	// Deduplicate messages by (channel_id, id) preserving newest-first order.
	seenMsg := make(map[string]struct{}, len(pa.Messages))
	dedup := make([]importer.NormalizedMessage, 0, len(pa.Messages))
	authorMap := make(map[string]importer.AuthorInfo)
	for _, m := range pa.Messages {
		key := m.ChannelID + ":" + m.ID
		if _, ok := seenMsg[key]; ok {
			continue
		}
		seenMsg[key] = struct{}{}
		dedup = append(dedup, m)
		if m.Author.ID != "" {
			if _, ok := authorMap[m.Author.ID]; !ok {
				authorMap[m.Author.ID] = m.Author
			}
		}
	}
	sort.Slice(dedup, func(i, j int) bool {
		if !dedup[i].Timestamp.Equal(dedup[j].Timestamp) {
			return dedup[i].Timestamp.After(dedup[j].Timestamp)
		}
		return CompareSnowflakes(dedup[i].ID, dedup[j].ID) > 0
	})
	pa.Messages = dedup

	pa.Authors = make([]importer.AuthorInfo, 0, len(authorMap))
	for _, a := range authorMap {
		pa.Authors = append(pa.Authors, a)
	}
	sort.Slice(pa.Authors, func(i, j int) bool {
		return strings.ToLower(pa.Authors[i].BestName()) < strings.ToLower(pa.Authors[j].BestName())
	})
	sort.Slice(pa.Channels, func(i, j int) bool { return pa.Channels[i].ID < pa.Channels[j].ID })
	sort.Slice(pa.DMs, func(i, j int) bool { return pa.DMs[i].ID < pa.DMs[j].ID })
	sort.Slice(pa.Guilds, func(i, j int) bool { return pa.Guilds[i].ID < pa.Guilds[j].ID })

	// Deduplicate and bound warnings preserving order.
	var uniqWarn []string
	seenWarn := make(map[string]struct{}, len(pa.Warnings))
	extraSuppressed := pa.suppressedWarnings
	for _, w := range pa.Warnings {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		if _, dup := seenWarn[w]; dup {
			continue
		}
		seenWarn[w] = struct{}{}
		if len(uniqWarn) < maxArchiveWarnings {
			uniqWarn = append(uniqWarn, w)
		} else {
			extraSuppressed++
		}
	}
	if extraSuppressed > 0 {
		uniqWarn = append(uniqWarn, fmt.Sprintf("... and %d additional archive warning(s) omitted", extraSuppressed))
	}
	pa.Warnings = uniqWarn
	pa.suppressedWarnings = 0
}
