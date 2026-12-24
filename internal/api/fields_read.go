package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"golang.org/x/text/unicode/norm"
)

const (
	compactBodyPreviewBytes = 280
	compactDescPreviewBytes = 200
	compactTitleMaxBytes    = 200
	compactSnippetMaxBytes  = 320
	compactRefPreviewBytes  = 160
	compactPassageMaxRunes  = 112
	compactFieldScanCap     = db.FieldReadMaxFieldBytes
)

type readFieldsPayload struct {
	Requests            []db.FieldReadRequest `json:"requests"`
	Field               string                `json:"field"`
	ItemID              string                `json:"item_id"`
	ChildID             string                `json:"child_id"`
	LinkID              string                `json:"link_id"`
	AttachmentID        string                `json:"attachment_id"`
	Offset              int                   `json:"offset"`
	MaxBytes            int                   `json:"max_bytes"`
	ExpectedFieldSHA256 string                `json:"expected_field_sha256"`
}

func (s *Server) handleReadFields(w http.ResponseWriter, r *http.Request) {
	var body readFieldsPayload
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_field_request")
		return
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid_field_request")
		return
	}

	var reqs []db.FieldReadRequest
	switch {
	case len(body.Requests) > 0 && body.Field != "":
		writeError(w, http.StatusBadRequest, "invalid_field_request")
		return
	case len(body.Requests) > 0:
		reqs = body.Requests
	case body.Field != "":
		reqs = []db.FieldReadRequest{{
			Field:               body.Field,
			ItemID:              body.ItemID,
			ChildID:             body.ChildID,
			LinkID:              body.LinkID,
			AttachmentID:        body.AttachmentID,
			Offset:              body.Offset,
			MaxBytes:            body.MaxBytes,
			ExpectedFieldSHA256: body.ExpectedFieldSHA256,
		}}
	default:
		writeError(w, http.StatusBadRequest, "invalid_field_request")
		return
	}

	auth := authFromCtx(r.Context())
	resp, err := s.db.ReadFields(r.Context(), db.FieldReadAuth{
		TokenID:  auth.TokenID,
		DeviceID: auth.DeviceID,
		Scopes:   auth.Scopes,
	}, reqs)
	if err != nil {
		writeFieldReadError(w, err)
		return
	}

	w.Header().Set("Cache-Control", "private, no-store")
	// Always HTTP 200 with explicit partial boolean (never HTTP 206).
	writeJSON(w, http.StatusOK, resp)
}

func writeFieldReadError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrInvalidUTF8Offset):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_utf8_offset", "detail": err.Error()})
	case errors.Is(err, db.ErrInvalidField):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_field", "detail": err.Error()})
	case errors.Is(err, db.ErrExpectedSHA256Req):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected_field_sha256_required", "detail": err.Error()})
	case errors.Is(err, db.ErrInvalidFieldRequest):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_field_request", "detail": err.Error()})
	case errors.Is(err, db.ErrForbidden):
		writeError(w, http.StatusForbidden, "missing required scope: items:read or channels:read")
	default:
		mapDBError(w, err)
	}
}

func isCompactQuery(r *http.Request) bool {
	v := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("compact")))
	return v == "1" || v == "true"
}

type CompactMatch struct {
	Scope        string `json:"scope"` // "field_match" | "partial_passage" | "post_match_only"
	Source       string `json:"source,omitempty"`
	Field        string `json:"field,omitempty"`
	ItemID       string `json:"item_id,omitempty"`
	ChildID      string `json:"child_id,omitempty"`
	LinkID       string `json:"link_id,omitempty"`
	AttachmentID string `json:"attachment_id,omitempty"`
	Label        string `json:"label,omitempty"`
	Snippet      string `json:"snippet,omitempty"`
	ByteStart    *int   `json:"byte_start,omitempty"`
	ByteEnd      *int   `json:"byte_end,omitempty"`
	FieldOctets  *int   `json:"field_octets,omitempty"`
	Readable     bool   `json:"readable,omitempty"`
	Unchecked    bool   `json:"unchecked,omitempty"`
	TimestampMs  *int64 `json:"timestamp_ms,omitempty"`
}

