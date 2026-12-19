package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

type archiveFile struct {
	Name, Source, Original, Track string
	Size                          json.Number
	Private                       any
}

func archiveText(value any) string {
	switch v := value.(type) {
	case string:
		return plainText(v)
	case []any:
		var values []string
		for _, s := range v {
			if text, ok := s.(string); ok {
				values = append(values, plainText(text))
			}
		}
		return join(", ", values...)
	}
	return ""
}

func (w *Worker) internetArchive(ctx context.Context, l MediaLink, limit int64) (sourcePost, error) {
	if l.Kind == "file" {
		return sourcePost{Files: []remoteFile{{URL: l.CanonicalURL}}}, nil
	}
	var response struct {
		Metadata map[string]any
		Files    []archiveFile
	}
	if err := w.getJSON(ctx, "https://archive.org/metadata/"+l.ItemID, &response); err != nil {
		return sourcePost{}, err
	}
	meta := response.Metadata
	p := sourcePost{Title: archiveText(meta["title"]), Creator: archiveText(meta["creator"]), License: licenseLabel(archiveText(meta["licenseurl"])), Text: archiveText(meta["description"])}
	var formats []string
	switch meta["mediatype"] {
	case "texts", "book":
		formats = []string{".pdf", ".epub"}
	case "movies", "video":
		formats = []string{".mp4", ".webm", ".mov"}
	case "audio", "etree":
		formats = []string{".flac", ".wav", ".aiff", ".aif", ".mp3", ".m4a", ".ogg", ".opus"}
	case "image":
		formats = []string{".png", ".jpg", ".jpeg", ".webp", ".gif", ".avif"}
	default:
		formats = []string{".pdf", ".epub", ".mp4", ".webm", ".mov", ".flac", ".wav", ".aiff", ".mp3", ".m4a", ".ogg"}
	}
	type choice struct {
		name         string
		score, track int
	}
	var choices []choice
	bySource := map[string]int{}
	tooLarge := false
	for _, file := range response.Files {
		ext := strings.ToLower(path.Ext(file.Name))
		score := slices.Index(formats, ext)
		if score < 0 || file.Private == true || file.Private == "true" || strings.HasPrefix(file.Name, "__ia_") || path.Clean(file.Name) != file.Name || strings.HasPrefix(file.Name, "../") || strings.HasPrefix(file.Name, "/") {
			continue
		}
		if size, _ := file.Size.Int64(); size > limit {
			tooLarge = true
			continue
		}
		if file.Source != "original" {
			score += len(formats)
		}
		key := first(file.Original, file.Name)
		if formats[0] == ".pdf" || formats[0] == ".mp4" {
			key = l.ItemID
		}
		track, _, _ := strings.Cut(file.Track, "/")
		index, _ := strconv.Atoi(track)
		c := choice{file.Name, score, index}
		if pos, ok := bySource[key]; ok {
			if c.score < choices[pos].score {
				choices[pos] = c
			}
		} else {
			bySource[key] = len(choices)
			choices = append(choices, c)
		}
	}
	slices.SortStableFunc(choices, func(a, b choice) int {
		if a.track == 0 || b.track == 0 {
			if a.track != b.track {
				if a.track == 0 {
					return 1
				}
				return -1
			}
			return 0
		}
		return a.track - b.track
	})
	for _, c := range choices {
		u := url.URL{Scheme: "https", Host: "archive.org", Path: "/download/" + l.ItemID + "/" + c.name}
		p.add(u.String())
	}
	if len(p.Files) == 0 {
		if tooLarge {
			return p, errDownloadLimit
		}
		return p, errors.New("no public PDF, audio or video file was available")
	}
	return p, nil
}
