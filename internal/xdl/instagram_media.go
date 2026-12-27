package xdl

import (
	"encoding/json"
	"regexp"
	"strings"
)

const instagramMaxSlides = 20

type instagramPost struct {
	Username, Name, Title, Caption string
	Slides                         []instagramSlide
	Expected                       int
	Preview                        instagramSlide
	Restricted                     bool
}

type instagramSlide struct {
	Code, URL     string
	Path, Ext     string
	Width, Height int
	Video         bool
}

type instagramResource struct {
	URL, Src      string
	Width, Height int
	ConfigWidth   int `json:"config_width"`
	ConfigHeight  int `json:"config_height"`
}

type instagramNode struct {
	Code, Shortcode  string
	Type             string              `json:"__typename"`
	MediaType        int                 `json:"media_type"`
	ProductType      string              `json:"product_type"`
	IsVideo          bool                `json:"is_video"`
	VideoURL         string              `json:"video_url"`
	VideoVersions    []instagramResource `json:"video_versions"`
	Dash             string              `json:"video_dash_manifest"`
	DisplayURL       string              `json:"display_url"`
	DisplayResources []instagramResource `json:"display_resources"`
	Dimensions       struct{ Width, Height int }
	OriginalWidth    int                                      `json:"original_width"`
	OriginalHeight   int                                      `json:"original_height"`
	Images           struct{ Candidates []instagramResource } `json:"image_versions2"`
}

type instagramMedia struct {
	instagramNode
	Title       string
	Private     bool `json:"is_private"`
	Message     string
	User, Owner struct {
		Username string
		FullName string `json:"full_name"`
		Private  bool   `json:"is_private"`
	}
	Caption  json.RawMessage
	Captions struct {
		Edges []struct{ Node struct{ Text string } }
	} `json:"edge_media_to_caption"`
	Children *struct {
		Count int
		Edges []struct{ Node instagramNode }
	} `json:"edge_sidecar_to_children"`
	Carousel []instagramNode `json:"carousel_media"`
	Count    int             `json:"carousel_media_count"`
}

func (n instagramNode) slide() instagramSlide {
	s := instagramSlide{Code: first(n.Shortcode, n.Code)}
	s.Width, s.Height = n.Dimensions.Width, n.Dimensions.Height
	if s.Width == 0 {
		s.Width, s.Height = n.OriginalWidth, n.OriginalHeight
	}
	if s.Width < 0 || s.Height < 0 || s.Width > 100000 || s.Height > 100000 {
		s.Width, s.Height = 0, 0
	}
	s.Video = n.IsVideo || n.MediaType == 2 || strings.HasSuffix(n.Type, "GraphVideo") ||
		n.ProductType == "clips" || n.VideoURL != "" || len(n.VideoVersions) > 0 || n.Dash != ""
	if s.Video {
		s.URL = n.VideoURL
		s.selectResource(n.VideoVersions)
	} else {
		s.URL = n.DisplayURL
		s.selectResource(n.Images.Candidates)
		s.selectResource(n.DisplayResources)
	}
	return s
}

// Polaris may omit dimensions and list the original first. Its display_uri
// and a video's image candidates are previews, never the media to archive.
func (s *instagramSlide) selectResource(versions []instagramResource) {
	var best instagramResource
	for _, v := range versions {
		raw := first(v.URL, v.Src)
		w, h := max(v.Width, v.ConfigWidth), max(v.Height, v.ConfigHeight)
		if raw == "" || w < 0 || h < 0 || w > 100000 || h > 100000 {
			continue
		}
		if raw == s.URL && w > 0 {
			s.Width, s.Height = w, h
		}
		if best.URL == "" || w > best.Width || w == best.Width && h > best.Height {
			best = instagramResource{URL: raw, Width: w, Height: h}
		}
	}
	if s.URL == "" || s.Width != 0 && (best.Width > s.Width || best.Width == s.Width && best.Height > s.Height) {
		s.URL = best.URL
		if best.Width != 0 {
			s.Width, s.Height = best.Width, best.Height
		}
	}
}

