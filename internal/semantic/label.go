package semantic

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

var specialCasing = map[string]string{
	"ai": "AI", "ui": "UI", "ux": "UX", "api": "API", "cli": "CLI", "tui": "TUI", "gui": "GUI",
	"css": "CSS", "html": "HTML", "sql": "SQL", "sqlite": "SQLite", "json": "JSON", "yaml": "YAML",
	"svg": "SVG", "png": "PNG", "jpg": "JPG", "webp": "WebP", "pdf": "PDF", "ocr": "OCR", "url": "URL",
	"urls": "URLs", "http": "HTTP", "https": "HTTPS", "dns": "DNS", "ssh": "SSH", "lan": "LAN",
	"ios": "iOS", "macos": "macOS", "ipad": "iPad", "iphone": "iPhone", "mac": "Mac",
	"go": "Go", "ts": "TS", "js": "JS", "tsx": "TSX", "jsx": "JSX", "py": "Python", "rust": "Rust",
	"wasm": "Wasm", "webgl": "WebGL", "gpu": "GPU", "cpu": "CPU", "llm": "LLM", "llms": "LLMs",
	"ml": "ML", "dsp": "DSP", "daw": "DAW", "vst": "VST", "vst3": "VST3", "au": "AU", "eq": "EQ",
	"fx": "FX", "bpm": "BPM", "midi": "MIDI", "wav": "WAV", "mp3": "MP3", "flac": "FLAC",
	"3d": "3D", "2d": "2D", "vr": "VR", "ar": "AR", "4k": "4K", "8k": "8K", "hd": "HD",
	"github": "GitHub", "gitlab": "GitLab", "figma": "Figma", "youtube": "YouTube", "reddit": "Reddit",
	"wikipedia": "Wikipedia", "arxiv": "arXiv", "notion": "Notion", "linear": "Linear", "xcode": "Xcode",
	"svelte": "Svelte", "react": "React", "tailwind": "Tailwind", "docker": "Docker", "tailscale": "Tailscale",
	"wzyrm": "wzyrm", "claude": "Claude", "openai": "OpenAI", "gemini": "Gemini", "midjourney": "Midjourney",
	"ableton": "Ableton", "blender": "Blender", "godot": "Godot", "unity": "Unity",
}

func formatLabelWord(w string) string {
	low := strings.ToLower(strings.TrimSpace(w))
	if low == "" {
		return ""
	}
	if s, ok := specialCasing[low]; ok {
		return s
	}
	r, size := utf8.DecodeRuneInString(low)
	if r == utf8.RuneError {
		return low
	}
	return string(unicode.ToUpper(r)) + low[size:]
}

func formatPhrase(phrase string) string {
	clean := strings.NewReplacer("_", " ", "-", " ").Replace(strings.TrimSpace(phrase))
	parts := strings.Fields(clean)
	if len(parts) == 0 {
		return ""
	}
	for i, p := range parts {
		if i > 0 && (p == "and" || p == "of" || p == "for" || p == "in" || p == "on" || p == "to" || p == "with" || p == "&") {
			parts[i] = p
		} else {
			parts[i] = formatLabelWord(p)
		}
	}
	return strings.Join(parts, " ")
}

type labelCandidate struct {
	key        string
	display    string
	rawTerm    string
	kind       termKind
	score      float64
	coverage   int // number of docs in cluster containing this term
	stemTokens []string
}

type topicLabelMeta struct {
	label         string
	summary       string
	terms         []string
	dominantColor string
}

