package semantic

import (
	"cmp"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/model"
)

type termWeight struct {
	id uint32
	w  float64
}

type termInfo struct {
	key        string // canonical stem / prefixed feature key
	display    string // best human-readable form for labels/terms
	kind       termKind
	df         int
	idf        float64
	firstCnt   int
	surfaceCnt map[string]int // lazily allocated only if >1 distinct surface form occurs
}

type termKind uint8

const (
	termWord termKind = iota
	termBigram
	termTag
	termDomain
	termKindTag
	termChannel
	termColor
	termAudio
)

type itemDoc struct {
	index        int
	item         model.Item
	cellKind     CellKind
	textRichness float64 // 0..1 indicating how much text/tag signal exists vs bare media

	// Sparse normalized TF-IDF vector (sorted by term ID).
	vec []termWeight

	// Raw weighted term frequencies before IDF (term ID -> tf).
	rawTF map[uint32]float64

	// Human-readable metadata cached for labeling & excerpts.
	tags           []string
	domains        []string
	heading        string
	cleanBody      string
	primaryFile    string
	primaryLinkTit string
	dominantHex    string

	// Visual features.
	hasVisual    bool
	hasDHash     bool
	dhash        uint64
	palette      []labColor
	paletteHex   []string
	meanLab      labColor
	colorHist    [12]float64
	isScreenshot bool

	// Audio features.
	audio audioFeatures
}

type corpus struct {
	docs         []itemDoc
	terms        []termInfo
	termIndex    map[string]uint32
	colorCapable bool
	multiChannel bool
}

var (
	urlRe        = regexp.MustCompile(`https?://[^\s<>)\]]+`)
	codeFenceRe  = regexp.MustCompile("(?s)```([a-zA-Z0-9_+.#-]*)[ \\t]*\\r?\\n(.*?)```")
	mdLinkRe     = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
	inlineTagRe  = regexp.MustCompile(`(?:^|\s)#([a-zA-Z][a-zA-Z0-9_-]{1,31})`)
	genericImgRe = regexp.MustCompile(`(?i)^(?:img|dsc|pxl|screenshot|screen[_ -]?shot|screen[_ -]?capture|photo|image|video|mov|vid|rec|recording|clip|file|untitled|copy|final|export|render|download|capture|paste|clipboard)[_\-\s0-9]*$`)
	mdHeadingRe  = regexp.MustCompile(`(?m)^#{1,6}\s+(.+)$`)
)

func isHexOrUUID(s string) bool {
	n := len(s)
	if n < 8 {
		return false
	}
	hexCount := 0
	for i := 0; i < n; i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') {
			hexCount++
		} else if c == '-' && n == 36 {
			continue
		} else {
			return false
		}
	}
	return hexCount >= 8
}

// Core similarity stopwords: grammatical words that add noise to TF-IDF.
var similarityStopwords = map[string]struct{}{
	"a": {}, "an": {}, "the": {}, "and": {}, "or": {}, "but": {}, "if": {}, "then": {}, "else": {},
	"for": {}, "of": {}, "on": {}, "in": {}, "at": {}, "to": {}, "from": {}, "by": {}, "with": {},
	"as": {}, "into": {}, "out": {}, "up": {}, "down": {}, "off": {}, "over": {}, "under": {},
	"is": {}, "am": {}, "are": {}, "was": {}, "were": {}, "be": {}, "been": {}, "being": {},
	"have": {}, "has": {}, "had": {}, "do": {}, "does": {}, "did": {}, "done": {},
	"will": {}, "would": {}, "shall": {}, "should": {}, "can": {}, "could": {}, "may": {}, "might": {}, "must": {},
	"this": {}, "that": {}, "these": {}, "those": {}, "it": {}, "its": {}, "they": {}, "them": {}, "their": {},
	"we": {}, "us": {}, "our": {}, "you": {}, "your": {}, "he": {}, "him": {}, "his": {}, "she": {}, "her": {},
	"i": {}, "me": {}, "my": {}, "mine": {}, "who": {}, "whom": {}, "whose": {}, "which": {}, "what": {},
	"where": {}, "when": {}, "why": {}, "how": {}, "not": {}, "no": {}, "nor": {}, "so": {}, "than": {},
	"too": {}, "very": {}, "just": {}, "only": {}, "also": {}, "about": {}, "after": {}, "before": {},
	"between": {}, "both": {}, "each": {}, "few": {}, "more": {}, "most": {}, "other": {}, "some": {},
	"such": {}, "own": {}, "same": {}, "all": {}, "any": {}, "here": {}, "there": {}, "now": {},
	"http": {}, "https": {}, "www": {}, "com": {}, "org": {}, "net": {}, "io": {}, "co": {}, "html": {}, "htm": {},
	"php": {}, "asp": {}, "jsp": {}, "utm": {}, "ref": {}, "amp": {},
}

