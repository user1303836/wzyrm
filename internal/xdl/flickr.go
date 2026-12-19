package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

var flickrLicenses = []string{"All rights reserved", "CC BY-NC-SA 2.0", "CC BY-NC 2.0", "CC BY-NC-ND 2.0", "CC BY 2.0", "CC BY-SA 2.0", "CC BY-ND 2.0", "No known copyright restrictions", "United States Government Work", "CC0", "Public Domain Mark", "CC BY 4.0", "CC BY-SA 4.0", "CC BY-ND 4.0", "CC BY-NC 4.0", "CC BY-NC-SA 4.0", "CC BY-NC-ND 4.0"}

func flickrLicense(id json.Number) string {
	i, err := strconv.Atoi(id.String())
	if err != nil || i < 0 || i >= len(flickrLicenses) {
		return ""
	}
	return flickrLicenses[i]
}

type flickrModel struct {
	ID, Title, Description string
	License                json.Number
	PhotoCount             int
	Owner                  struct{ Data json.RawMessage }
	Sizes                  struct {
		Data map[string]struct {
			Data struct {
				URL, DisplayURL string
				Width           int
			}
		}
	}
	PhotoPageList struct {
		Data struct {
			Photos []struct{ Data flickrModel } `json:"_data"`
		}
	}
}

func (m flickrModel) creator() string {
	var owner struct{ RealName, Username string }
	_ = json.Unmarshal(m.Owner.Data, &owner)
	return first(owner.RealName, owner.Username)
}

func (m flickrModel) best() string {
	best, width := "", 0
	for size, variant := range m.Sizes.Data {
		raw := first(variant.Data.URL, variant.Data.DisplayURL)
		if raw == "" {
			continue
		}
		if size == "o" {
			return raw
		}
		if variant.Data.Width > width {
			best, width = raw, variant.Data.Width
		}
	}
	return best
}

func addFlickrPhoto(p *sourcePost, raw, title, license string) {
	if raw = absoluteURL("https://www.flickr.com", raw); raw != "" {
		p.Files = append(p.Files, remoteFile{URL: raw, Want: "image", Metadata: map[string]any{"source_title": title, "source_license": license}})
	}
}

func (w *Worker) flickr(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	page, err := w.page(ctx, l.CanonicalURL)
	if err != nil {
		return sourcePost{}, err
	}
	p := page.post()
	for n := range page.doc.Descendants() {
		if n.Data != "script" || n.FirstChild == nil {
			continue
		}
		var models struct {
			Main map[string][]struct{ Data json.RawMessage }
		}
		if !decodeAfter(n.FirstChild.Data, "modelExport:", &models) {
			continue
		}
		key := "photo-models"
		if l.Kind == "album" {
			key = "set-models"
		}
		for _, record := range models.Main[key] {
			var m flickrModel
			if json.Unmarshal(record.Data, &m) != nil || m.ID != l.ItemID {
				continue
			}
			p.Title, p.Creator, p.Text = first(m.Title, p.Title), m.creator(), plainText(m.Description)
			if l.Kind == "photo" {
				p.License = flickrLicense(m.License)
				p.add(absoluteURL(l.CanonicalURL, m.best()))
				break
			}
			for _, photo := range m.PhotoPageList.Data.Photos {
				m := photo.Data
				addFlickrPhoto(&p, m.best(), m.Title, flickrLicense(m.License))
			}
			if m.PhotoCount > len(p.Files) {
				if key := strings.TrimSpace(w.cfg.Media.FlickrAPIKey); key != "" {
					if files, err := w.flickrAlbum(ctx, l.ItemID, key); err == nil && len(files) > len(p.Files) {
						p.Files = files
					}
				}
				if m.PhotoCount > len(p.Files) {
					p.Incomplete = fmt.Sprintf("Only %d of %d photos were available", len(p.Files), m.PhotoCount)
				}
			}
			break
		}
		if len(p.Files) > 0 {
			break
		}
	}
	if l.Kind == "photo" && len(p.Files) == 0 {
		p.add(page.meta["og:image"])
	}
	if len(p.Files) == 0 {
		return p, errors.New("no public Flickr photos were available")
	}
	return p, nil
}

func (w *Worker) flickrAlbum(ctx context.Context, id, key string) ([]remoteFile, error) {
	params := url.Values{"method": {"flickr.photosets.getPhotos"}, "photoset_id": {id}, "format": {"json"}, "nojsoncallback": {"1"}, "api_key": {key}, "extras": {"license,url_o,url_k,url_h,url_l,url_c,url_z"}, "per_page": {"500"}}
	var p sourcePost
	for page := 1; ; page++ {
		params.Set("page", strconv.Itoa(page))
		var result struct {
			Photoset struct {
				Pages int
				Photo []map[string]any
			}
		}
		err := w.getJSON(ctx, "https://www.flickr.com/services/rest/?"+params.Encode(), &result)
		if err != nil {
			return p.Files, err
		}
		for _, photo := range result.Photoset.Photo {
			for _, size := range []string{"url_o", "url_k", "url_h", "url_l", "url_c", "url_z"} {
				if raw, ok := photo[size].(string); ok && raw != "" {
					title, _ := photo["title"].(string)
					addFlickrPhoto(&p, raw, title, flickrLicense(json.Number(fmt.Sprint(photo["license"]))))
					break
				}
			}
		}
		if page >= result.Photoset.Pages || len(result.Photoset.Photo) == 0 {
			return p.Files, nil
		}
	}
}
