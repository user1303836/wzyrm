package db

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/model"
	"golang.org/x/text/unicode/norm"
)

type searchWord struct {
	text       string
	start, end int
}

func nextSearchWord(s string, offset int) (searchWord, bool) {
	start, end := -1, len(s)
	nonASCII := false
	for i, r := range s[offset:] {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.In(r, unicode.Co) {
			if start < 0 {
				start = offset + i
			}
		} else if !unicode.IsMark(r) && start >= 0 {
			end = offset + i
			break
		}
		nonASCII = nonASCII || r >= utf8.RuneSelf
	}
	if start < 0 {
		return searchWord{}, false
	}
	word := strings.ToLower(s[start:end])
	if nonASCII {
		word = strings.Map(func(r rune) rune {
			if unicode.IsMark(r) {
				return -1
			}
			return r
		}, norm.NFD.String(word))
	}
	return searchWord{word, start, end}, true
}

type searchTerm struct {
	words []searchWord
	exact bool
}

func matchTerms(text string) []searchTerm {
	var terms []searchTerm
	for _, token := range tokenizeSearch(text) {
		exact := len(token) >= 2 && token[0] == '"' && token[len(token)-1] == '"'
		token = strings.ReplaceAll(token, `"`, "")
		var words []searchWord
		for word, ok := nextSearchWord(token, 0); ok; word, ok = nextSearchWord(token, word.end) {
			words = append(words, word)
		}
		if len(words) > 0 {
			terms = append(terms, searchTerm{words, exact})
		}
	}
	return terms
}

func (t searchTerm) matches(words []searchWord) bool {
	if len(words) < len(t.words) {
		return false
	}
	for k, w := range t.words {
		if k == len(t.words)-1 && !t.exact {
			return strings.HasPrefix(words[k].text, w.text)
		}
		if words[k].text != w.text {
			return false
		}
	}
	return true
}

type termHit struct{ start, end, term int }

type passage struct {
	context             model.MatchContext
	text                string
	hits                []termHit
	count, start, width int
}

// FTS ranks the whole item. Prefer the tightest passage covering the most distinct terms.
func (best *passage) consider(terms []searchTerm, text, source, label, attachmentID, linkID string) {
	if text == "" || (len(terms) == 1 && best.count == 1) {
		return
	}
	// Keep only the lookahead needed for a phrase, even in a long article.
	size := 1
	for _, term := range terms {
		size = max(size, len(term.words))
	}
	words := make([]searchWord, 0, size)
	offset := 0
	var hits []termHit
	chosen := false
	counts := make([]int, len(terms))
	first, distinct := 0, 0
	for {
		for len(words) < size && offset < len(text) {
			word, ok := nextSearchWord(text, offset)
			if !ok {
				offset = len(text)
				break
			}
			words = append(words, word)
			offset = word.end
		}
		if len(words) == 0 {
			break
		}
		word := words[0]
		if chosen && len(terms) == 1 && word.start-best.start > 112*utf8.UTFMax {
			break
		}
		for n, term := range terms {
			if !term.matches(words) {
				continue
			}
			end := words[len(term.words)-1].end
			hits = append(hits, termHit{word.start, end, n})
			if counts[n] == 0 {
				distinct++
			}
			counts[n]++
			for counts[hits[first].term] > 1 || (hits[first].start < word.start &&
				end-hits[first].start > 112 && utf8.RuneCountInString(text[hits[first].start:end]) > 112) {
				idx := hits[first].term
				counts[idx]--
				if counts[idx] == 0 {
					distinct--
				}
				first++
			}
			start := hits[first].start
			if distinct > best.count || (distinct == best.count && distinct > 1 && end-start < best.width) {
				chosen = true
				*best = passage{context: model.MatchContext{Source: source, Label: label, AttachmentID: attachmentID, LinkID: linkID},
					text: text, count: distinct, start: start, width: end - start}
			}
		}
		words = words[:copy(words, words[1:])]
	}
	if chosen {
		best.hits = hits
	}
}

func (p *passage) excerpt() *model.MatchContext {
	if p.count == 0 {
		return nil
	}
	start := p.start
	before := min(32, 112-utf8.RuneCountInString(p.text[p.start:p.start+p.width]))
	for i := 0; start > 0 && i < before; i++ {
		_, size := utf8.DecodeLastRuneInString(p.text[:start])
		start -= size
	}
	if start > 0 {
		if i := strings.IndexFunc(p.text[start:p.start], unicode.IsSpace); i >= 0 {
			start += i
		}
	}
	start = p.start - len(strings.TrimLeftFunc(p.text[start:p.start], unicode.IsSpace))
	s := p.text[start:]
	end := start
	for i := 0; len(s) > 0 && i < 112; i++ {
		_, size := utf8.DecodeRuneInString(s)
		end += size
		s = s[size:]
	}
	if end < len(p.text) && p.start+p.width < end {
		if i := strings.LastIndexFunc(p.text[p.start+p.width:end], unicode.IsSpace); i >= 0 {
			end = p.start + p.width + i
		}
	}
	end = start + len(strings.TrimRightFunc(p.text[start:end], unicode.IsSpace))
	m := &p.context
	offset := 0
	if start > 0 {
		m.Snippet = "…"
		offset++
	}
	m.Snippet += p.text[start:end]
	if end < len(p.text) {
		m.Snippet += "…"
	}
	for _, hit := range p.hits {
		if hit.start < start || hit.start >= end {
			continue
		}
		a := offset + utf8.RuneCountInString(p.text[start:hit.start])
		b := a + utf8.RuneCountInString(p.text[hit.start:min(end, hit.end)])
		if n := len(m.Highlights); n > 0 && a < m.Highlights[n-1].End {
			m.Highlights[n-1].End = max(m.Highlights[n-1].End, b)
		} else {
			m.Highlights = append(m.Highlights, model.Highlight{Start: a, End: b})
		}
	}
	return m
}

