package semantic

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

type audioFeatures struct {
	hasAudio   bool
	bpm        float64
	key        string
	camelotNum int  // 1..12, 0 if unknown
	camelotMin bool // true = A (minor), false = B (major)
	durationMs int64
}

var (
	keyPattern    = regexp.MustCompile(`(?i)^([a-g])([#b♭♯]?)\s*(m|major|maj|minor|min)?$`)
	filenameTempo = regexp.MustCompile(`(?i)(?:^|[\s_([\-])(?:(\d{2,3}(?:\.\d+)?)[ _-]*bpm|bpm[ _-]*(\d{2,3}(?:\.\d+)?))(?:$|[\s_)\]\-])`)
	filenameTokRe = regexp.MustCompile(`[^\s_()[\]{}\-]+`)
	namedKeyRe    = regexp.MustCompile(`^(?:[A-G][#b♭♯]?[mM]|[A-Ga-g][#b♭♯]?(?:[Mm]in(?:or)?|[Mm]aj(?:or)?))$`)
	plainKeyRe    = regexp.MustCompile(`^[A-G][#b♭♯]?$`)
	loopTempoRe   = regexp.MustCompile(`(?i)(?:^|[\s_-])(?:loop|break|beat)s?[\s_-]+(\d{2,3})$`)
	tagTempoRe    = regexp.MustCompile(`(?i)^(?:bpm[:=_ -]*([0-9.]+)|([0-9.]+)\s*bpm)$`)
	tagKeyRe      = regexp.MustCompile(`(?i)^key[:=_ -]+(.+)$`)
)

func normalizeMusicalKey(value string) string {
	m := keyPattern.FindStringSubmatch(strings.TrimSpace(value))
	if m == nil {
		return ""
	}
	accidental := strings.ToLower(m[2])
	switch accidental {
	case "♯":
		accidental = "#"
	case "♭":
		accidental = "b"
	}
	key := strings.ToUpper(m[1]) + accidental
	if suffix := strings.ToLower(m[3]); m[3] != "M" && (suffix == "m" || suffix == "min" || suffix == "minor") {
		key += "m"
	}
	return key
}

func parseTempo(value string) float64 {
	clean := strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), "bpm"))
	n, err := strconv.ParseFloat(clean, 64)
	if err == nil && n >= 20 && n <= 400 {
		return n
	}
	return 0
}

var camelotWheel = map[string]struct {
	num int
	min bool
}{
	"B": {1, false}, "Cb": {1, false}, "G#m": {1, true}, "Abm": {1, true},
	"F#": {2, false}, "Gb": {2, false}, "D#m": {2, true}, "Ebm": {2, true},
	"C#": {3, false}, "Db": {3, false}, "A#m": {3, true}, "Bbm": {3, true},
	"G#": {4, false}, "Ab": {4, false}, "Fm": {4, true},
	"D#": {5, false}, "Eb": {5, false}, "Cm": {5, true},
	"A#": {6, false}, "Bb": {6, false}, "Gm": {6, true},
	"F": {7, false}, "Dm": {7, true},
	"C": {8, false}, "Am": {8, true},
	"G": {9, false}, "Em": {9, true},
	"D": {10, false}, "Bm": {10, true},
	"A": {11, false}, "F#m": {11, true}, "Gbm": {11, true},
	"E": {12, false}, "C#m": {12, true}, "Dbm": {12, true},
}