func buildTopicLabels(c *corpus, cr clusterResult, mode Mode) []topicLabelMeta {
	out := make([]topicLabelMeta, cr.k)
	usedLabels := make(map[string]bool, cr.k)

	for t := 0; t < cr.k; t++ {
		members := cr.members[t]
		mCount := len(members)
		if mCount == 0 {
			out[t] = topicLabelMeta{label: fmt.Sprintf("Topic %d", t+1), terms: []string{}}
			continue
		}

		// Compute visual palette summary for this cluster.
		var sumL, sumA, sumB float64
		var hist [12]float64
		visCount := 0
		for _, idx := range members {
			d := &c.docs[idx]
			if d.hasVisual && len(d.palette) > 0 {
				visCount++
				sumL += d.meanLab.l
				sumA += d.meanLab.a
				sumB += d.meanLab.b
				for fi := range hist {
					hist[fi] += d.colorHist[fi]
				}
			}
		}
		var meanLab labColor
		var domHex string
		if visCount > 0 {
			meanLab = labColor{
				l: sumL / float64(visCount),
				a: sumA / float64(visCount),
				b: sumB / float64(visCount),
			}
			// Pick representative real hex color from member closest to cluster meanLab.
			if mode == ModeColor || float64(visCount) >= float64(mCount)*0.4 {
				bestDist := math.Inf(1)
				for _, idx := range members {
					d := &c.docs[idx]
					if d.hasVisual && len(d.palette) > 0 && d.dominantHex != "" {
						if dist := d.palette[0].distance(meanLab); dist < bestDist {
							bestDist = dist
							domHex = d.dominantHex
						}
					}
				}
			}
		}

		// Gather candidate terms with discriminative c-TF-IDF scores inside cluster t.
		cands := rankClusterCandidates(c, cr, t)

		// Extract top 3-6 crisp terms for topic chips/metadata.
		terms := pickTopTerms(cands, 5)

		if mode == ModeColor && c.colorCapable {
			lbl, summ := colorClusterLabel(meanLab, hist, visCount > 0)
			if usedLabels[strings.ToLower(lbl)] {
				// Disambiguate duplicate color labels with tone/sat or secondary semantic term.
				if visCount > 0 {
					tone := colorToneBucket(meanLab)
					prefix := map[string]string{"dark": "Deep", "bright": "Light", "mid": "Muted"}[tone]
					alt := prefix + " " + strings.Split(lbl, " ")[0]
					if !usedLabels[strings.ToLower(alt)] {
						lbl = alt
					} else if len(terms) > 0 && !usedLabels[strings.ToLower(lbl+" · "+terms[0])] {
						lbl = strings.Split(lbl, " ")[0] + " " + formatLabelWord(terms[0])
					} else {
						lbl = fmt.Sprintf("%s %d", strings.Split(lbl, " ")[0], t+1)
					}
				} else {
					lbl = fmt.Sprintf("%s %d", lbl, t+1)
				}
			}
			usedLabels[strings.ToLower(lbl)] = true

			// For color mode, lead `terms` with perceptual color descriptors + semantic terms.
			colorTerms := make([]string, 0, 5)
			if visCount > 0 {
				// Top 2 color family names
				type cfPair struct {
					idx int
					val float64
				}
				var pairs []cfPair
				for fi, v := range hist {
					if v > 0 {
						pairs = append(pairs, cfPair{fi, v})
					}
				}
				slices.SortFunc(pairs, func(a, b cfPair) int {
					if c := cmp.Compare(b.val, a.val); c != 0 {
						return c
					}
					return cmp.Compare(a.idx, b.idx)
				})
				for i := 0; i < min(2, len(pairs)); i++ {
					colorTerms = append(colorTerms, colorFamilies[pairs[i].idx].key)
				}
				colorTerms = append(colorTerms, colorToneBucket(meanLab))
			}
			for _, tm := range terms {
				if len(colorTerms) >= 5 {
					break
				}
				if !containsFold(colorTerms, tm) {
					colorTerms = append(colorTerms, tm)
				}
			}
			out[t] = topicLabelMeta{
				label:         lbl,
				summary:       summ,
				terms:         colorTerms,
				dominantColor: domHex,
			}
			continue
		}

		// Semantic mode: choose crisp 1-3 word title from top discriminative candidates.
		lbl := chooseSemanticTopicTitle(c, members, cands, visCount, meanLab, hist, usedLabels, t)
		usedLabels[strings.ToLower(lbl)] = true
		summ := buildSemanticTopicSummary(c, members, lbl, terms, visCount, meanLab, hist)
		out[t] = topicLabelMeta{
			label:         lbl,
			summary:       summ,
			terms:         terms,
			dominantColor: domHex,
		}
	}
	return out
}

