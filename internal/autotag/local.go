package autotag

import (
	"context"
	"math"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/user1303836/wzyrm/internal/db"
)

const (
	localTaggerPriority  = 10
	tfidfMinDocsPerTag   = 2
	tfidfCosineThreshold = 0.26
	readingMinArticleLen = 1500
	sampleMaxDurationMs  = 15000
)

type LocalTagger struct{}

func NewLocalTagger() *LocalTagger {
	return &LocalTagger{}
}

func (l *LocalTagger) Name() string  { return "local" }
func (l *LocalTagger) Priority() int { return localTaggerPriority }

func (l *LocalTagger) Suggest(ctx context.Context, in Input) ([]Suggestion, error) {
	if in.Item == nil {
		return nil, nil
	}

	rawText := buildItemText(in)
	tokens := tokenizeText(rawText)
	tokenSet := make(map[string]bool, len(tokens))
	stemSet := make(map[string]bool, len(tokens))
	for _, tok := range tokens {
		tokenSet[tok] = true
		if st := lightStem(tok); st != "" {
			stemSet[st] = true
		}
	}

	best := make(map[string]Suggestion)
	add := func(tag string, score float64, reason string) {
		norm := normalizeTagName(tag)
		if norm == "" || isBlockedTag(norm) {
			return
		}
		if prev, ok := best[norm]; !ok || score > prev.Score {
			best[norm] = Suggestion{Tag: norm, Score: score, Reason: reason}
		}
	}

	// Signal 1: Exact / stem word-boundary match against the user's existing manual vocabulary.
	if len(in.UserVocabulary) > 0 && len(tokens) > 0 {
		lowerJoined := " " + strings.Join(tokens, " ") + " "
		for _, rawTag := range in.UserVocabulary {
			tag := normalizeTagName(rawTag)
			if len(tag) < 3 || isBlockedTag(tag) {
				continue
			}
			parts := splitTagParts(tag)
			if len(parts) == 1 {
				w := parts[0]
				if tokenSet[w] {
					add(tag, 0.90, "vocabulary-exact")
				} else if st := lightStem(w); len(st) >= 3 && stemSet[st] {
					add(tag, 0.78, "vocabulary-stem")
				}
			} else if len(parts) > 1 {
				phrase := " " + strings.Join(parts, " ") + " "
				if strings.Contains(lowerJoined, phrase) {
					add(tag, 0.92, "vocabulary-phrase")
				}
			}
		}
	}

	// Signal 2: Pure-Go TF-IDF nearest-centroid cosine similarity against user's manually-tagged corpus.
	if len(in.TaggedCorpus) >= tfidfMinDocsPerTag && len(tokens) > 0 {
		for tag, sim := range scoreTFIDFCentroids(tokens, in.TaggedCorpus) {
			if sim >= tfidfCosineThreshold {
				// Scale cosine similarity into [0.70, 0.88] so strong corpus matches rank cleanly alongside curated rules.
				scaled := 0.70 + math.Min(0.18, (sim-tfidfCosineThreshold)*0.5)
				add(tag, scaled, "tfidf-centroid")
			}
		}
	}

	// Signal 3: Tight curated structural rules (skipped when vocabulary_only is enabled).
	if !in.VocabularyOnly {
		applyCuratedRules(in, add)
	}

	out := make([]Suggestion, 0, len(best))
	for _, s := range best {
		out = append(out, s)
	}
	return out, nil
}

var (
	screenshotFileRe = regexp.MustCompile(`(?i)^(screenshot|screen[\s_-]?shot|cleanshot|capture|snip)`)
	audioLoopRe      = regexp.MustCompile(`(?i)(^|[^a-z0-9])(loop|loops|\d{2,3}\s*bpm|bpm)([^a-z0-9]|$)`)
	audioStemRe      = regexp.MustCompile(`(?i)(^|[^a-z0-9])(stem|stems)([^a-z0-9]|$)`)
	audioBounceRe    = regexp.MustCompile(`(?i)(^|[^a-z0-9])(bounce|mixdown)([^a-z0-9]|$)`)
)