type CompactAttachment struct {
	ID                  string   `json:"id"`
	ItemID              string   `json:"item_id,omitempty"`
	Kind                string   `json:"kind"`
	Filename            string   `json:"filename"`
	MimeType            string   `json:"mime_type,omitempty"`
	SizeBytes           int64    `json:"size_bytes,omitempty"`
	Width               *int     `json:"width,omitempty"`
	Height              *int     `json:"height,omitempty"`
	DurationMs          *int64   `json:"duration_ms,omitempty"`
	ContentURL          string   `json:"content_url,omitempty"`
	LocalPath           string   `json:"local_path,omitempty"`
	SourceOffline       bool     `json:"source_offline,omitempty"`
	ExtractedTextOctets int      `json:"extracted_text_octets,omitempty"`
	HasExtractedText    bool     `json:"has_extracted_text,omitempty"`
	WaveformOmitted     bool     `json:"waveform_omitted,omitempty"`
	Tags                []string `json:"tags,omitempty"`
}

type CompactLink struct {
	ID                    string `json:"id"`
	ItemID                string `json:"item_id,omitempty"`
	URL                   string `json:"url"`
	CanonicalURL          string `json:"canonical_url,omitempty"`
	Domain                string `json:"domain,omitempty"`
	Title                 string `json:"title,omitempty"`
	DescriptionPreview    string `json:"description_preview,omitempty"`
	Status                string `json:"status,omitempty"`
	ArticleTextOctets     int    `json:"article_text_octets,omitempty"`
	ArticleMarkdownOctets int    `json:"article_markdown_octets,omitempty"`
	HasArticleText        bool   `json:"has_article_text,omitempty"`
	HasArticleMarkdown    bool   `json:"has_article_markdown,omitempty"`
}

type CompactRef struct {
	SourceItemID      string `json:"source_item_id,omitempty"`
	TargetItemID      string `json:"target_item_id"`
	Relation          string `json:"relation,omitempty"`
	Position          int    `json:"position,omitempty"`
	TargetChannelSlug string `json:"target_channel_slug,omitempty"`
	TargetBodyPreview string `json:"target_body_preview,omitempty"`
}

type CompactItem struct {
	ID                   string              `json:"id"`
	Seq                  int64               `json:"seq,omitempty"`
	ChannelID            string              `json:"channel_id,omitempty"`
	ChannelSlug          string              `json:"channel_slug,omitempty"`
	ThreadID             *string             `json:"thread_id,omitempty"`
	AuthorKind           string              `json:"author_kind,omitempty"`
	AuthorName           string              `json:"author_name,omitempty"`
	SourceDevice         string              `json:"source_device,omitempty"`
	BodyPreview          string              `json:"body_preview,omitempty"`
	BodyOctets           int                 `json:"body_octets,omitempty"`
	BodyTruncated        bool                `json:"body_truncated,omitempty"`
	Pinned               bool                `json:"pinned,omitempty"`
	CreatedAt            time.Time           `json:"created_at"`
	UpdatedAt            time.Time           `json:"updated_at,omitempty"`
	ReplyThreadID        *string             `json:"reply_thread_id,omitempty"`
	ReplyCount           int                 `json:"reply_count,omitempty"`
	Tags                 []string            `json:"tags,omitempty"`
	Attachments          []CompactAttachment `json:"attachments,omitempty"`
	Links                []CompactLink       `json:"links,omitempty"`
	Refs                 []CompactRef        `json:"refs,omitempty"`
	MatchedAttachmentIDs []string            `json:"matched_attachment_ids,omitempty"`
	Match                *CompactMatch       `json:"match,omitempty"`
}

func projectCompactItems(items []model.Item, queryText string) []CompactItem {
	terms := parseCompactSearchTerms(queryText)
	out := make([]CompactItem, 0, len(items))
	for _, it := range items {
		out = append(out, projectCompactItem(it, terms))
	}
	return out
}

