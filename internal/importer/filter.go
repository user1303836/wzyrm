package importer

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

func ParseFilterTime(raw string, endOfDay bool) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		t = t.UTC()
		if endOfDay {
			return t.Add(24*time.Hour - time.Nanosecond), nil
		}
		return t, nil
	}
	return time.Time{}, fmt.Errorf("invalid timestamp %q", raw)
}

func (f FilterSpec) IsEmpty() bool {
	return strings.TrimSpace(f.AfterTS) == "" &&
		strings.TrimSpace(f.BeforeTS) == "" &&
		len(f.Has) == 0 &&
		f.Pinned == nil &&
		len(f.AuthorIDs) == 0 &&
		len(f.MentionIDs) == 0 &&
		!f.ExcludeBots &&
		strings.TrimSpace(f.Keyword) == "" &&
		len(f.Domains) == 0
}

// HasSearchFilters reports whether any non-date content/metadata filter is active.
func (f FilterSpec) HasSearchFilters() bool {
	return len(f.Has) > 0 ||
		f.Pinned != nil ||
		len(f.AuthorIDs) > 0 ||
		len(f.MentionIDs) > 0 ||
		f.ExcludeBots ||
		strings.TrimSpace(f.Keyword) != "" ||
		len(f.Domains) > 0
}

func (f FilterSpec) Matches(msg NormalizedMessage) bool {
	cf, err := CompileFilter(f)
	if err != nil {
		return false
	}
	return cf.Matches(msg)
}

type CompiledFilter struct {
	hasAfter    bool
	after       time.Time
	hasBefore   bool
	before      time.Time
	hasKinds    []string
	hasAll      bool
	pinned      *bool
	authors     map[string]struct{}
	mentions    map[string]struct{}
	excludeBots bool
	terms       []string
	domains     []string
}

func CompileFilter(f FilterSpec) (*CompiledFilter, error) {
	cf := &CompiledFilter{
		hasAll:      strings.EqualFold(strings.TrimSpace(f.HasMatch), HasMatchAll),
		pinned:      f.Pinned,
		excludeBots: f.ExcludeBots,
	}
	if strings.TrimSpace(f.AfterTS) != "" {
		t, err := ParseFilterTime(f.AfterTS, false)
		if err != nil {
			return nil, fmt.Errorf("after_ts: %w", err)
		}
		cf.hasAfter = true
		cf.after = t
	}
	if strings.TrimSpace(f.BeforeTS) != "" {
		t, err := ParseFilterTime(f.BeforeTS, true)
		if err != nil {
			return nil, fmt.Errorf("before_ts: %w", err)
		}
		cf.hasBefore = true
		cf.before = t
	}
	if cf.hasAfter && cf.hasBefore && cf.after.After(cf.before) {
		return nil, fmt.Errorf("invalid date range: after_ts (%s) is after before_ts (%s)", f.AfterTS, f.BeforeTS)
	}
	for _, h := range f.Has {
		k := normalizeHasToken(h)
		if k != "" && !slices.Contains(cf.hasKinds, k) {
			cf.hasKinds = append(cf.hasKinds, k)
		}
	}
	if len(f.AuthorIDs) > 0 {
		cf.authors = make(map[string]struct{}, len(f.AuthorIDs))
		for _, id := range f.AuthorIDs {
			if id = strings.TrimSpace(id); id != "" {
				cf.authors[id] = struct{}{}
			}
		}
	}
	if len(f.MentionIDs) > 0 {
		cf.mentions = make(map[string]struct{}, len(f.MentionIDs))
		for _, id := range f.MentionIDs {
			if id = strings.TrimSpace(id); id != "" {
				cf.mentions[id] = struct{}{}
			}
		}
	}
	cf.terms = parseKeywordTerms(f.Keyword)
	for _, d := range f.Domains {
		if nd := NormalizeDomain(d); nd != "" && !slices.Contains(cf.domains, nd) {
			cf.domains = append(cf.domains, nd)
		}
	}
	return cf, nil
}