// Extra conversational filler words excluded from topic/cell labels (still kept out of titles).
var labelStopwords = map[string]struct{}{
	"like": {}, "want": {}, "need": {}, "make": {}, "made": {}, "get": {}, "got": {}, "use": {}, "used": {},
	"using": {}, "work": {}, "works": {}, "working": {}, "really": {}, "actually": {}, "maybe": {},
	"probably": {}, "seems": {}, "seem": {}, "think": {}, "thought": {}, "know": {}, "knew": {},
	"thing": {}, "things": {}, "stuff": {}, "yeah": {}, "yes": {}, "ok": {}, "okay": {}, "btw": {},
	"imo": {}, "imho": {}, "still": {}, "even": {}, "much": {}, "many": {}, "well": {}, "good": {},
	"great": {}, "nice": {}, "cool": {}, "best": {}, "better": {}, "new": {}, "old": {}, "first": {},
	"last": {}, "next": {}, "one": {}, "two": {}, "three": {}, "way": {}, "part": {}, "case": {},
	"time": {}, "day": {}, "today": {}, "let": {}, "lets": {}, "going": {}, "go": {}, "goes": {},
	"come": {}, "comes": {}, "take": {}, "takes": {}, "give": {}, "keep": {}, "put": {}, "set": {},
	"see": {}, "look": {}, "looks": {}, "try": {}, "trying": {}, "add": {}, "added": {}, "adding": {},
	"change": {}, "changed": {}, "update": {}, "updated": {}, "fix": {}, "fixed": {}, "check": {},
	"support": {}, "instead": {}, "without": {}, "within": {}, "around": {}, "through": {}, "while": {},
	"because": {}, "since": {}, "until": {}, "though": {}, "although": {}, "however": {}, "whether": {},
	"something": {}, "anything": {}, "everything": {}, "nothing": {}, "someone": {}, "everyone": {},
	"kind": {}, "sort": {}, "bit": {}, "lot": {}, "whole": {}, "right": {}, "sure": {}, "please": {},
	"thanks": {}, "thank": {}, "hey": {}, "hello": {}, "hi": {}, "dont": {}, "doesnt": {}, "cant": {},
	"wont": {}, "isnt": {}, "arent": {}, "didnt": {}, "shouldnt": {}, "wouldnt": {}, "couldnt": {},
	"ive": {}, "youre": {}, "were": {}, "theyre": {}, "thats": {}, "whats": {}, "heres": {}, "theres": {},
	"png": {}, "jpg": {}, "jpeg": {}, "webp": {}, "gif": {}, "mp4": {}, "mov": {}, "wav": {}, "mp3": {}, "pdf": {}, "txt": {},
}

var shortAllowlist = map[string]struct{}{
	"ai": {}, "ui": {}, "ux": {}, "go": {}, "ts": {}, "js": {}, "py": {}, "rs": {}, "db": {}, "os": {},
	"3d": {}, "2d": {}, "vr": {}, "ar": {}, "eq": {}, "fx": {}, "io": {}, "ml": {}, "qa": {}, "pr": {},
	"ci": {}, "cd": {}, "vm": {}, "ip": {}, "id": {}, "hq": {}, "hd": {}, "4k": {}, "8k": {}, "c": {},
}

func isSimilarityStopword(w string) bool {
	if _, ok := similarityStopwords[w]; ok {
		return true
	}
	return false
}

func isLabelStopword(w string) bool {
	if _, ok := similarityStopwords[w]; ok {
		return true
	}
	if _, ok := labelStopwords[w]; ok {
		return true
	}
	return false
}