func rankClusterCandidates(c *corpus, cr clusterResult, topicIdx int) []labelCandidate {
	members := cr.members[topicIdx]
	mCount := float64(len(members))
	totalDocs := float64(len(c.docs))

	inClusterTF := make(map[uint32]float64, len(members)*8)
	inClusterDF := make(map[uint32]int, len(members)*8)
	for _, idx := range members {
		for tid, tf := range c.docs[idx].rawTF {
			inClusterTF[tid] += math.Min(tf, 4.0)
			inClusterDF[tid]++
		}
	}

	cands := make([]labelCandidate, 0, len(inClusterDF))
	for tid, cDF := range inClusterDF {
		ti := c.terms[tid]
		// Skip internal channel/tone/sat tags as primary labels unless needed.
		if ti.kind == termChannel || ti.kind == termKindTag || ti.kind == termColor || ti.kind == termAudio {
			continue
		}
		disp := strings.TrimSpace(ti.display)
		if disp == "" {
			continue
		}
		// Reject stopwords and filler words from labels.
		if ti.kind == termWord && isLabelStopword(strings.ToLower(disp)) {
			continue
		}
		if ti.kind == termBigram {
			parts := strings.Fields(strings.ToLower(disp))
			if len(parts) != 2 || isLabelStopword(parts[0]) || isLabelStopword(parts[1]) {
				continue
			}
		}

		// Discriminative lift: fraction of cluster docs with term vs fraction of outside docs with term.
		inFrac := float64(cDF) / mCount
		outDF := float64(ti.df - cDF)
		outDocs := math.Max(1.0, totalDocs-mCount)
		outFrac := outDF / outDocs
		lift := (inFrac + 0.08) / (outFrac + 0.08)

		// Coverage bonus: terms shared across multiple items in the cluster beat single-item flukes.
		covWeight := float64(cDF)
		if cDF == 1 && len(members) >= 3 {
			covWeight = 0.45
		}

		kindBoost := 1.0
		var formatted string
		var stemToks []string
		switch ti.kind {
		case termTag:
			kindBoost = 1.65
			formatted = formatPhrase(disp)
			for _, w := range strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(strings.ToLower(disp))) {
				stemToks = append(stemToks, stemWord(w))
			}
		case termBigram:
			// Bigrams are awesome 2-word topic titles when shared by >=2 items!
			if cDF >= 2 || len(members) <= 2 {
				kindBoost = 1.45
			} else {
				kindBoost = 0.85
			}
			formatted = formatPhrase(disp)
			for _, w := range strings.Fields(strings.ToLower(disp)) {
				stemToks = append(stemToks, stemWord(w))
			}
		case termDomain:
			kindBoost = 1.30
			root := domainRoot(disp)
			if root != "" {
				formatted = formatLabelWord(root)
				stemToks = []string{stemWord(root)}
			} else {
				formatted = disp
				stemToks = []string{disp}
			}
		default:
			formatted = formatLabelWord(disp)
			stemToks = []string{stemWord(strings.ToLower(disp))}
		}

		if formatted == "" || utf8.RuneCountInString(formatted) > 28 {
			continue
		}

		avgTF := inClusterTF[tid] / mCount
		score := math.Round(kindBoost*covWeight*math.Log1p(lift)*(0.6+0.4*avgTF)*ti.idf*1e9) / 1e9
		cands = append(cands, labelCandidate{
			key:        ti.key,
			display:    formatted,
			rawTerm:    disp,
			kind:       ti.kind,
			score:      score,
			coverage:   cDF,
			stemTokens: stemToks,
		})
	}

	slices.SortFunc(cands, func(a, b labelCandidate) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		if c := cmp.Compare(a.display, b.display); c != 0 {
			return c
		}
		return cmp.Compare(a.key, b.key)
	})
	return cands
}

func stemsOverlap(a, b []string) bool {
	for _, sa := range a {
		for _, sb := range b {
			if sa == sb {
				return true
			}
		}
	}
	return false
}