var curatedDomainTags = map[string]string{
	"github.com":            "dev",
	"gitlab.com":            "dev",
	"crates.io":             "dev",
	"pkg.go.dev":            "dev",
	"news.ycombinator.com":  "dev",
	"stackoverflow.com":     "dev",
	"docs.rs":               "dev",
	"developer.mozilla.org": "dev",
	"figma.com":             "design",
	"dribbble.com":          "design",
	"are.na":                "design",
	"behance.net":           "design",
	"layers.to":             "design",
	"cosmos.so":             "design",
	"mobbin.com":            "design",
	"soundcloud.com":        "music",
	"bandcamp.com":          "music",
	"discogs.com":           "music",
	"rateyourmusic.com":     "music",
	"arxiv.org":             "paper",
	"scholar.google.com":    "paper",
	"openreview.net":        "paper",
	"semanticscholar.org":   "paper",
}

func applyCuratedRules(in Input, add func(tag string, score float64, reason string)) {
	for _, l := range in.Item.Links {
		dom := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(l.Domain)), "www.")
		if dom == "" {
			continue
		}
		for matchDom, tag := range curatedDomainTags {
			if dom == matchDom || strings.HasSuffix(dom, "."+matchDom) {
				add(tag, 0.72, "domain")
				break
			}
		}
	}

	for _, at := range in.ArticleTexts {
		if len(strings.TrimSpace(at)) >= readingMinArticleLen {
			add("reading", 0.68, "article-length")
			break
		}
	}

	for _, att := range in.Item.Attachments {
		base := filepath.Base(att.Filename)
		if att.Kind == "image" && screenshotFileRe.MatchString(base) {
			add("screenshot", 0.74, "filename-screenshot")
		}
		if att.Kind == "audio" {
			stemName := strings.TrimSuffix(base, filepath.Ext(base))
			switch {
			case audioLoopRe.MatchString(stemName):
				add("loop", 0.73, "filename-audio")
			case audioStemRe.MatchString(stemName):
				add("stem", 0.73, "filename-audio")
			case audioBounceRe.MatchString(stemName):
				add("bounce", 0.73, "filename-audio")
			case att.DurationMs != nil && *att.DurationMs > 0 && *att.DurationMs <= sampleMaxDurationMs:
				add("sample", 0.66, "short-audio")
			}
		}
	}
}

func buildItemText(in Input) string {
	var b strings.Builder
	write := func(s string) {
		if s != "" {
			b.WriteString(s)
			b.WriteByte(' ')
		}
	}
	write(db.MessageProse(in.Item.Body))
	for _, att := range in.Item.Attachments {
		fn := strings.TrimSuffix(filepath.Base(att.Filename), filepath.Ext(att.Filename))
		fn = strings.NewReplacer("_", " ", "-", " ", ".", " ").Replace(fn)
		write(fn)
		write(att.ExtractedText)
	}
	for _, l := range in.Item.Links {
		write(l.Domain)
		write(l.Title)
		write(l.Description)
	}
	for _, at := range in.ArticleTexts {
		write(at)
	}
	return b.String()
}