// stemWord applies lightweight, deterministic English suffix folding for similarity matching.
func stemWord(w string) string {
	n := len(w)
	if n <= 3 {
		return w
	}
	// Avoid mangling tech/domain words.
	switch w {
	case "ios", "macos", "css", "less", "sass", "rust", "wasm", "redis", "postgres", "canvas", "status", "focus", "atlas", "series", "physics", "graphics", "analytics", "metrics", "lyrics", "drums", "bass", "glass", "class", "pass", "press", "stress", "process", "access", "address":
		return w
	}
	if strings.HasSuffix(w, "ies") && n > 5 {
		return w[:n-3] + "y"
	}
	if strings.HasSuffix(w, "ing") && n > 6 {
		base := w[:n-3]
		if len(base) >= 2 && base[len(base)-1] == base[len(base)-2] {
			base = base[:len(base)-1]
		}
		return base
	}
	if strings.HasSuffix(w, "ed") && n > 5 && !strings.HasSuffix(w, "eed") {
		base := w[:n-2]
		if len(base) >= 2 && base[len(base)-1] == base[len(base)-2] {
			base = base[:len(base)-1]
		}
		return base
	}
	if strings.HasSuffix(w, "es") && n > 5 && (strings.HasSuffix(w, "ches") || strings.HasSuffix(w, "shes") || strings.HasSuffix(w, "xes") || strings.HasSuffix(w, "zes") || strings.HasSuffix(w, "sses")) {
		return w[:n-2]
	}
	if strings.HasSuffix(w, "s") && n > 4 && !strings.HasSuffix(w, "ss") && !strings.HasSuffix(w, "us") && !strings.HasSuffix(w, "is") {
		return w[:n-1]
	}
	return w
}

type rawToken struct {
	stem    string
	surface string
}

// tokenize splits text into lowercase tokens, expanding camelCase and snake/kebab-case cleanly.
func tokenize(text string, maxTokens int) []rawToken {
	if text == "" {
		return nil
	}
	if maxTokens <= 0 {
		maxTokens = 256
	}
	out := make([]rawToken, 0, min(64, maxTokens))
	flushWord := func(raw string) {
		if len(out) >= maxTokens || raw == "" {
			return
		}
		// Split camelCase segments while keeping all-caps acronyms intact.
		parts := splitCamel(raw)
		for _, p := range parts {
			if len(out) >= maxTokens {
				return
			}
			lower := strings.ToLower(p)
			if len(lower) == 0 || len(lower) > 36 {
				continue
			}
			if isHexOrUUID(lower) {
				continue
			}
			// Drop pure numbers unless 4-digit year or notable like 3d/4k/808/909/303.
			allDigit := true
			for _, r := range lower {
				if !unicode.IsDigit(r) {
					allDigit = false
					break
				}
			}
			if allDigit && lower != "808" && lower != "909" && lower != "303" && lower != "606" && lower != "707" {
				continue
			}
			if utf8.RuneCountInString(lower) < 2 {
				continue
			}
			if utf8.RuneCountInString(lower) == 2 {
				if _, ok := shortAllowlist[lower]; !ok {
					continue
				}
			}
			if isSimilarityStopword(lower) {
				continue
			}
			out = append(out, rawToken{
				stem:    stemWord(lower),
				surface: lower,
			})
		}
	}

	var buf strings.Builder
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			buf.WriteRune(r)
		} else {
			if buf.Len() > 0 {
				flushWord(buf.String())
				buf.Reset()
				if len(out) >= maxTokens {
					break
				}
			}
		}
	}
	if buf.Len() > 0 && len(out) < maxTokens {
		flushWord(buf.String())
	}
	return out
}