func pickTopTerms(cands []labelCandidate, limit int) []string {
	out := make([]string, 0, limit)
	var usedStems [][]string
	for _, cand := range cands {
		if len(out) >= limit {
			break
		}
		dup := false
		for _, prev := range usedStems {
			if stemsOverlap(prev, cand.stemTokens) {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		out = append(out, cand.display)
		usedStems = append(usedStems, cand.stemTokens)
	}
	return out
}

func chooseSemanticTopicTitle(c *corpus, members []int, cands []labelCandidate, visCount int, meanLab labColor, hist [12]float64, usedLabels map[string]bool, topicIdx int) string {
	// If visual-dominant cluster with very low text signal, use crisp visual/palette title.
	avgText := 0.0
	for _, idx := range members {
		avgText += c.docs[idx].textRichness
	}
	avgText /= float64(max(1, len(members)))
	if visCount > 0 && float64(visCount) >= float64(len(members))*0.7 && avgText < 0.25 {
		lbl, _ := colorClusterLabel(meanLab, hist, true)
		if !usedLabels[strings.ToLower(lbl)] {
			return lbl
		}
	}

	// Prefer a strong top candidate (tag, bigram, domain, or paired top 2 distinct terms).
	if len(cands) > 0 {
		first := cands[0]
		// If first is a clean 2-word bigram/tag or overwhelmingly dominant single term, use it directly.
		if !usedLabels[strings.ToLower(first.display)] {
			words := strings.Fields(first.display)
			if len(words) >= 2 && len(words) <= 3 {
				return first.display
			}
			// Check if a strong distinct second single-word term makes a crisp "A & B" pair
			// when first covers < 70% of cluster (e.g. "Code & Tools", "Mac & iPhone").
			if len(members) >= 3 && float64(first.coverage) < float64(len(members))*0.75 {
				for _, sec := range cands[1:] {
					if sec.score < first.score*0.52 {
						break
					}
					if stemsOverlap(first.stemTokens, sec.stemTokens) {
						continue
					}
					if len(strings.Fields(sec.display)) == 1 {
						pair := first.display + " & " + sec.display
						if !usedLabels[strings.ToLower(pair)] && utf8.RuneCountInString(pair) <= 24 {
							return pair
						}
					}
				}
			}
			return first.display
		}

		// First label already taken: combine with next distinct term or try next candidate.
		for _, sec := range cands[1:] {
			if !stemsOverlap(first.stemTokens, sec.stemTokens) && len(strings.Fields(first.display)) == 1 && len(strings.Fields(sec.display)) == 1 {
				pair := first.display + " & " + sec.display
				if !usedLabels[strings.ToLower(pair)] && utf8.RuneCountInString(pair) <= 26 {
					return pair
				}
			}
			if !usedLabels[strings.ToLower(sec.display)] {
				return sec.display
			}
		}
	}

	// Fallback to dominant media kind or channel name.
	kindCounts := make(map[CellKind]int)
	for _, idx := range members {
		kindCounts[c.docs[idx].cellKind]++
	}
	bestKind := CellKindNote
	bestK := 0
	for k, cnt := range kindCounts {
		if cnt > bestK || (cnt == bestK && k < bestKind) {
			bestK = cnt
			bestKind = k
		}
	}
	fallbackNames := map[CellKind]string{
		CellKindImage:   "Visuals",
		CellKindVideo:   "Videos",
		CellKindAudio:   "Audio Clips",
		CellKindLink:    "Bookmarks",
		CellKindCode:    "Code Snippets",
		CellKindFile:    "Documents",
		CellKindTabDump: "Tab Dumps",
		CellKindNote:    "General Notes",
	}
	base := fallbackNames[bestKind]
	if base == "" {
		base = "Notes"
	}
	if !usedLabels[strings.ToLower(base)] {
		return base
	}
	return fmt.Sprintf("%s %d", base, topicIdx+1)
}

func buildSemanticTopicSummary(c *corpus, members []int, label string, terms []string, visCount int, meanLab labColor, hist [12]float64) string {
	n := len(members)
	kindCounts := make(map[CellKind]int)
	for _, idx := range members {
		kindCounts[c.docs[idx].cellKind]++
	}
	dominantKind := CellKindNote
	dominantCnt := 0
	for k, cnt := range kindCounts {
		if cnt > dominantCnt || (cnt == dominantCnt && k < dominantKind) {
			dominantCnt = cnt
			dominantKind = k
		}
	}
	kindNoun := func(k CellKind, count int) string {
		singular := map[CellKind]string{
			CellKindNote: "note", CellKindCode: "code snippet", CellKindImage: "image",
			CellKindVideo: "video", CellKindAudio: "audio clip", CellKindLink: "link",
			CellKindFile: "file", CellKindTabDump: "tab dump",
		}[k]
		if singular == "" {
			singular = "item"
		}
		if count == 1 {
			return singular
		}
		return singular + "s"
	}

	noun := "items"
	if n == 1 {
		noun = kindNoun(dominantKind, 1)
	} else if float64(dominantCnt) >= float64(n)*0.65 {
		noun = kindNoun(dominantKind, n)
	}

	// Build clean list of up to 3 descriptive themes not literally equal to the label.
	var highlights []string
	lowLabel := strings.ToLower(label)
	for _, tm := range terms {
		if strings.ToLower(tm) == lowLabel {
			continue
		}
		highlights = append(highlights, tm)
		if len(highlights) == 3 {
			break
		}
	}

	if len(highlights) >= 2 {
		return fmt.Sprintf("%d %s centered on %s and %s.", n, noun, strings.Join(highlights[:len(highlights)-1], ", "), highlights[len(highlights)-1])
	}
	if len(highlights) == 1 {
		return fmt.Sprintf("%d %s focused on %s and %s.", n, noun, label, highlights[0])
	}
	if visCount > 0 && float64(visCount) >= float64(n)*0.6 {
		fam := colorFamilies[classifyColorFamily(meanLab)].label
		return fmt.Sprintf("%d %s grouped by %s tones and visual similarity.", n, noun, strings.ToLower(fam))
	}
	return fmt.Sprintf("%d %s clustered around %s.", n, noun, label)
}

var mdDecorRe = regexp.MustCompile("(?m)^#{1,6}\\s+|^>\\s?|^[-*+]\\s+|`{1,3}[^`\\n]*`{1,3}|\\*\\*|__|~~")

func cleanPlainText(raw string) string {
	if raw == "" {
		return ""
	}
	s := raw
	if strings.Contains(s, "```") {
		s = codeFenceRe.ReplaceAllString(s, " $2 ")
	}
	if strings.Contains(s, "](") {
		s = mdLinkRe.ReplaceAllString(s, "$1")
	}
	if strings.Contains(s, "http") {
		s = urlRe.ReplaceAllString(s, " ")
	}
	if strings.ContainsAny(s, "#>*_`~-+") {
		s = mdDecorRe.ReplaceAllString(s, " ")
		s = strings.ReplaceAll(s, "`", " ")
	}
	return strings.Join(strings.Fields(s), " ")
}

func trimToWordBoundary(s string, maxChars int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	runes := []rune(s)
	cut := maxChars - 1
	if cut < 1 {
		return string(runes[:maxChars])
	}
	// Walk back to a clean word boundary if within last 25% of target length.
	for i := cut; i > maxChars*3/4; i-- {
		if unicode.IsSpace(runes[i]) {
			cut = i
			break
		}
	}
	trimmed := strings.TrimRightFunc(string(runes[:cut]), func(r rune) bool {
		return unicode.IsSpace(r) || r == ',' || r == ';' || r == ':' || r == '-'
	})
	return trimmed + "…"
}

// buildCellCopy computes crisp short cell headline (1-3 words), fuller title (<=72 chars),
// and clean plain-text excerpt (<=240 chars) for an item.
func buildCellCopy(c *corpus, doc *itemDoc) (shortTitle, fullTitle, excerpt string) {
	// 1. Clean excerpt (<= 240 chars).
	plainBody := cleanPlainText(doc.item.Body)
	switch {
	case plainBody != "":
		excerpt = trimToWordBoundary(plainBody, 240)
	case len(doc.item.Links) > 0 && strings.TrimSpace(doc.item.Links[0].Description) != "":
		excerpt = trimToWordBoundary(cleanPlainText(doc.item.Links[0].Description), 240)
	case len(doc.item.Links) > 0 && strings.TrimSpace(doc.item.Links[0].ArticleText) != "":
		excerpt = trimToWordBoundary(cleanPlainText(doc.item.Links[0].ArticleText), 240)
	case len(doc.item.Attachments) > 0 && strings.TrimSpace(doc.item.Attachments[0].ExtractedText) != "":
		excerpt = trimToWordBoundary(cleanPlainText(doc.item.Attachments[0].ExtractedText), 240)
	case len(doc.item.Links) > 0:
		lk := doc.item.Links[0]
		if lk.Title != "" && lk.Domain != "" {
			excerpt = trimToWordBoundary(lk.Title+" — "+lk.Domain, 240)
		} else {
			excerpt = trimToWordBoundary(lk.URL, 240)
		}
	case len(doc.item.Attachments) > 0:
		att := doc.item.Attachments[0]
		parts := []string{att.Filename}
		if doc.audio.bpm > 0 {
			parts = append(parts, fmt.Sprintf("%.0f BPM", doc.audio.bpm))
		}
		if doc.audio.key != "" {
			parts = append(parts, doc.audio.key)
		}
		if att.Width != nil && att.Height != nil && *att.Width > 0 && *att.Height > 0 {
			parts = append(parts, fmt.Sprintf("%dx%d", *att.Width, *att.Height))
		}
		excerpt = trimToWordBoundary(strings.Join(parts, " · "), 240)
	}

	// 2. Full title (<= 72 chars) for Detail Card and Related Items list.
	switch {
	case doc.heading != "":
		fullTitle = trimToWordBoundary(cleanPlainText(doc.heading), 72)
	case doc.primaryLinkTit != "":
		fullTitle = trimToWordBoundary(cleanPlainText(doc.primaryLinkTit), 72)
	case plainBody != "":
		// Use first line or first sentence of body.
		firstLine := firstMeaningfulLine(doc.item.Body)
		if firstLine == "" {
			firstLine = plainBody
		}
		fullTitle = trimToWordBoundary(firstLine, 72)
	case doc.primaryFile != "":
		stem := strings.TrimSuffix(doc.primaryFile, filepath.Ext(doc.primaryFile))
		cleanStem := strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(stem))
		if cleanStem != "" && !genericImgRe.MatchString(stem) {
			fullTitle = trimToWordBoundary(formatPhrase(cleanStem), 72)
		} else {
			fullTitle = trimToWordBoundary(doc.primaryFile, 72)
		}
	case len(doc.tags) > 0:
		fullTitle = formatPhrase(doc.tags[0])
	default:
		fullTitle = defaultKindLabel(doc.cellKind)
	}

	// 3. Crisp short headline (1-3 words) for 1x/2x grid tile.
	shortTitle = buildShortCellTitle(c, doc, fullTitle)
	return shortTitle, fullTitle, excerpt
}

func firstMeaningfulLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		clean := cleanPlainText(line)
		if clean != "" {
			return clean
		}
	}
	return ""
}