func scoreTFIDFCentroids(queryTokens []string, corpus []CorpusDoc) map[string]float64 {
	docCount := len(corpus)
	df := make(map[string]int, 512)
	tagDocs := make(map[string][]map[string]float64)
	tagCounts := make(map[string]int)

	docTokenMaps := make([]map[string]int, docCount)
	for i, doc := range corpus {
		toks := tokenizeText(doc.Text)
		if len(toks) == 0 {
			continue
		}
		tf := make(map[string]int, len(toks))
		for _, tok := range toks {
			tf[tok]++
		}
		for tok := range tf {
			df[tok]++
		}
		docTokenMaps[i] = tf
		for _, rawTag := range doc.Tags {
			if norm := normalizeTagName(rawTag); norm != "" && !isBlockedTag(norm) {
				tagCounts[norm]++
			}
		}
	}

	idf := func(tok string) float64 {
		return math.Log(float64(docCount+1)/float64(df[tok]+1)) + 1.0
	}

	for i, doc := range corpus {
		tf := docTokenMaps[i]
		if len(tf) == 0 {
			continue
		}
		vec := makeUnitTFIDF(tf, idf)
		if len(vec) == 0 {
			continue
		}
		for _, rawTag := range doc.Tags {
			norm := normalizeTagName(rawTag)
			if norm == "" || tagCounts[norm] < tfidfMinDocsPerTag {
				continue
			}
			tagDocs[norm] = append(tagDocs[norm], vec)
		}
	}

	if len(tagDocs) == 0 {
		return nil
	}

	qtf := make(map[string]int, len(queryTokens))
	for _, tok := range queryTokens {
		qtf[tok]++
	}
	qVec := makeUnitTFIDF(qtf, idf)
	if len(qVec) == 0 {
		return nil
	}

	scores := make(map[string]float64, len(tagDocs))
	for tag, vecs := range tagDocs {
		if len(vecs) < tfidfMinDocsPerTag {
			continue
		}
		centroid := make(map[string]float64)
		for _, v := range vecs {
			for tok, w := range v {
				centroid[tok] += w
			}
		}
		var normSq float64
		for _, w := range centroid {
			normSq += w * w
		}
		if normSq <= 0 {
			continue
		}
		invNorm := 1.0 / math.Sqrt(normSq)

		var dot float64
		for tok, qw := range qVec {
			if cw, ok := centroid[tok]; ok {
				dot += qw * (cw * invNorm)
			}
		}
		if dot > 0 {
			scores[tag] = dot
		}
	}
	return scores
}

func makeUnitTFIDF(tf map[string]int, idf func(string) float64) map[string]float64 {
	vec := make(map[string]float64, len(tf))
	var normSq float64
	for tok, cnt := range tf {
		w := (1.0 + math.Log(float64(cnt))) * idf(tok)
		vec[tok] = w
		normSq += w * w
	}
	if normSq <= 0 {
		return nil
	}
	inv := 1.0 / math.Sqrt(normSq)
	for tok := range vec {
		vec[tok] *= inv
	}
	return vec
}

func splitTagParts(tag string) []string {
	raw := strings.FieldsFunc(tag, func(r rune) bool {
		return r == '-' || r == '_'
	})
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func tokenizeText(s string) []string {
	s = strings.ToLower(s)
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		tok := cur.String()
		cur.Reset()
		if len(tok) < 2 || len(tok) > 40 || stopWords[tok] || isAllDigits(tok) {
			return
		}
		out = append(out, tok)
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return out
}

func lightStem(w string) string {
	if len(w) < 4 {
		return w
	}
	switch {
	case len(w) > 5 && strings.HasSuffix(w, "ies"):
		return w[:len(w)-3] + "y"
	case len(w) > 5 && strings.HasSuffix(w, "ing"):
		return w[:len(w)-3]
	case len(w) > 4 && strings.HasSuffix(w, "es") && !strings.HasSuffix(w, "ses"):
		return w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss"):
		return w[:len(w)-1]
	default:
		return w
	}
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}

var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "that": true, "this": true, "with": true, "from": true,
	"are": true, "was": true, "were": true, "have": true, "has": true, "had": true, "not": true,
	"but": true, "you": true, "your": true, "all": true, "can": true, "her": true, "his": true,
	"one": true, "our": true, "out": true, "about": true, "into": true, "just": true, "like": true,
	"more": true, "also": true, "when": true, "what": true, "how": true, "why": true, "who": true,
	"will": true, "would": true, "could": true, "should": true, "there": true, "their": true,
	"they": true, "them": true, "then": true, "than": true, "been": true, "being": true, "some": true,
	"very": true, "here": true, "http": true, "https": true, "www": true, "com": true, "org": true,
	"net": true, "html": true, "php": true, "index": true, "check": true, "page": true,
}