func splitCamel(s string) []string {
	runes := []rune(s)
	if len(runes) <= 3 {
		return []string{s}
	}
	var parts []string
	start := 0
	for i := 1; i < len(runes); i++ {
		prev := runes[i-1]
		cur := runes[i]
		nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
		// Boundary: lower->Upper or ACRONYM->Word
		if (unicode.IsLower(prev) && unicode.IsUpper(cur)) ||
			(unicode.IsUpper(prev) && unicode.IsUpper(cur) && nextLower) {
			if i > start {
				parts = append(parts, string(runes[start:i]))
			}
			start = i
		}
	}
	if start == 0 {
		return []string{s}
	}
	parts = append(parts, string(runes[start:]))
	return parts
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func classifyCellKind(item model.Item) CellKind {
	if item.Metadata != nil {
		if k, ok := item.Metadata["kind"].(string); ok && k == "tab_dump" {
			return CellKindTabDump
		}
	}
	if len(item.Attachments) > 0 {
		switch strings.ToLower(item.Attachments[0].Kind) {
		case "image":
			return CellKindImage
		case "video":
			return CellKindVideo
		case "audio":
			return CellKindAudio
		case "document", "file":
			return CellKindFile
		}
	}
	if len(item.Links) > 0 {
		return CellKindLink
	}
	if strings.Contains(item.Body, "```") || looksLikeCode(item.Body) {
		return CellKindCode
	}
	return CellKindNote
}

func looksLikeCode(body string) bool {
	if len(body) < 20 {
		return false
	}
	trimmed := strings.TrimSpace(body)
	codeSignals := 0
	for _, pat := range []string{"func ", "function ", "const ", "import ", "export ", "class ", "def ", "fn ", "struct ", "interface ", "SELECT ", "CREATE TABLE", "=> {", ":= ", "#!/"} {
		if strings.Contains(trimmed, pat) {
			codeSignals++
		}
	}
	return codeSignals >= 2
}

func normalizeDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, "www.")
	d = strings.TrimPrefix(d, "m.")
	d = strings.TrimPrefix(d, "mobile.")
	return d
}

func domainRoot(dom string) string {
	dom = normalizeDomain(dom)
	if dom == "" {
		return ""
	}
	parts := strings.Split(dom, ".")
	if len(parts) >= 2 {
		// Handle co.uk, com.au etc.
		if len(parts) >= 3 && len(parts[len(parts)-1]) == 2 && len(parts[len(parts)-2]) <= 3 {
			return parts[len(parts)-3]
		}
		return parts[len(parts)-2]
	}
	return parts[0]
}