func buildShortCellTitle(c *corpus, doc *itemDoc, fullTitle string) string {
	// If markdown heading is already 1-3 crisp words, use it!
	if doc.heading != "" {
		clean := cleanPlainText(doc.heading)
		words := strings.Fields(clean)
		if len(words) >= 1 && len(words) <= 3 && utf8.RuneCountInString(clean) <= 22 {
			return clean
		}
	}

	// If media-primary with a meaningful (non-generic) filename, take first 1-2 clean words.
	if doc.primaryFile != "" && (doc.cellKind == CellKindImage || doc.cellKind == CellKindVideo || doc.cellKind == CellKindAudio || doc.cellKind == CellKindFile) && doc.heading == "" && doc.cleanBody == "" {
		stem := strings.TrimSuffix(doc.primaryFile, filepath.Ext(doc.primaryFile))
		if !genericImgRe.MatchString(strings.TrimSpace(stem)) {
			words := meaningfulWords(strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(stem), 2)
			if len(words) > 0 {
				return strings.Join(words, " ")
			}
		}
	}

	// Pick top 1-2 highest-IDF salient terms present in this item (preferring tags, bigrams, or early salient words).
	type scoredTerm struct {
		display string
		score   float64
		words   int
	}
	var best []scoredTerm
	for _, tw := range doc.vec {
		ti := c.terms[tw.id]
		if ti.kind == termKindTag || ti.kind == termChannel || ti.kind == termColor || ti.kind == termAudio {
			continue
		}
		disp := strings.TrimSpace(ti.display)
		if disp == "" {
			continue
		}
		if ti.kind == termWord && isLabelStopword(strings.ToLower(disp)) {
			continue
		}
		if ti.kind == termBigram {
			parts := strings.Fields(strings.ToLower(disp))
			if len(parts) != 2 || isLabelStopword(parts[0]) || isLabelStopword(parts[1]) {
				continue
			}
		}
		sc := tw.w
		var fmtDisp string
		switch ti.kind {
		case termBigram:
			sc *= 1.15
			fmtDisp = formatPhrase(disp)
		case termTag:
			sc *= 1.05
			fmtDisp = formatPhrase(disp)
		case termDomain:
			root := domainRoot(disp)
			if root == "" {
				continue
			}
			sc *= 0.90
			fmtDisp = formatLabelWord(root)
		default:
			fmtDisp = formatLabelWord(disp)
		}
		wc := len(strings.Fields(fmtDisp))
		if wc >= 1 && wc <= 3 && utf8.RuneCountInString(fmtDisp) <= 20 {
			best = append(best, scoredTerm{display: fmtDisp, score: math.Round(sc*1e9) / 1e9, words: wc})
		}
	}
	slices.SortFunc(best, func(a, b scoredTerm) int {
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return cmp.Compare(a.display, b.display)
	})

	if len(best) > 0 {
		top := best[0]
		if top.words >= 2 {
			return top.display
		}
		// If fullTitle starts with a clean 1-2 word meaningful phrase, prefer natural phrasing;
		// otherwise pair top salient term or return crisp 1-word title!
		if len(best) >= 2 && best[1].words == 1 && best[1].score >= top.score*0.80 {
			if stemWord(strings.ToLower(top.display)) != stemWord(strings.ToLower(best[1].display)) {
				cand := top.display + " " + best[1].display
				if utf8.RuneCountInString(cand) <= 20 {
					return cand
				}
			}
		}
		return top.display
	}

	// Fallback: first 2 meaningful words from fullTitle.
	if words := meaningfulWords(fullTitle, 2); len(words) > 0 {
		return strings.Join(words, " ")
	}
	if fullTitle != "" {
		return trimToWordBoundary(fullTitle, 18)
	}
	return defaultKindLabel(doc.cellKind)
}

func meaningfulWords(s string, maxWords int) []string {
	var out []string
	for _, raw := range strings.Fields(s) {
		clean := strings.TrimFunc(raw, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		if clean == "" || utf8.RuneCountInString(clean) > 18 {
			continue
		}
		low := strings.ToLower(clean)
		if isLabelStopword(low) || isHexOrUUID(low) {
			continue
		}
		out = append(out, formatLabelWord(clean))
		if len(out) >= maxWords {
			break
		}
	}
	return out
}

func defaultKindLabel(k CellKind) string {
	switch k {
	case CellKindImage:
		return "Image"
	case CellKindVideo:
		return "Video"
	case CellKindAudio:
		return "Audio"
	case CellKindLink:
		return "Link"
	case CellKindCode:
		return "Code"
	case CellKindFile:
		return "File"
	case CellKindTabDump:
		return "Tab Dump"
	default:
		return "Note"
	}
}

func containsFold(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}
