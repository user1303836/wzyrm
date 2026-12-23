package themes

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	MaxCSSBytes    = 512 * 1024
	HeaderMaxBytes = 4096
)

var (
	ErrInvalidSlug   = errors.New("invalid theme slug")
	ErrTooLarge      = errors.New("theme CSS exceeds 512 KB limit")
	ErrEmptyCSS      = errors.New("theme CSS cannot be empty")
	ErrInvalidUTF8   = errors.New("theme CSS must be valid UTF-8")
	ErrUnsafeFile    = errors.New("theme entry must be a regular file")
	ErrNotFound      = errors.New("theme not found")
	ErrThemeConflict = errors.New("theme conflict")

	slugRegex   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	hexColorRe  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	nonSlugRe   = regexp.MustCompile(`[^a-z0-9-]+`)
	multiDashRe = regexp.MustCompile(`-{2,}`)
)

type ConflictError struct {
	Reason   string
	Existing *model.CustomTheme
}

func (e *ConflictError) Error() string {
	if e != nil && e.Reason == "revision_mismatch" {
		return "theme revision mismatch"
	}
	return "theme already exists"
}

func (e *ConflictError) Unwrap() error {
	return ErrThemeConflict
}

type SaveOptions struct {
	Replace    *bool
	IfRevision string
}

type HeaderMeta struct {
	Name        string   `json:"name,omitempty"`
	Author      string   `json:"author,omitempty"`
	Appearance  string   `json:"appearance"`
	Description string   `json:"description,omitempty"`
	Swatches    []string `json:"swatches,omitempty"`
}

type Store struct {
	Dir string
	mu  sync.RWMutex
}

func NewStore(dir string) *Store {
	return &Store{Dir: dir}
}

func ContentRevision(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8])
}

func ValidSlug(slug string) bool {
	return slugRegex.MatchString(slug)
}

func SanitizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, ".css")
	s = strings.ReplaceAll(s, "_", "-")
	s = strings.ReplaceAll(s, " ", "-")
	s = nonSlugRe.ReplaceAllString(s, "-")
	s = multiDashRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 48 {
		s = strings.TrimRight(s[:48], "-")
	}
	if !ValidSlug(s) {
		return ""
	}
	return s
}