func projectCompactItem(it model.Item, terms []compactSearchTerm) CompactItem {
	bodyPreview, bodyTrunc := truncateUTF8Preview(it.Body, compactBodyPreviewBytes)
	ci := CompactItem{
		ID:                   it.ID,
		Seq:                  it.Seq,
		ChannelID:            it.ChannelID,
		ChannelSlug:          it.ChannelSlug,
		ThreadID:             it.ThreadID,
		AuthorKind:           it.AuthorKind,
		AuthorName:           it.AuthorName,
		SourceDevice:         it.SourceDevice,
		BodyPreview:          bodyPreview,
		BodyOctets:           len(it.Body),
		BodyTruncated:        bodyTrunc,
		Pinned:               it.Pinned,
		CreatedAt:            it.CreatedAt,
		UpdatedAt:            it.UpdatedAt,
		ReplyThreadID:        it.ReplyThreadID,
		ReplyCount:           it.ReplyCount,
		MatchedAttachmentIDs: it.MatchedAttachmentIDs,
	}

	if len(it.Tags) > 0 {
		ci.Tags = make([]string, 0, len(it.Tags))
		for _, tg := range it.Tags {
			ci.Tags = append(ci.Tags, tg.Name)
		}
	}

	if len(it.Attachments) > 0 {
		ci.Attachments = make([]CompactAttachment, 0, len(it.Attachments))
		for _, att := range it.Attachments {
			ca := CompactAttachment{
				ID:                  att.ID,
				ItemID:              att.ItemID,
				Kind:                att.Kind,
				Filename:            att.Filename,
				MimeType:            att.MimeType,
				SizeBytes:           att.SizeBytes,
				Width:               att.Width,
				Height:              att.Height,
				DurationMs:          att.DurationMs,
				ContentURL:          att.ContentURL,
				LocalPath:           att.LocalPath,
				SourceOffline:       att.SourceOffline,
				ExtractedTextOctets: len(att.ExtractedText),
				HasExtractedText:    len(att.ExtractedText) > 0,
				WaveformOmitted:     len(att.Waveform) > 0,
			}
			if len(att.Tags) > 0 {
				ca.Tags = make([]string, 0, len(att.Tags))
				for _, tg := range att.Tags {
					ca.Tags = append(ca.Tags, tg.Name)
				}
			}
			ci.Attachments = append(ci.Attachments, ca)
		}
	}

	if len(it.Links) > 0 {
		ci.Links = make([]CompactLink, 0, len(it.Links))
		for _, lk := range it.Links {
			title, _ := truncateUTF8Preview(lk.Title, compactTitleMaxBytes)
			desc, _ := truncateUTF8Preview(lk.Description, compactDescPreviewBytes)
			ci.Links = append(ci.Links, CompactLink{
				ID:                    lk.ID,
				ItemID:                lk.ItemID,
				URL:                   lk.URL,
				CanonicalURL:          lk.CanonicalURL,
				Domain:                lk.Domain,
				Title:                 title,
				DescriptionPreview:    desc,
				Status:                lk.Status,
				ArticleTextOctets:     len(lk.ArticleText),
				ArticleMarkdownOctets: len(lk.ArticleMarkdown),
				HasArticleText:        len(lk.ArticleText) > 0,
				HasArticleMarkdown:    len(lk.ArticleMarkdown) > 0,
			})
		}
	}

	if len(it.Refs) > 0 {
		ci.Refs = make([]CompactRef, 0, len(it.Refs))
		for _, ref := range it.Refs {
			cr := CompactRef{
				SourceItemID: ref.SourceItemID,
				TargetItemID: ref.TargetItemID,
				Relation:     ref.Relation,
				Position:     ref.Position,
			}
			if ref.Target != nil {
				cr.TargetChannelSlug = ref.Target.ChannelSlug
				cr.TargetBodyPreview, _ = truncateUTF8Preview(ref.Target.Body, compactRefPreviewBytes)
			}
			ci.Refs = append(ci.Refs, cr)
		}
	}

	ci.Match = buildCompactMatch(it, terms)
	return ci
}

func truncateUTF8Preview(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s, false
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end], true
}

type compactSearchWord struct {
	text       string
	start, end int
}

type compactSearchTerm struct {
	words []compactSearchWord
	exact bool
}

func nextCompactWord(s string, offset int) (compactSearchWord, bool) {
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
		return compactSearchWord{}, false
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
	return compactSearchWord{text: word, start: start, end: end}, true
}