func (cf *CompiledFilter) Matches(msg NormalizedMessage) bool {
	if cf == nil {
		return true
	}
	ts := msg.Timestamp.UTC()
	if cf.hasAfter && ts.Before(cf.after) {
		return false
	}
	if cf.hasBefore && ts.After(cf.before) {
		return false
	}
	if cf.pinned != nil && msg.Pinned != *cf.pinned {
		return false
	}
	if cf.excludeBots && (msg.Author.Bot || msg.Author.Webhook) {
		return false
	}
	if len(cf.authors) > 0 {
		if _, ok := cf.authors[msg.Author.ID]; !ok {
			return false
		}
	}
	if len(cf.mentions) > 0 {
		matched := false
		for _, mid := range msg.MentionIDs {
			if _, ok := cf.mentions[mid]; ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if len(cf.hasKinds) > 0 {
		if cf.hasAll {
			for _, kind := range cf.hasKinds {
				if !messageHasKind(msg, kind) {
					return false
				}
			}
		} else {
			matched := false
			for _, kind := range cf.hasKinds {
				if messageHasKind(msg, kind) {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
	}
	if len(cf.domains) > 0 {
		if !messageMatchesAnyDomain(msg, cf.domains) {
			return false
		}
	}
	if len(cf.terms) > 0 {
		haystack := messageSearchableText(msg)
		for _, term := range cf.terms {
			if !strings.Contains(haystack, term) {
				return false
			}
		}
	}
	return true
}

func (s SelectionSpec) NormalizedMode() string {
	if strings.EqualFold(strings.TrimSpace(s.Mode), SelectionModeInclude) {
		return SelectionModeInclude
	}
	return SelectionModeExclude
}

type CompiledSelection struct {
	mode            string
	ids             map[string]struct{}
	excludedAuthors map[string]struct{}
	excludedDomains []string
}

func CompileSelection(s SelectionSpec) *CompiledSelection {
	cs := &CompiledSelection{
		mode: s.NormalizedMode(),
	}
	if len(s.IDs) > 0 {
		cs.ids = make(map[string]struct{}, len(s.IDs))
		for _, id := range s.IDs {
			if id != "" {
				cs.ids[id] = struct{}{}
			}
		}
	}
	if len(s.ExcludedAuthorIDs) > 0 {
		cs.excludedAuthors = make(map[string]struct{}, len(s.ExcludedAuthorIDs))
		for _, id := range s.ExcludedAuthorIDs {
			if id != "" {
				cs.excludedAuthors[id] = struct{}{}
			}
		}
	}
	if len(s.ExcludedDomains) > 0 {
		cs.excludedDomains = make([]string, 0, len(s.ExcludedDomains))
		for _, d := range s.ExcludedDomains {
			if nd := NormalizeDomain(d); nd != "" && !slices.Contains(cs.excludedDomains, nd) {
				cs.excludedDomains = append(cs.excludedDomains, nd)
			}
		}
	}
	return cs
}

func (cs *CompiledSelection) Matches(msg NormalizedMessage) bool {
	if cs == nil {
		return true
	}
	if len(cs.excludedAuthors) > 0 {
		if _, excluded := cs.excludedAuthors[msg.Author.ID]; excluded {
			return false
		}
	}
	if len(cs.excludedDomains) > 0 && messageMatchesAnyDomain(msg, cs.excludedDomains) {
		return false
	}
	_, inIDs := cs.ids[msg.ID]
	if cs.mode == SelectionModeInclude {
		return inIDs
	}
	return !inIDs
}

func (s SelectionSpec) Matches(msg NormalizedMessage) bool {
	return CompileSelection(s).Matches(msg)
}

func normalizeHasToken(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "link", "links", "url":
		return "link"
	case "image", "images":
		return "image"
	case "video", "videos":
		return "video"
	case "audio", "sound":
		return "audio"
	case "file", "files", "attachment":
		return "file"
	case "embed", "embeds":
		return "embed"
	case "sticker", "stickers":
		return "sticker"
	default:
		return ""
	}
}

func ClassifyAttachmentKind(filename, contentType string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	switch {
	case strings.HasPrefix(ct, "image/"):
		return "image"
	case strings.HasPrefix(ct, "video/"):
		return "video"
	case strings.HasPrefix(ct, "audio/"):
		return "audio"
	}
	ext := strings.ToLower(path.Ext(strings.ReplaceAll(filename, "\\", "/")))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".avif", ".heic", ".heif", ".svg", ".tif", ".tiff", ".ico":
		return "image"
	case ".mp4", ".mov", ".webm", ".mkv", ".avi", ".m4v", ".wmv", ".flv", ".ogv":
		return "video"
	case ".mp3", ".wav", ".flac", ".ogg", ".oga", ".m4a", ".aac", ".opus", ".aif", ".aiff", ".wma", ".mid", ".midi":
		return "audio"
	default:
		return "file"
	}
}

func messageHasKind(msg NormalizedMessage, kind string) bool {
	switch kind {
	case "link":
		if len(msg.Links) > 0 {
			return true
		}
		for _, e := range msg.Embeds {
			if strings.TrimSpace(e.URL) != "" {
				return true
			}
		}
		links, _ := ExtractLinks(msg.Content, msg.Embeds)
		return len(links) > 0
	case "image":
		for _, a := range msg.Attachments {
			if ClassifyAttachmentKind(a.Filename, a.ContentType) == "image" {
				return true
			}
		}
		for _, e := range msg.Embeds {
			et := strings.ToLower(e.Type)
			if et == "image" || et == "gifv" || strings.TrimSpace(e.ImageURL) != "" {
				return true
			}
		}
		return false
	case "video":
		for _, a := range msg.Attachments {
			if ClassifyAttachmentKind(a.Filename, a.ContentType) == "video" {
				return true
			}
		}
		for _, e := range msg.Embeds {
			if strings.EqualFold(e.Type, "video") || strings.TrimSpace(e.VideoURL) != "" {
				return true
			}
		}
		return false
	case "audio":
		for _, a := range msg.Attachments {
			if ClassifyAttachmentKind(a.Filename, a.ContentType) == "audio" {
				return true
			}
		}
		return false
	case "file":
		return len(msg.Attachments) > 0
	case "embed":
		return len(msg.Embeds) > 0
	case "sticker":
		return len(msg.Stickers) > 0
	default:
		return false
	}
}

func messageDomains(msg NormalizedMessage) []string {
	var out []string
	add := func(raw string) {
		if nd := NormalizeDomain(raw); nd != "" && !slices.Contains(out, nd) {
			out = append(out, nd)
		}
	}
	for _, d := range msg.Domains {
		add(d)
	}
	for _, l := range msg.Links {
		add(ExtractDomain(l))
	}
	for _, e := range msg.Embeds {
		if e.Domain != "" {
			add(e.Domain)
		}
		if e.URL != "" {
			add(ExtractDomain(e.URL))
		}
	}
	if len(out) == 0 && (msg.Content != "" || msg.RawContent != "") {
		_, extracted := ExtractLinks(msg.Content, msg.Embeds)
		for _, d := range extracted {
			add(d)
		}
	}
	return out
}

func DomainMatches(msgHost, filterDomain string) bool {
	mh := NormalizeDomain(msgHost)
	fd := NormalizeDomain(filterDomain)
	if mh == "" || fd == "" {
		return false
	}
	return mh == fd || strings.HasSuffix(mh, "."+fd)
}

func messageMatchesAnyDomain(msg NormalizedMessage, filterDomains []string) bool {
	msgDoms := messageDomains(msg)
	for _, md := range msgDoms {
		for _, fd := range filterDomains {
			if DomainMatches(md, fd) {
				return true
			}
		}
	}
	return false
}

func parseKeywordTerms(keyword string) []string {
	s := strings.TrimSpace(keyword)
	if s == "" {
		return nil
	}
	var terms []string
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] == '"' {
			i++
			start := i
			for i < len(s) && s[i] != '"' {
				i++
			}
			phrase := strings.ToLower(strings.TrimSpace(s[start:i]))
			if i < len(s) && s[i] == '"' {
				i++
			}
			if phrase != "" {
				terms = append(terms, phrase)
			}
			continue
		}
		start := i
		for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' && s[i] != '\r' && s[i] != '"' {
			i++
		}
		word := strings.ToLower(strings.TrimSpace(s[start:i]))
		if word != "" {
			terms = append(terms, word)
		}
	}
	return terms
}

func messageSearchableText(msg NormalizedMessage) string {
	var b strings.Builder
	write := func(s string) {
		if s == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.ToLower(s))
	}
	write(msg.Content)
	if msg.RawContent != "" && msg.RawContent != msg.Content {
		write(msg.RawContent)
	}
	for _, a := range msg.Attachments {
		write(a.Filename)
		write(a.Description)
	}
	for _, e := range msg.Embeds {
		write(e.Title)
		write(e.Description)
		write(e.AuthorName)
		write(e.Footer)
		write(e.URL)
		for _, f := range e.Fields {
			write(f.Name)
			write(f.Value)
		}
	}
	if msg.Poll != nil {
		write(msg.Poll.Question)
		for _, ans := range msg.Poll.Answers {
			write(ans.Text)
		}
	}
	for _, s := range msg.Stickers {
		write(s.Name)
	}
	return b.String()
}
