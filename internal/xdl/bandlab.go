package xdl

import (
	"context"
	"errors"
	"net/url"
)

type bandlabAudio struct {
	ID, RevisionID, Description, Caption string
	Song                                 struct{ Name string }
	Creator                              struct{ Name, Username string }
	Mixdown                              struct{ File string }
	Track                                struct {
		Name   string
		Sample struct{ AudioURL string }
	}
	Revision *bandlabAudio
}

func (w *Worker) bandlab(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	const api = "https://www.bandlab.com/api/v1.3/"
	id := l.ItemID
	var audio bandlabAudio
	if l.Kind != "revision" {
		u, _ := url.Parse(l.CanonicalURL)
		endpoint := api + "posts/" + id
		if u.RawQuery != "" {
			endpoint += "?" + u.RawQuery
		}
		if err := w.getJSON(ctx, endpoint, &audio); err != nil {
			return sourcePost{}, err
		}
		id = audio.RevisionID
		if audio.Revision != nil {
			audio = *audio.Revision
			id = first(audio.ID, id)
		}
	}
	if audio.Mixdown.File == "" && audio.Track.Sample.AudioURL == "" && sourceID.MatchString(id) {
		if err := w.getJSON(ctx, api+"revisions/"+id+"?edit=false", &audio); err != nil {
			return sourcePost{}, err
		}
	}
	p := sourcePost{Title: first(audio.Song.Name, audio.Track.Name), Creator: first(audio.Creator.Name, audio.Creator.Username), Text: plainText(first(audio.Description, audio.Caption))}
	raw := first(audio.Mixdown.File, audio.Track.Sample.AudioURL)
	if raw == "" {
		return p, errors.New("BandLab shared no public recording")
	}
	p.Files = []remoteFile{{URL: raw, Filename: p.Title, Want: "audio"}}
	return p, nil
}