func transcriptLink(links []model.LinkEmbed) string {
	for _, link := range links {
		for _, raw := range []string{link.URL, link.CanonicalURL} {
			u, err := url.Parse(raw)
			if err == nil && (u.Scheme == "https" || u.Scheme == "http") {
				host := strings.ToLower(u.Hostname())
				if host == "youtu.be" || host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") {
					return link.ID
				}
			}
		}
	}
	return ""
}

func firstFileTag(postTags []model.Tag, requested []string) string {
	for _, tag := range requested {
		if !hasTag(postTags, tag) {
			return tag
		}
	}
	return ""
}

func matchAttachmentTag(item *model.Item, requested []string) {
	if item.MatchContext != nil || len(item.MatchedAttachmentIDs) == 0 {
		return
	}
	if tag := firstFileTag(item.Tags, requested); tag != "" {
		item.MatchContext = &model.MatchContext{
			Source: "tag", Label: "File tag", AttachmentID: item.MatchedAttachmentIDs[0],
			Snippet: "#" + tag, Highlights: []model.Highlight{{Start: 1, End: 1 + utf8.RuneCountInString(tag)}},
		}
	}
}

func matchItem(item *model.Item, terms []searchTerm, cues map[string][]model.TranscriptCue) {
	var best passage
	files := item.Attachments
	if item.LastUsed != nil && len(item.MatchedAttachmentIDs) == 0 {
		files = nil
	}
	for _, a := range files {
		if len(item.MatchedAttachmentIDs) > 0 && !slices.Contains(item.MatchedAttachmentIDs, a.ID) {
			continue
		}
		if a.ExtractedText != "" {
			switch {
			case a.Kind == "video" || a.Kind == "audio" || len(cues[a.ID]) > 0:
				best.consider(terms, a.ExtractedText, "transcript", "Transcript", a.ID, transcriptLink(item.Links))
			case a.Kind == "image":
				best.consider(terms, a.ExtractedText, "ocr", "Text in image", a.ID, "")
			default:
				best.consider(terms, a.ExtractedText, "ocr", "Document text", a.ID, "")
			}
		}
		best.consider(terms, a.Filename, "filename", "Filename", a.ID, "")
	}
	for _, link := range item.Links {
		best.consider(terms, link.Title, "title", "Title", "", link.ID)
		best.consider(terms, link.ArticleText, "article", "Article", "", link.ID)
		best.consider(terms, link.Description, "link", "Link", "", link.ID)
		for _, value := range []string{link.URL, link.CanonicalURL, link.Domain} {
			best.consider(terms, value, "link", "Link", "", link.ID)
		}
	}
	for _, tag := range item.Tags {
		best.consider(terms, "#"+tag.Name, "tag", "Tag", "", "")
	}
	best.consider(terms, item.Body, "body", "#"+item.ChannelSlug, "", "")
	if name, ok := item.Metadata["source_filename"].(string); ok {
		best.consider(terms, name, "filename", "Source filename", "", "")
	}
	if item.Metadata["derived_kind"] == "tab_collection" {
		best.consider(terms, "Tab Dump", "title", "Title", "", "")
	}
	if best.count == 0 {
		for _, a := range files {
			if len(item.MatchedAttachmentIDs) > 0 && !slices.Contains(item.MatchedAttachmentIDs, a.ID) {
				continue
			}
			for _, tag := range a.Tags {
				best.consider(terms, "#"+tag.Name, "tag", "File tag", a.ID, "")
			}
		}
	}
	item.MatchContext = best.excerpt()
	m := item.MatchContext
	if m == nil || m.Source != "transcript" {
		return
	}
	pos := 0
	for _, cue := range cues[m.AttachmentID] {
		at := strings.Index(best.text[pos:], cue.Text)
		if at < 0 {
			continue
		}
		pos += at
		if best.start >= pos && best.start < pos+len(cue.Text) {
			m.TimestampMs = &cue.StartMs
			sec := cue.StartMs / 1000
			if m.LinkID != "" {
				m.Label = "YouTube"
			}
			m.Label += fmt.Sprintf(" · %d:%02d", sec/60, sec%60)
			return
		}
		pos += len(cue.Text)
	}
}

func (d *DB) attributeMatches(ctx context.Context, items []model.Item, text string) error {
	terms := matchTerms(text)
	if len(terms) == 0 || len(items) == 0 {
		return nil
	}
	var ids []string
	for i := range items {
		for _, att := range items[i].Attachments {
			if att.ExtractedText != "" && att.Kind != "image" {
				ids = append(ids, att.ID)
			}
		}
	}
	cues := make(map[string][]model.TranscriptCue)
	if len(ids) > 0 {
		in, args, err := itemIDFilter(ids)
		if err != nil {
			return err
		}
		rows, err := d.sql.QueryContext(ctx, `SELECT id,transcript_cues_json FROM attachments WHERE deleted_at IS NULL AND transcript_cues_json <> '' AND id IN `+in, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, raw string
			if err := rows.Scan(&id, &raw); err != nil {
				return err
			}
			var parsed []model.TranscriptCue
			if json.Unmarshal([]byte(raw), &parsed) == nil {
				cues[id] = parsed
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for i := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		matchItem(&items[i], terms, cues)
	}
	return nil
}