func tokenizeCompactText(raw string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range raw {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case unicode.IsSpace(r) && !inQuote:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func parseCompactSearchTerms(text string) []compactSearchTerm {
	var terms []compactSearchTerm
	for _, tok := range tokenizeCompactText(text) {
		exact := len(tok) >= 2 && tok[0] == '"' && tok[len(tok)-1] == '"'
		tok = strings.ReplaceAll(tok, `"`, "")
		var words []compactSearchWord
		for w, ok := nextCompactWord(tok, 0); ok; w, ok = nextCompactWord(tok, w.end) {
			words = append(words, w)
		}
		if len(words) > 0 {
			terms = append(terms, compactSearchTerm{words: words, exact: exact})
		}
	}
	return terms
}

func (t compactSearchTerm) matches(words []compactSearchWord) bool {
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

type fieldCandidate struct {
	field        string
	source       string
	label        string
	childID      string
	linkID       string
	attachmentID string
	readable     bool
	text         string
}

type fieldScanMatch struct {
	distinctInField   int
	distinctInPassage int
	byteStart         int
	byteEnd           int
	width             int
}

func scanFieldForTerms(text string, terms []compactSearchTerm) (fieldScanMatch, bool) {
	if text == "" || len(terms) == 0 {
		return fieldScanMatch{}, false
	}
	size := 1
	for _, t := range terms {
		size = max(size, len(t.words))
	}
	words := make([]compactSearchWord, 0, size)
	offset := 0

	type hit struct{ start, end, term int }
	var hits []hit
	seenInField := make([]bool, len(terms))
	totalDistinct := 0

	winCounts := make([]int, len(terms))
	winFirst, winDistinct := 0, 0
	var best fieldScanMatch
	found := false

	for {
		for len(words) < size && offset < len(text) {
			w, ok := nextCompactWord(text, offset)
			if !ok {
				offset = len(text)
				break
			}
			words = append(words, w)
			offset = w.end
		}
		if len(words) == 0 {
			break
		}
		word := words[0]
		for n, term := range terms {
			if !term.matches(words) {
				continue
			}
			end := words[len(term.words)-1].end
			if !seenInField[n] {
				seenInField[n] = true
				totalDistinct++
			}
			hits = append(hits, hit{start: word.start, end: end, term: n})
			if winCounts[n] == 0 {
				winDistinct++
			}
			winCounts[n]++
			for winCounts[hits[winFirst].term] > 1 || (hits[winFirst].start < word.start &&
				end-hits[winFirst].start > compactPassageMaxRunes &&
				utf8.RuneCountInString(text[hits[winFirst].start:end]) > compactPassageMaxRunes) {
				idx := hits[winFirst].term
				winCounts[idx]--
				if winCounts[idx] == 0 {
					winDistinct--
				}
				winFirst++
			}
			start := hits[winFirst].start
			width := end - start
			if !found || winDistinct > best.distinctInPassage || (winDistinct == best.distinctInPassage && winDistinct > 1 && width < best.width) {
				found = true
				best = fieldScanMatch{
					distinctInPassage: winDistinct,
					byteStart:         start,
					byteEnd:           end,
					width:             width,
				}
			}
		}
		words = words[:copy(words, words[1:])]
	}
	if !found {
		return fieldScanMatch{}, false
	}
	best.distinctInField = totalDistinct
	return best, true
}

func buildCompactMatch(it model.Item, terms []compactSearchTerm) *CompactMatch {
	if len(terms) == 0 {
		if it.MatchContext == nil {
			return nil
		}
		snippet, _ := truncateUTF8Preview(it.MatchContext.Snippet, compactSnippetMaxBytes)
		return &CompactMatch{
			Scope:        "field_match",
			Source:       it.MatchContext.Source,
			ItemID:       it.ID,
			AttachmentID: it.MatchContext.AttachmentID,
			LinkID:       it.MatchContext.LinkID,
			Label:        it.MatchContext.Label,
			Snippet:      snippet,
			TimestampMs:  it.MatchContext.TimestampMs,
		}
	}

	var candidates []fieldCandidate
	for _, a := range it.Attachments {
		if len(it.MatchedAttachmentIDs) > 0 && !slices.Contains(it.MatchedAttachmentIDs, a.ID) {
			continue
		}
		if a.ExtractedText != "" {
			src, lbl := "ocr", "Document text"
			if a.Kind == "image" {
				lbl = "Text in image"
			} else if a.Kind == "audio" || a.Kind == "video" {
				src, lbl = "transcript", "Transcript"
			}
			candidates = append(candidates, fieldCandidate{
				field: db.FieldAttachmentsExtractedText, source: src, label: lbl,
				childID: a.ID, attachmentID: a.ID, readable: true, text: a.ExtractedText,
			})
		}
		if a.Filename != "" {
			candidates = append(candidates, fieldCandidate{
				field: "attachments.filename", source: "filename", label: "Filename",
				childID: a.ID, attachmentID: a.ID, readable: false, text: a.Filename,
			})
		}
	}
	for _, lk := range it.Links {
		if lk.ArticleText != "" {
			candidates = append(candidates, fieldCandidate{
				field: db.FieldLinkEmbedsArticleText, source: "article", label: "Article",
				childID: lk.ID, linkID: lk.ID, readable: true, text: lk.ArticleText,
			})
		}
		if lk.Title != "" {
			candidates = append(candidates, fieldCandidate{
				field: "link_embeds.title", source: "title", label: "Title",
				childID: lk.ID, linkID: lk.ID, readable: false, text: lk.Title,
			})
		}
		if lk.Description != "" {
			candidates = append(candidates, fieldCandidate{
				field: "link_embeds.description", source: "link", label: "Link",
				childID: lk.ID, linkID: lk.ID, readable: false, text: lk.Description,
			})
		}
		if lk.URL != "" {
			candidates = append(candidates, fieldCandidate{
				field: "link_embeds.url", source: "link", label: "Link",
				childID: lk.ID, linkID: lk.ID, readable: false, text: lk.URL,
			})
		}
		if lk.CanonicalURL != "" {
			candidates = append(candidates, fieldCandidate{
				field: "link_embeds.canonical_url", source: "link", label: "Link",
				childID: lk.ID, linkID: lk.ID, readable: false, text: lk.CanonicalURL,
			})
		}
	}
	if it.Body != "" {
		candidates = append(candidates, fieldCandidate{
			field: db.FieldItemsBody, source: "body", label: "#" + it.ChannelSlug,
			readable: true, text: it.Body,
		})
	}

	var (
		bestCand       *fieldCandidate
		bestScan       fieldScanMatch
		skippedOversiz bool
	)
	for i := range candidates {
		c := &candidates[i]
		if len(c.text) > compactFieldScanCap {
			skippedOversiz = true
			continue
		}
		scan, ok := scanFieldForTerms(c.text, terms)
		if !ok || scan.distinctInField < len(terms) {
			continue
		}
		if bestCand == nil ||
			scan.distinctInPassage > bestScan.distinctInPassage ||
			(scan.distinctInPassage == bestScan.distinctInPassage && scan.width < bestScan.width) {
			bestCand = c
			bestScan = scan
		}
	}

	if bestCand != nil {
		scope := "field_match"
		if bestScan.distinctInPassage < len(terms) {
			scope = "partial_passage"
		}
		start := bestScan.byteStart
		end := bestScan.byteEnd
		fieldOctets := len(bestCand.text)
		snippet := buildVerifiedSnippet(bestCand.text, start, end)
		cm := &CompactMatch{
			Scope:        scope,
			Source:       bestCand.source,
			Field:        bestCand.field,
			ItemID:       it.ID,
			ChildID:      bestCand.childID,
			LinkID:       bestCand.linkID,
			AttachmentID: bestCand.attachmentID,
			Label:        bestCand.label,
			Snippet:      snippet,
			ByteStart:    &start,
			ByteEnd:      &end,
			FieldOctets:  &fieldOctets,
			Readable:     bestCand.readable,
		}
		if it.MatchContext != nil && it.MatchContext.TimestampMs != nil && bestCand.attachmentID != "" && it.MatchContext.AttachmentID == bestCand.attachmentID {
			cm.TimestampMs = it.MatchContext.TimestampMs
		}
		return cm
	}

	// No single field satisfied all query terms (aggregate cross-field/cross-attachment hit or oversized unchecked field).
	cm := &CompactMatch{
		Scope:     "post_match_only",
		ItemID:    it.ID,
		Label:     "Post match",
		Unchecked: skippedOversiz || it.MatchContext == nil,
	}
	if it.MatchContext != nil && it.MatchContext.Snippet != "" {
		cm.Snippet, _ = truncateUTF8Preview(it.MatchContext.Snippet, compactSnippetMaxBytes)
	}
	return cm
}

func buildVerifiedSnippet(text string, matchStart, matchEnd int) string {
	start := matchStart
	for i := 0; start > 0 && i < 32; i++ {
		_, sz := utf8.DecodeLastRuneInString(text[:start])
		start -= sz
	}
	end := matchEnd
	for i := 0; end < len(text) && i < 64; i++ {
		_, sz := utf8.DecodeRuneInString(text[end:])
		end += sz
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(text[start:end])
	if end < len(text) {
		b.WriteString("…")
	}
	snippet, _ := truncateUTF8Preview(b.String(), compactSnippetMaxBytes)
	return snippet
}
