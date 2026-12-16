package themes

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const MaxCSSBytes = 512 * 1024

var (
	ErrInvalidSlug = errors.New("invalid theme slug")
	ErrTooLarge    = errors.New("theme CSS exceeds 512 KB limit")
	ErrEmptyCSS    = errors.New("theme CSS cannot be empty")
	ErrNotFound    = errors.New("theme not found")

	slugRegex   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	hexColorRe  = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)
	nonSlugRe   = regexp.MustCompile(`[^a-z0-9-]+`)
	multiDashRe = regexp.MustCompile(`-{2,}`)
)

type HeaderMeta struct {
	Name        string
	Author      string
	Appearance  string
	Description string
	Swatches    []string
}

type Store struct {
	Dir string
}

func NewStore(dir string) *Store {
	return &Store{Dir: dir}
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

func ParseHeader(css string) HeaderMeta {
	meta := HeaderMeta{Appearance: "light"}

	head := css
	if len(head) > 4096 {
		head = head[:4096]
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

func (s *Store) List() ([]model.CustomTheme, error) {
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
		fp := filepath.Join(s.Dir, e.Name())
		info, err := e.Info()
		if err != nil || info.Size() > MaxCSSBytes {
			continue
		}
		raw, err := os.ReadFile(fp)
		if err != nil {
			continue
		}
		out = append(out, buildThemeMeta(slug, string(raw), info.Size(), info.ModTime().UTC()))
	}

	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (s *Store) ReadCSS(id string) ([]byte, error) {
	if !ValidSlug(id) {
		return nil, ErrInvalidSlug
	}
	fp := filepath.Join(s.Dir, id+".css")
	raw, err := os.ReadFile(fp)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return raw, nil
}

func (s *Store) Save(requestedID, css string) (*model.CustomTheme, error) {
	if len(css) > MaxCSSBytes {
		return nil, ErrTooLarge
	}
	if strings.TrimSpace(css) == "" {
		return nil, ErrEmptyCSS
	}

	meta := ParseHeader(css)
	slug := ""
	if strings.TrimSpace(requestedID) != "" {
		if strings.ContainsAny(requestedID, `/\`) || strings.Contains(requestedID, "..") {
			return nil, ErrInvalidSlug
		}
		if ValidSlug(requestedID) {
			slug = requestedID
		} else {
			slug = SanitizeSlug(requestedID)
		}
		if !ValidSlug(slug) {
			return nil, ErrInvalidSlug
		}
	} else if meta.Name != "" {
		slug = SanitizeSlug(meta.Name)
	}
	if !ValidSlug(slug) {
		return nil, fmt.Errorf("%w: provide an id or @wzyrm-theme name", ErrInvalidSlug)
	}

	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return nil, err
	}
	fp := filepath.Join(s.Dir, slug+".css")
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
	th := buildThemeMeta(slug, css, info.Size(), info.ModTime().UTC())
	return &th, nil
}

func (s *Store) Delete(id string) error {
	if !ValidSlug(id) {
		return ErrInvalidSlug
	}
	fp := filepath.Join(s.Dir, id+".css")
	if err := os.Remove(fp); err != nil {
		if os.IsNotExist(err) {
			return ErrNotFound
		}
		return err
	}
	return nil
}

func buildThemeMeta(slug, css string, size int64, modTime time.Time) model.CustomTheme {
	meta := ParseHeader(css)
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
		SizeBytes:   size,
		UpdatedAt:   modTime.UTC(),
	}
}