func ResolveSlug(requestedID, headerName string) (string, error) {
	trimmed := strings.TrimSpace(requestedID)
	if trimmed != "" {
		if strings.ContainsAny(requestedID, `/\`) || strings.Contains(requestedID, "..") {
			return "", ErrInvalidSlug
		}
		if ValidSlug(trimmed) {
			return trimmed, nil
		}
		slug := SanitizeSlug(trimmed)
		if !ValidSlug(slug) {
			return "", ErrInvalidSlug
		}
		return slug, nil
	}
	if strings.TrimSpace(headerName) != "" {
		slug := SanitizeSlug(headerName)
		if ValidSlug(slug) {
			return slug, nil
		}
	}
	return "", fmt.Errorf("%w: provide an id or @wzyrm-theme name", ErrInvalidSlug)
}

func ParseHeader(css string) HeaderMeta {
	meta := HeaderMeta{Appearance: "light"}

	head := css
	if len(head) > HeaderMaxBytes {
		head = head[:HeaderMaxBytes]
	}

	idx := 0
	for {
		start := strings.Index(head[idx:], "/*")
		if start < 0 {
			return meta
		}
		start += idx
		end := strings.Index(head[start+2:], "*/")
		if end < 0 {
			return meta
		}
		block := head[start+2 : start+2+end]
		idx = start + 2 + end + 2
		if !strings.Contains(block, "@wzyrm-theme") {
			continue
		}

		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			line = strings.TrimLeft(line, "*")
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "@wzyrm-theme") {
				continue
			}
			colon := strings.IndexByte(line, ':')
			if colon <= 0 {
				continue
			}
			key := strings.ToLower(strings.TrimSpace(line[:colon]))
			val := strings.TrimSpace(line[colon+1:])
			if val == "" {
				continue
			}
			switch key {
			case "name":
				meta.Name = truncateRunes(val, 80)
			case "author":
				meta.Author = truncateRunes(val, 80)
			case "appearance":
				v := strings.ToLower(val)
				if v == "dark" || v == "light" {
					meta.Appearance = v
				}
			case "description":
				meta.Description = truncateRunes(val, 200)
			case "swatches":
				var sw []string
				for _, part := range strings.Split(val, ",") {
					c := strings.TrimSpace(part)
					if hexColorRe.MatchString(c) {
						sw = append(sw, c)
						if len(sw) == 4 {
							break
						}
					}
				}
				meta.Swatches = sw
			}
		}
		return meta
	}
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func readRegularThemeFile(dir, slug string) ([]byte, os.FileInfo, error) {
	if !ValidSlug(slug) {
		return nil, nil, ErrInvalidSlug
	}
	fp := filepath.Join(dir, slug+".css")
	linfo, err := os.Lstat(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	if !linfo.Mode().IsRegular() {
		return nil, nil, ErrUnsafeFile
	}
	if linfo.Size() > MaxCSSBytes {
		return nil, nil, ErrTooLarge
	}

	f, err := os.Open(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	defer f.Close()

	finfo, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return nil, nil, ErrUnsafeFile
	}
	if finfo.Size() > MaxCSSBytes {
		return nil, nil, ErrTooLarge
	}

	raw, err := io.ReadAll(io.LimitReader(f, MaxCSSBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(raw) > MaxCSSBytes {
		return nil, nil, ErrTooLarge
	}
	if !utf8.Valid(raw) {
		return nil, nil, ErrInvalidUTF8
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil, nil, ErrEmptyCSS
	}
	return raw, finfo, nil
}

func (s *Store) List() ([]model.CustomTheme, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]model.CustomTheme, 0)
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".css") {
			continue
		}
		slug := strings.TrimSuffix(e.Name(), ".css")
		if !ValidSlug(slug) {
			continue
		}
		raw, info, err := readRegularThemeFile(s.Dir, slug)
		if err != nil {
			continue
		}
		out = append(out, buildThemeMeta(slug, raw, info.ModTime().UTC()))
	}

	sortThemes(out)
	return out, nil
}

func (s *Store) ReadCSS(id string) ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	raw, _, err := readRegularThemeFile(s.Dir, id)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (s *Store) Read(id string) ([]byte, *model.CustomTheme, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	raw, info, err := readRegularThemeFile(s.Dir, id)
	if err != nil {
		return nil, nil, err
	}
	th := buildThemeMeta(id, raw, info.ModTime().UTC())
	return raw, &th, nil
}

func (s *Store) Save(requestedID, css string) (*model.CustomTheme, error) {
	return s.SaveWithOptions(requestedID, css, SaveOptions{})
}

func (s *Store) SaveWithOptions(requestedID, css string, opts SaveOptions) (*model.CustomTheme, error) {
	if len(css) > MaxCSSBytes {
		return nil, ErrTooLarge
	}
	if !utf8.ValidString(css) {
		return nil, ErrInvalidUTF8
	}
	if strings.TrimSpace(css) == "" {
		return nil, ErrEmptyCSS
	}

	meta := ParseHeader(css)
	slug, err := ResolveSlug(requestedID, meta.Name)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	fp := filepath.Join(s.Dir, slug+".css")
	wantRev := strings.Trim(strings.TrimSpace(opts.IfRevision), "\"")

	linfo, lerr := os.Lstat(fp)
	switch {
	case lerr == nil:
		if !linfo.Mode().IsRegular() {
			return nil, ErrUnsafeFile
		}
		var existing *model.CustomTheme
		if raw, info, rerr := readRegularThemeFile(s.Dir, slug); rerr == nil {
			th := buildThemeMeta(slug, raw, info.ModTime().UTC())
			existing = &th
		}
		if opts.Replace != nil && !*opts.Replace {
			return nil, &ConflictError{Reason: "exists", Existing: existing}
		}
		if wantRev != "" {
			if existing == nil || existing.Revision != wantRev {
				return nil, &ConflictError{Reason: "revision_mismatch", Existing: existing}
			}
		}
	case os.IsNotExist(lerr):
		if wantRev != "" {
			return nil, &ConflictError{Reason: "revision_mismatch", Existing: nil}
		}
	default:
		return nil, lerr
	}

	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(s.Dir, "."+slug+"-*.tmp")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(css); err != nil {
		tmp.Close()
		return nil, err
	}
	info, err := tmp.Stat()
	closeErr := tmp.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err := os.Rename(tmp.Name(), fp); err != nil {
		return nil, err
	}
	th := buildThemeMeta(slug, []byte(css), info.ModTime().UTC())
	return &th, nil
}

func (s *Store) Delete(id string) error {
	if !ValidSlug(id) {
		return ErrInvalidSlug
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	fp := filepath.Join(s.Dir, id+".css")
	info, err := os.Lstat(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrUnsafeFile
	}
	if err := os.Remove(fp); err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func sortThemes(list []model.CustomTheme) {
	sort.Slice(list, func(i, j int) bool {
		li, lj := strings.ToLower(list[i].Name), strings.ToLower(list[j].Name)
		if li != lj {
			return li < lj
		}
		return list[i].ID < list[j].ID
	})
}

func buildThemeMeta(slug string, raw []byte, modTime time.Time) model.CustomTheme {
	meta := ParseHeader(string(raw))
	name := meta.Name
	if name == "" {
		name = slug
	}
	return model.CustomTheme{
		ID:          slug,
		Name:        name,
		Author:      meta.Author,
		Appearance:  meta.Appearance,
		Description: meta.Description,
		Swatches:    meta.Swatches,
		CSSURL:      "/api/v1/themes/" + slug + ".css",
		Revision:    ContentRevision(raw),
		SizeBytes:   int64(len(raw)),
		UpdatedAt:   modTime.UTC(),
	}
}