func extractCorpus(items []model.Item) *corpus {
	c := &corpus{
		docs:      make([]itemDoc, len(items)),
		termIndex: make(map[string]uint32, len(items)*16),
	}

	channelSet := make(map[string]struct{})
	for _, it := range items {
		if it.ChannelSlug != "" {
			channelSet[strings.ToLower(it.ChannelSlug)] = struct{}{}
		}
	}
	c.multiChannel = len(channelSet) > 1

	addTerm := func(doc *itemDoc, key, display string, kind termKind, weight float64) {
		if key == "" || weight <= 0 {
			return
		}
		id, ok := c.termIndex[key]
		if !ok {
			id = uint32(len(c.terms))
			c.termIndex[key] = id
			c.terms = append(c.terms, termInfo{
				key:      key,
				display:  display,
				kind:     kind,
				firstCnt: 1,
			})
		} else if display != "" {
			ti := &c.terms[id]
			if ti.surfaceCnt == nil {
				if display == ti.display {
					ti.firstCnt++
				} else {
					ti.surfaceCnt = map[string]int{
						ti.display: ti.firstCnt,
						display:    1,
					}
				}
			} else {
				ti.surfaceCnt[display]++
			}
		}
		doc.rawTF[id] += weight
	}

	addTokens := func(doc *itemDoc, text string, weight float64, maxToks int, withBigrams bool) int {
		toks := tokenize(text, maxToks)
		for i, tok := range toks {
			addTerm(doc, "w:"+tok.stem, tok.surface, termWord, weight)
			if withBigrams && i+1 < len(toks) {
				next := toks[i+1]
				if tok.stem != next.stem && !isLabelStopword(tok.surface) && !isLabelStopword(next.surface) {
					bgKey := "bg:" + tok.stem + "_" + next.stem
					bgDisp := tok.surface + " " + next.surface
					addTerm(doc, bgKey, bgDisp, termBigram, weight*1.15)
				}
			}
		}
		return len(toks)
	}

	visualCount := 0
	for i, it := range items {
		doc := &c.docs[i]
		doc.index = i
		doc.item = it
		doc.cellKind = classifyCellKind(it)
		doc.rawTF = make(map[uint32]float64, 32)

		textSignal := 0.0

		// 1. Body text, headings, code fences, inline #tags
		body := it.Body
		if strings.ContainsRune(body, '#') {
			if m := mdHeadingRe.FindStringSubmatch(body); m != nil {
				doc.heading = strings.TrimSpace(m[1])
				n := addTokens(doc, doc.heading, 1.8, 24, true)
				textSignal += float64(n) * 1.4
			}
		}
		// Extract code block language hints
		if strings.Contains(body, "```") {
			for _, cm := range codeFenceRe.FindAllStringSubmatch(body, 4) {
				lang := strings.ToLower(strings.TrimSpace(cm[1]))
				if lang != "" && len(lang) <= 16 {
					addTerm(doc, "w:"+lang, lang, termWord, 2.0)
					textSignal += 2.0
				}
			}
		}
		// Strip URLs before body tokenization (links handled separately)
		cleanBody := body
		if strings.Contains(cleanBody, "](") {
			cleanBody = mdLinkRe.ReplaceAllString(cleanBody, "$1")
		}
		if strings.Contains(cleanBody, "http") {
			cleanBody = urlRe.ReplaceAllString(cleanBody, " ")
		}
		doc.cleanBody = cleanBody
		if n := addTokens(doc, truncateRunes(cleanBody, 2400), 1.0, 180, true); n > 0 {
			textSignal += float64(n)
		}

		// 2. Tags (item tags + attachment tags + inline hashtags) — high weight!
		seenTags := make(map[string]struct{})
		addTag := func(raw string) {
			t := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
			if t == "" || len(t) > 40 {
				return
			}
			if _, dup := seenTags[t]; dup {
				return
			}
			seenTags[t] = struct{}{}
			doc.tags = append(doc.tags, t)
			addTerm(doc, "tag:"+t, t, termTag, 2.6)
			// Also contribute constituent words so tags bridge with untagged notes.
			addTokens(doc, strings.ReplaceAll(strings.ReplaceAll(t, "-", " "), "_", " "), 0.9, 6, false)
			textSignal += 3.0
		}
		for _, tg := range it.Tags {
			addTag(tg.Name)
		}
		if strings.ContainsRune(body, '#') {
			for _, m := range inlineTagRe.FindAllStringSubmatch(body, 12) {
				addTag(m[1])
			}
		}

		// 3. Links (titles, domains, descriptions, article text)
		seenDom := make(map[string]struct{})
		for idx, lk := range it.Links {
			dom := normalizeDomain(lk.Domain)
			if dom == "" && lk.URL != "" {
				if u, err := url.Parse(lk.URL); err == nil {
					dom = normalizeDomain(u.Hostname())
				}
			}
			if dom != "" {
				if _, dup := seenDom[dom]; !dup {
					seenDom[dom] = struct{}{}
					doc.domains = append(doc.domains, dom)
					addTerm(doc, "dom:"+dom, dom, termDomain, 1.9)
					if root := domainRoot(dom); len(root) >= 2 && !isSimilarityStopword(root) {
						addTerm(doc, "w:"+stemWord(root), root, termWord, 1.0)
					}
					textSignal += 2.0
				}
			}
			if lk.Title != "" {
				if idx == 0 {
					doc.primaryLinkTit = strings.TrimSpace(lk.Title)
				}
				n := addTokens(doc, lk.Title, 1.7, 32, true)
				textSignal += float64(n) * 1.3
			}
			if lk.Description != "" {
				n := addTokens(doc, truncateRunes(lk.Description, 600), 1.0, 60, true)
				textSignal += float64(n) * 0.8
			}
			if lk.ArticleText != "" {
				n := addTokens(doc, truncateRunes(lk.ArticleText, 1200), 0.75, 100, false)
				textSignal += float64(n) * 0.5
			}
		}
		// Fallback URLs inside body if unfurl hasn't populated item.Links yet
		if len(it.Links) == 0 && strings.Contains(body, "http") {
			for _, rawURL := range urlRe.FindAllString(body, 4) {
				if u, err := url.Parse(rawURL); err == nil {
					if dom := normalizeDomain(u.Hostname()); dom != "" {
						if _, dup := seenDom[dom]; !dup {
							seenDom[dom] = struct{}{}
							doc.domains = append(doc.domains, dom)
							addTerm(doc, "dom:"+dom, dom, termDomain, 1.7)
							textSignal += 1.5
						}
					}
				}
			}
		}

		// Tab dump metadata tabs
		if doc.cellKind == CellKindTabDump && it.Metadata != nil {
			if rawTabs, ok := it.Metadata["tabs"].([]any); ok {
				for ti, rawTab := range rawTabs {
					if ti >= 24 {
						break
					}
					tm, _ := rawTab.(map[string]any)
					if title, _ := tm["title"].(string); title != "" {
						n := addTokens(doc, title, 0.8, 16, true)
						textSignal += float64(n) * 0.5
					}
					if rawURL, _ := tm["url"].(string); rawURL != "" {
						if u, err := url.Parse(rawURL); err == nil {
							if dom := normalizeDomain(u.Hostname()); dom != "" {
								if _, dup := seenDom[dom]; !dup {
									seenDom[dom] = struct{}{}
									doc.domains = append(doc.domains, dom)
									addTerm(doc, "dom:"+dom, dom, termDomain, 1.2)
								}
							}
						}
					}
				}
			}
		}

		// 4. Attachments (filenames, OCR/transcripts, attachment tags, visual colors/dhash, audio BPM/key/duration)
		var palSumL, palSumA, palSumB, palWeight float64
		for ai, att := range it.Attachments {
			if ai == 0 && att.Filename != "" {
				doc.primaryFile = att.Filename
			}
			for _, tg := range att.Tags {
				addTag(tg.Name)
			}
			if att.Filename != "" {
				stem := strings.TrimSuffix(att.Filename, filepath.Ext(att.Filename))
				if !genericImgRe.MatchString(strings.TrimSpace(stem)) {
					cleanStem := strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(stem)
					n := addTokens(doc, cleanStem, 1.25, 24, true)
					textSignal += float64(n) * 0.9
				}
				if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(att.Filename)), "."); ext != "" && len(ext) <= 8 {
					if att.Kind == "document" || att.Kind == "file" {
						addTerm(doc, "w:"+ext, ext, termWord, 1.1)
					}
				}
			}
			if att.ExtractedText != "" {
				n := addTokens(doc, truncateRunes(att.ExtractedText, 1800), 1.0, 140, true)
				textSignal += float64(n) * 0.8
			}

			// Visual signals (dominant_colors + dhash + screenshot)
			if att.Metadata != nil {
				if isSS, _ := att.Metadata["screenshot"].(bool); isSS {
					doc.isScreenshot = true
				}
				if isSS, _ := att.Metadata["is_screenshot"].(bool); isSS {
					doc.isScreenshot = true
				}
				if !doc.hasDHash {
					for _, key := range []string{"dhash", "phash"} {
						if hStr, ok := att.Metadata[key].(string); ok && len(hStr) == 16 {
							if v, err := strconv.ParseUint(hStr, 16, 64); err == nil {
								doc.dhash = v
								doc.hasDHash = true
								break
							}
						}
					}
				}
				colors := extractHexSlice(att.Metadata["dominant_colors"])
				for ci, hexStr := range colors {
					if ci >= 5 {
						break
					}
					if lc, _, _, _, ok := parseHexColor(hexStr); ok {
						normHex := strings.ToLower(strings.TrimSpace(hexStr))
						if !strings.HasPrefix(normHex, "#") {
							normHex = "#" + normHex
						}
						if doc.dominantHex == "" {
							doc.dominantHex = normHex
						}
						doc.palette = append(doc.palette, lc)
						doc.paletteHex = append(doc.paletteHex, normHex)
						w := 1.0 / float64(ci+1)
						palSumL += lc.l * w
						palSumA += lc.a * w
						palSumB += lc.b * w
						palWeight += w
						famIdx := classifyColorFamily(lc)
						doc.colorHist[famIdx] += w
						addTerm(doc, "col:"+colorFamilies[famIdx].key, colorFamilies[famIdx].label, termColor, 0.85*w)
						if ci == 0 {
							addTerm(doc, "tone:"+colorToneBucket(lc), colorToneBucket(lc), termColor, 0.45)
							addTerm(doc, "sat:"+colorSatBucket(lc), colorSatBucket(lc), termColor, 0.35)
						}
					}
				}
			}

			// Audio signals (BPM, key, duration)
			if strings.EqualFold(att.Kind, "audio") && !doc.audio.hasAudio {
				var dur int64
				if att.DurationMs != nil {
					dur = *att.DurationMs
				}
				doc.audio = extractAudioFeatures(att.Filename, att.Metadata, doc.tags, dur)
				if b := bpmBucket(doc.audio.bpm); b != "" {
					addTerm(doc, "aud:bpm:"+b, b, termAudio, 1.35)
				}
				if doc.audio.key != "" {
					addTerm(doc, "aud:key:"+strings.ToLower(doc.audio.key), doc.audio.key, termAudio, 1.25)
				}
				if db := durationBucket(doc.audio.durationMs); db != "" {
					addTerm(doc, "aud:dur:"+db, db, termAudio, 0.95)
				}
			}
		}

		if palWeight > 0 {
			doc.hasVisual = true
			doc.meanLab = labColor{
				l: palSumL / palWeight,
				a: palSumA / palWeight,
				b: palSumB / palWeight,
			}
			visualCount++
		} else if doc.hasDHash {
			doc.hasVisual = true
			visualCount++
		}

		// 5. Structural metadata: media kind & channel slug
		addTerm(doc, "kind:"+string(doc.cellKind), string(doc.cellKind), termKindTag, 0.75)
		if doc.isScreenshot {
			addTerm(doc, "kind:screenshot", "Screenshots", termKindTag, 0.85)
		}
		if c.multiChannel && it.ChannelSlug != "" {
			slug := strings.ToLower(it.ChannelSlug)
			addTerm(doc, "ch:"+slug, "#"+slug, termChannel, 0.65)
		}

		// Compute textRichness in [0, 1] for adaptive multi-modal blending
		doc.textRichness = 1.0 - math.Exp(-textSignal/6.0)
	}

	c.colorCapable = visualCount >= 2

	// Finalize best display form and document frequency (DF) per term.
	nDocs := float64(len(items))
	for i := range c.docs {
		for tid := range c.docs[i].rawTF {
			c.terms[tid].df++
		}
	}
	for tid := range c.terms {
		ti := &c.terms[tid]
		// Smoothed IDF so terms appearing in every doc still keep minimal weight if needed,
		// while discriminative terms get strong weight.
		if nDocs > 0 {
			ti.idf = math.Log((nDocs+1.0)/(float64(ti.df)+1.0)) + 1.0
		} else {
			ti.idf = 1.0
		}
		// Pick deterministic highest-frequency surface form (tie-broken lexicographically).
		if len(ti.surfaceCnt) > 0 {
			bestSurf := ti.display
			bestCnt := -1
			for surf, cnt := range ti.surfaceCnt {
				if cnt > bestCnt || (cnt == bestCnt && surf < bestSurf) {
					bestCnt = cnt
					bestSurf = surf
				}
			}
			ti.display = bestSurf
		}
	}

	// Build L2-normalized sparse TF-IDF vectors sorted by term ID.
	// Sort BEFORE summing normSq so floating-point accumulation is 100% independent of map order.
	for i := range c.docs {
		doc := &c.docs[i]
		vec := make([]termWeight, 0, len(doc.rawTF))
		for tid, tf := range doc.rawTF {
			if tf <= 0 {
				continue
			}
			// Sublinear TF dampening for repeated words while preserving boosted tags/domains.
			stf := 1.0 + math.Log(tf)
			if tf < 1.0 {
				stf = tf
			}
			w := stf * c.terms[tid].idf
			if w > 0 {
				vec = append(vec, termWeight{id: tid, w: w})
			}
		}
		slices.SortFunc(vec, func(a, b termWeight) int { return cmp.Compare(a.id, b.id) })
		normSq := 0.0
		for _, tw := range vec {
			normSq += tw.w * tw.w
		}
		if normSq > 0 {
			inv := 1.0 / math.Sqrt(normSq)
			for j := range vec {
				vec[j].w *= inv
			}
		}
		doc.vec = vec
	}

	return c
}

func extractHexSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return slices.Clone(s)
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if str, ok := item.(string); ok && str != "" {
				out = append(out, str)
			}
		}
		return out
	default:
		return nil
	}
}
