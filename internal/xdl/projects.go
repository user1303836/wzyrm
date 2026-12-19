package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

func (w *Worker) artstation(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	var project struct {
		Title, Description string
		User               struct {
			FullName string `json:"full_name"`
			Username string
		}
		Assets []struct {
			Image    string `json:"image_url"`
			Original string `json:"original_image_url"`
			Video    string `json:"video_url"`
		}
	}
	if err := w.getJSON(ctx, "https://www.artstation.com/projects/"+l.ItemID+".json", &project); err != nil {
		return sourcePost{}, err
	}
	p := sourcePost{Title: project.Title, Creator: first(project.User.FullName, project.User.Username), Text: plainText(project.Description)}
	for _, a := range project.Assets {
		p.add(first(a.Video, a.Original, a.Image))
	}
	if len(p.Files) == 0 {
		return p, errors.New("ArtStation has no public project assets")
	}
	return p, nil
}

type behanceProject struct {
	ID                json.Number
	Name, Description string
	Owners            []struct{ DisplayName, Username string }
	Covers            map[string]struct{ URL string }
	Modules           []struct {
		Type, Src, URL string
		Sizes          map[string]any
	}
}

func (b behanceProject) post() sourcePost {
	var creators []string
	for _, o := range b.Owners {
		creators = append(creators, first(o.DisplayName, o.Username))
	}
	p := sourcePost{Title: b.Name, Text: plainText(b.Description), Creator: join(", ", creators...)}
	for _, m := range b.Modules {
		if m.Type != "image" && m.Type != "video" && m.Type != "media" {
			continue
		}
		raw := first(m.Src, m.URL)
		for _, size := range []string{"original", "size_original", "max_3840", "max_1920", "max_1200", "disp"} {
			if v, ok := m.Sizes[size].(string); ok && v != "" {
				raw = v
				break
			}
			if v, ok := m.Sizes[size].(map[string]any); ok {
				if s, ok := v["url"].(string); ok {
					raw = s
					break
				}
			}
		}
		p.add(raw)
	}
	return p
}

func bestSrcset(raw string) string {
	best, width := "", 0
	for _, part := range strings.Split(raw, ",") {
		fields := strings.Fields(part)
		if len(fields) != 2 {
			continue
		}
		w, _ := strconv.Atoi(strings.TrimSuffix(fields[1], "w"))
		if w > width {
			best, width = fields[0], w
		}
	}
	return best
}

func (w *Worker) behance(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	var p sourcePost
	for _, address := range []string{l.CanonicalURL, "https://www.behance.net/embed/project/" + l.ItemID} {
		page, err := w.page(ctx, address)
		if err == errSourceLimited {
			return p, err
		}
		if err != nil {
			continue
		}
		p = page.post()
		var cover string
		for n := range page.doc.Descendants() {
			switch n.Data {
			case "script":
				if n.FirstChild == nil || !strings.Contains(attr(n, "type"), "json") {
					continue
				}
				var config struct {
					EmbedStore   struct{ Project behanceProject }
					ProjectStore struct{ Project behanceProject }
					Project      behanceProject
				}
				if json.Unmarshal([]byte(n.FirstChild.Data), &config) != nil {
					continue
				}
				for _, project := range []behanceProject{config.ProjectStore.Project, config.Project, config.EmbedStore.Project} {
					if project.Name == "" || project.ID != "" && project.ID.String() != l.ItemID {
						continue
					}
					post := project.post()
					if len(post.Files) > 0 {
						return post, nil
					}
					p.Title, p.Creator, p.Text = post.Title, post.Creator, post.Text
					cover = first(project.Covers["size_original_webp"].URL, project.Covers["size_original"].URL, project.Covers["size_808"].URL)
				}
			case "img", "video", "source":
				asset := first(attr(n, "data-original"), bestSrcset(attr(n, "srcset")), attr(n, "data-src"), attr(n, "src"))
				if strings.Contains(asset, "/project_modules/") || n.Data == "video" || n.Data == "source" && n.Parent.Data == "video" {
					p.add(absoluteURL(address, asset))
				}
			}
		}
		if len(p.Files) > 0 {
			return p, nil
		}
		if cover != "" {
			p.add(cover)
			p.Incomplete = "Only the project cover was available"
			return p, nil
		}
	}
	return p, errors.New("Behance did not expose public project images")
}
