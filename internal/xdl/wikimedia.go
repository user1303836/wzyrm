package xdl

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

func (w *Worker) wikimedia(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	params := url.Values{
		"action": {"query"}, "format": {"json"}, "redirects": {"1"}, "prop": {"imageinfo"}, "titles": {l.ItemID},
		"iiprop": {"url|extmetadata"}, "iilimit": {"1"},
	}
	var result struct {
		Query struct {
			Pages map[string]struct {
				Title     string
				ImageInfo []struct {
					URL         string
					ExtMetadata map[string]struct{ Value any }
				}
			}
		}
	}
	if err := w.getJSON(ctx, "https://commons.wikimedia.org/w/api.php?"+params.Encode(), &result); err != nil {
		return sourcePost{}, err
	}
	for _, page := range result.Query.Pages {
		if len(page.ImageInfo) == 0 {
			continue
		}
		file := page.ImageInfo[0]
		if file.URL == "" {
			continue
		}
		value := func(key string) string { value, _ := file.ExtMetadata[key].Value.(string); return plainText(value) }
		name := strings.TrimPrefix(first(page.Title, l.ItemID), "File:")
		p := sourcePost{
			Title:   first(value("ObjectName"), strings.ReplaceAll(name, "_", " ")),
			Creator: first(value("Artist"), value("Attribution"), value("Credit")),
			License: first(value("LicenseShortName"), value("UsageTerms"), licenseLabel(value("LicenseUrl"))),
			Text:    value("ImageDescription"),
		}
		p.add(file.URL)
		return p, nil
	}
	return sourcePost{}, errors.New("Wikimedia Commons has no public original for this file")
}
