package db

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

type MusicInfo struct {
	BPM float64 `json:"bpm,omitempty"`
	Key string  `json:"key,omitempty"`
}

var (
	keyPattern    = regexp.MustCompile(`(?i)^([a-g])([#b♭♯]?)\s*(m|major|maj|minor|min)?$`)
	filenameTempo = regexp.MustCompile(`(?i)(?:^|[\s_([\-])(?:(\d{2,3}(?:\.\d+)?)[ _-]*bpm|bpm[ _-]*(\d{2,3}(?:\.\d+)?))(?:$|[\s_)\]\-])`)
	filenameToken = regexp.MustCompile(`[^\s_()[\]{}\-]+`)
	namedKey      = regexp.MustCompile(`^(?:[A-G][#b♭♯]?[mM]|[A-Ga-g][#b♭♯]?(?:[Mm]in(?:or)?|[Mm]aj(?:or)?))$`)
	plainKey      = regexp.MustCompile(`^[A-G][#b♭♯]?$`)
	loopTempo     = regexp.MustCompile(`(?i)(?:^|[\s_-])(?:loop|break|beat)s?[\s_-]+(\d{2,3})$`)
	tagTempo      = regexp.MustCompile(`(?i)^(?:bpm[:=_ -]*([0-9.]+)|([0-9.]+)\s*bpm)$`)
	tagKey        = regexp.MustCompile(`(?i)^key[:=_ -]+(.+)$`)
)

func MusicalKey(value string) string {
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

func tempo(value string) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), "bpm")), 64)
	if err == nil && n >= 20 && n <= 400 {
		return n
	}
	return 0
}

// Keep the conservative token boundaries in sync with filenameMusic in audioMetadata.ts.
func filenameMusic(filename string) MusicInfo {
	stem := filename
	if dot := strings.LastIndexByte(filename, '.'); dot >= 0 && dot+1 < len(filename) {
		stem = filename[:dot]
	}
	var music MusicInfo
	if m := filenameTempo.FindStringSubmatch(stem); m != nil {
		music.BPM = tempo(m[1] + m[2])
	}
	prev := ""
	for _, token := range filenameToken.FindAllString(stem, -1) {
		if namedKey.MatchString(token) || strings.EqualFold(prev, "key") ||
			(plainKey.MatchString(token) && strings.HasSuffix(strings.ToLower(prev), "bpm")) {
			if key := MusicalKey(token); key != "" {
				music.Key = key
				if n, err := strconv.Atoi(prev); err == nil && len(prev) <= 3 && n >= 50 && n <= 240 && music.BPM == 0 {
					music.BPM = float64(n)
				}
				break
			}
		}
		prev = token
	}
	if music.BPM == 0 {
		if m := loopTempo.FindStringSubmatch(stem); m != nil {
			if bpm := tempo(m[1]); bpm >= 60 && bpm <= 220 {
				music.BPM = bpm
			}
		}
	}
	return music
}

func audioInfo(filename string, meta map[string]any, tags []string) MusicInfo {
	var music MusicInfo
	for _, name := range []string{"bpm", "TBPM", "tbpm", "BPM"} {
		switch v := meta[name].(type) {
		case string:
			music.BPM = tempo(v)
		case float64:
			if v >= 20 && v <= 400 {
				music.BPM = v
			}
		}
		if music.BPM != 0 {
			break
		}
	}
	for _, name := range []string{"key", "TKEY", "initialkey", "tkey", "initial key"} {
		if v, ok := meta[name].(string); ok {
			if music.Key = MusicalKey(v); music.Key != "" {
				break
			}
		}
	}
	for _, tag := range tags {
		if music.BPM == 0 {
			if m := tagTempo.FindStringSubmatch(tag); m != nil {
				music.BPM = tempo(m[1] + m[2])
			}
		}
		if music.Key == "" {
			if m := tagKey.FindStringSubmatch(tag); m != nil {
				music.Key = MusicalKey(m[1])
			} else if len(tag) > 1 {
				music.Key = MusicalKey(tag)
			}
		}
	}
	if music.BPM == 0 || music.Key == "" {
		hint := filenameMusic(filename)
		if music.BPM == 0 {
			music.BPM = hint.BPM
		}
		if music.Key == "" {
			music.Key = hint.Key
		}
	}
	return music
}

func regionNames(metadata, id string, duration int64) []string {
	if !strings.Contains(metadata, "audio_regions") {
		return nil
	}
	var item struct {
		Regions map[string]map[string]struct {
			Name  string `json:"name"`
			Start *int64 `json:"start_ms"`
			End   int64  `json:"end_ms"`
		} `json:"audio_regions"`
	}
	_ = json.Unmarshal([]byte(metadata), &item)
	var names []string
	for _, r := range item.Regions[id] {
		if r.Start == nil || *r.Start < 0 || r.End <= *r.Start || (duration > 0 && *r.Start >= duration) {
			continue
		}
		names = append(names, strings.TrimSpace(r.Name))
	}
	return names
}