func extractAudioFeatures(filename string, meta map[string]any, tags []string, durationMs int64) audioFeatures {
	af := audioFeatures{
		hasAudio:   true,
		durationMs: durationMs,
	}
	for _, name := range []string{"bpm", "TBPM", "tbpm", "BPM"} {
		switch v := meta[name].(type) {
		case string:
			af.bpm = parseTempo(v)
		case float64:
			if v >= 20 && v <= 400 {
				af.bpm = v
			}
		case int:
			if v >= 20 && v <= 400 {
				af.bpm = float64(v)
			}
		}
		if af.bpm != 0 {
			break
		}
	}
	for _, name := range []string{"key", "TKEY", "initialkey", "tkey", "initial key"} {
		if v, ok := meta[name].(string); ok {
			if k := normalizeMusicalKey(v); k != "" {
				af.key = k
				break
			}
		}
	}
	for _, tag := range tags {
		if af.bpm == 0 {
			if m := tagTempoRe.FindStringSubmatch(tag); m != nil {
				af.bpm = parseTempo(m[1] + m[2])
			}
		}
		if af.key == "" {
			if m := tagKeyRe.FindStringSubmatch(tag); m != nil {
				af.key = normalizeMusicalKey(m[1])
			} else if len(tag) > 1 {
				af.key = normalizeMusicalKey(tag)
			}
		}
	}
	if af.bpm == 0 || af.key == "" {
		stem := filename
		if dot := strings.LastIndexByte(filename, '.'); dot >= 0 && dot+1 < len(filename) {
			stem = filename[:dot]
		}
		if af.bpm == 0 {
			if m := filenameTempo.FindStringSubmatch(stem); m != nil {
				af.bpm = parseTempo(m[1] + m[2])
			}
		}
		if af.key == "" {
			prev := ""
			for _, tok := range filenameTokRe.FindAllString(stem, -1) {
				if namedKeyRe.MatchString(tok) || strings.EqualFold(prev, "key") ||
					(plainKeyRe.MatchString(tok) && strings.HasSuffix(strings.ToLower(prev), "bpm")) {
					if k := normalizeMusicalKey(tok); k != "" {
						af.key = k
						if n, err := strconv.Atoi(prev); err == nil && len(prev) <= 3 && n >= 50 && n <= 240 && af.bpm == 0 {
							af.bpm = float64(n)
						}
						break
					}
				}
				prev = tok
			}
		}
		if af.bpm == 0 {
			if m := loopTempoRe.FindStringSubmatch(stem); m != nil {
				if b := parseTempo(m[1]); b >= 60 && b <= 220 {
					af.bpm = b
				}
			}
		}
	}
	if af.key != "" {
		if c, ok := camelotWheel[af.key]; ok {
			af.camelotNum = c.num
			af.camelotMin = c.min
		}
	}
	return af
}

func bpmBucket(bpm float64) string {
	switch {
	case bpm <= 0:
		return ""
	case bpm < 95:
		return "downtempo"
	case bpm < 118:
		return "midtempo"
	case bpm < 132:
		return "house"
	case bpm < 155:
		return "uptempo"
	default:
		return "dnb"
	}
}

func durationBucket(ms int64) string {
	switch {
	case ms <= 0:
		return ""
	case ms < 3500:
		return "oneshot"
	case ms < 22000:
		return "loop"
	case ms < 95000:
		return "clip"
	case ms < 600000:
		return "track"
	default:
		return "longform"
	}
}

func audioSimilarity(a, b audioFeatures) float64 {
	if !a.hasAudio || !b.hasAudio {
		return 0
	}
	var sum, weight float64
	if a.bpm > 0 && b.bpm > 0 {
		diff := math.Abs(a.bpm - b.bpm)
		// Also recognize half/double-time compatibility slightly.
		halfDiff := math.Min(math.Abs(a.bpm*2-b.bpm), math.Abs(a.bpm-b.bpm*2))
		sim := math.Max(math.Exp(-diff/14.0), 0.7*math.Exp(-halfDiff/14.0))
		sum += 0.45 * sim
		weight += 0.45
	}
	if a.camelotNum > 0 && b.camelotNum > 0 {
		step := absInt(a.camelotNum - b.camelotNum)
		if step > 6 {
			step = 12 - step
		}
		var sim float64
		switch {
		case step == 0 && a.camelotMin == b.camelotMin:
			sim = 1.0
		case step == 0 && a.camelotMin != b.camelotMin:
			sim = 0.85 // relative major/minor
		case step == 1 && a.camelotMin == b.camelotMin:
			sim = 0.72 // adjacent fifth
		case step == 1:
			sim = 0.45
		case step == 2:
			sim = 0.25
		default:
			sim = 0.05
		}
		sum += 0.35 * sim
		weight += 0.35
	}
	if a.durationMs > 0 && b.durationMs > 0 {
		ratio := math.Abs(math.Log(float64(a.durationMs)/float64(b.durationMs)))
		sim := math.Exp(-ratio / 1.4)
		sum += 0.20 * sim
		weight += 0.20
	}
	if weight == 0 {
		return 0.25
	}
	return sum / weight
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