func (m instagramMedia) post() instagramPost {
	if m.Private || m.Owner.Private || m.User.Private || m.Message == "login_required" || m.Message == "challenge_required" {
		return instagramPost{Restricted: true}
	}
	p := instagramPost{
		Username: first(m.Owner.Username, m.User.Username), Name: first(m.Owner.FullName, m.User.FullName),
		Title: m.Title, Expected: m.Count,
	}
	if len(m.Captions.Edges) > 0 {
		p.Caption = m.Captions.Edges[0].Node.Text
	} else if len(m.Caption) > 0 {
		var caption struct{ Text string }
		if json.Unmarshal(m.Caption, &caption) == nil {
			p.Caption = caption.Text
		} else {
			_ = json.Unmarshal(m.Caption, &p.Caption)
		}
	}
	switch {
	case m.Children != nil:
		p.Expected = max(p.Expected, m.Children.Count)
		for _, edge := range m.Children.Edges {
			p.Slides = append(p.Slides, edge.Node.slide())
		}
	case m.Carousel != nil:
		for _, node := range m.Carousel {
			p.Slides = append(p.Slides, node.slide())
		}
	case m.MediaType == 8 || strings.HasSuffix(m.Type, "GraphSidecar") || m.ProductType == "carousel_container" || m.Count > 1:
		// A sidecar's parent image is only its cover.
		p.Expected = max(p.Expected, 2)
	default:
		if s := m.slide(); s.URL != "" || s.Video {
			p.Slides = []instagramSlide{s}
		}
	}
	if m.Children != nil || m.Carousel != nil {
		p.Expected = max(p.Expected, 2)
	}
	p.Expected = max(p.Expected, len(p.Slides))
	return p
}

// Only decode post roots. The same Relay payload can include an entire
// timeline of unrelated media, including more carousels.
var instagramJSONKey = regexp.MustCompile(`"(contextJSON|xig_polaris_media|xdt_shortcode_media|shortcode_media|xdt_api__v1__media__shortcode__web_info)"\s*:\s*`)
var instagramInlineMedia = regexp.MustCompile(`"media"\s*:\s*`)

func readInstagramJSON(raw, id string) instagramPost {
	var best instagramPost
	consider := func(m instagramMedia) {
		if code := first(m.Shortcode, m.Code); best.Restricted || code != "" && code != id {
			return
		}
		p := m.post()
		if p.Restricted || p.Expected > best.Expected || p.Expected == best.Expected && (len(p.Slides) > len(best.Slides) || p.complete()) {
			best = p
		}
	}
	type mediaResponse struct {
		Media instagramMedia
		Items []instagramMedia
	}
	considerResponse := func(r mediaResponse) {
		consider(r.Media)
		for _, item := range r.Items {
			if len(r.Items) == 1 || first(item.Code, item.Shortcode) == id {
				consider(item)
			}
		}
	}
	keys := instagramJSONKey.FindAllStringSubmatchIndex(raw, 32)
	for _, pos := range keys {
		dec := json.NewDecoder(strings.NewReader(raw[pos[1]:]))
		switch raw[pos[2]:pos[3]] {
		case "contextJSON":
			var nested string
			var embed struct {
				Data struct {
					Media instagramMedia `json:"shortcode_media"`
				} `json:"gql_data"`
			}
			if dec.Decode(&nested) == nil && json.Unmarshal([]byte(nested), &embed) == nil {
				consider(embed.Data.Media)
			}
		case "xig_polaris_media":
			var root struct {
				Code  string
				Media *instagramMedia `json:"if_not_gated_logged_out"`
			}
			if dec.Decode(&root) == nil && (root.Code == "" || root.Code == id) {
				if root.Media == nil {
					return instagramPost{Restricted: true}
				}
				consider(*root.Media)
			}
		case "xdt_api__v1__media__shortcode__web_info":
			var r mediaResponse
			if dec.Decode(&r) == nil {
				considerResponse(r)
			}
		default:
			var m instagramMedia
			if dec.Decode(&m) == nil {
				consider(m)
			}
		}
	}
	if len(keys) > 0 {
		return best
	}
	if strings.Contains(raw, "PolarisPostRoot") {
		for _, pos := range instagramInlineMedia.FindAllStringIndex(raw, 32) {
			var m instagramMedia
			if json.NewDecoder(strings.NewReader(raw[pos[1]:])).Decode(&m) == nil && first(m.Shortcode, m.Code) == id {
				consider(m)
			}
		}
	}
	if strings.Contains(raw, "window.__additionalDataLoaded(") {
		if start := strings.IndexByte(raw, '{'); start >= 0 {
			raw = raw[start:]
		}
	}
	if strings.HasPrefix(strings.TrimSpace(raw), "{") {
		var root struct {
			instagramMedia
			mediaResponse
			Data mediaResponse
		}
		if json.NewDecoder(strings.NewReader(raw)).Decode(&root) == nil {
			consider(root.instagramMedia)
			considerResponse(root.mediaResponse)
			considerResponse(root.Data)
		}
	}
	return best
}
