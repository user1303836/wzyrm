package xdl

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCreativeURLs(t *testing.T) {
	checkSourceURLs(t, []linkCase{
		{"https://cosmos.so/lin/prints/v1", "cosmos", "lin/prints/v1", "https://www.cosmos.so/lin/prints/v1"},
		{"https://cosmos.so/e/42?from=share", "cosmos", "42", "https://www.cosmos.so/e/42"},
		{"https://cosmos.so/ana/print-design", "cosmos", "ana/print-design", "https://www.cosmos.so/ana/print-design"},
		{"https://behance.net/gallery/1234/Type-Book?x=y", "behance", "1234", "https://www.behance.net/gallery/1234/Type-Book"},
		{"https://artist.artstation.com/projects/Ab1.json", "artstation", "Ab1", "https://www.artstation.com/artwork/Ab1"},
		{"https://www.flickr.com/photos/x@N01/sets/33/", "flickr", "33", "https://www.flickr.com/photos/x@N01/albums/33/"},
		{"https://alba.tumblr.com/post/12/paint", "tumblr", "12", "https://www.tumblr.com/alba/12"},
		{"https://commons.wikimedia.org/wiki/File:Bird%20song.ogg?oldid=9", "wikimedia", "File:Bird_song.ogg", "https://commons.wikimedia.org/wiki/File:Bird_song.ogg"},
		{"https://tape.substack.com/p/field-notes?utm=a", "substack", "field-notes", "https://tape.substack.com/p/field-notes"},
		{"https://www.bandlab.com/track/id1?revId=abc-123", "bandlab", "abc-123", "https://www.bandlab.com/revision/abc-123"},
	}, []string{"https://www.cosmos.so/search/elements", "https://behance.net/gallery/abc", "https://www.artstation.com/artist", "https://flickr.com/photos/person/albums", "https://commons.wikimedia.org/wiki/Category:File", "https://notatumblr.com/post/1234", "https://substack.com/home/post/12", "https://bandlab.com/user/123"})
}

func TestCosmosPublicCollection(t *testing.T) {
	var pages atomic.Int32
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/e/42":
			serveBytes(rw, "text/html", `<script type="application/ld+json">{"@type":"ImageObject","name":"Etching","creator":{"name":"Lin"},"contentUrl":"https://cdn.cosmos.so/art"}</script>`)
		case "/lin/plates":
			serveBytes(rw, "text/html", `<script>data.push({"data":{"cluster":{"name":"Early prints","id":12,"owner":{"fullName":"Lin"},"numberOfElements":2},"clusterConnections":{"items":[{"element":{"id":42,"media":{"url":"https://cdn.cosmos.so/art"}}}],"meta":{"count":2,"nextPageCursor":"p2"}}}})</script>`)
		case "/graphql":
			var q struct {
				Variables struct {
					ClusterID  int
					PageCursor string
				}
			}
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&q) != nil || q.Variables.ClusterID != 12 || q.Variables.PageCursor != "p2" {
				t.Error("invalid pagination")
			}
			pages.Add(1)
			serveBytes(rw, "application/json", `{"data":{"clusterConnections":{"items":[{"element":{"id":43,"media":{"url":"https://cdn.cosmos.so/new"},"multipleMedia":[{"url":"https://cdn.cosmos.so/new"},{"url":"https://cdn.cosmos.so/last"}]}}],"meta":{}}}}`)
		case "/art", "/new", "/last":
			serveBytes(rw, "image/jpeg", sampleJPEG+r.URL.Path)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://cosmos.so/e/42")
	assertFiles(t, p, "Cosmos 42.jpg")
	assertPost(t, p, "Etching", "Lin")
	p = capturePost(t, w, "https://www.cosmos.so/lin/plates")
	assertFiles(t, p, "Cosmos 42.jpg", "Cosmos 43.jpg", "Cosmos 43-2.jpg")
	assertPost(t, p, "Early prints", "Lin")
	if pages.Load() != 1 {
		t.Error("duplicate page")
	}
}

func TestBehanceOrderedProjectAndCover(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/gallery/101/print":
			serveBytes(rw, "text/html", `<script id="beconfig-store_state" type="application/json">{"projectStore":{"project":{"id":101,"name":"Print","owners":[{"displayName":"Jo"}],"modules":[{"type":"image","src":"https://assets.example.org/small.jpg","sizes":{"original":"https://assets.example.org/full.jpg"}},{"type":"video","src":"https://assets.example.org/film.mp4"}]}}}</script>`)
		case "/gallery/102":
			rw.WriteHeader(403)
		case "/embed/project/102":
			serveBytes(rw, "text/html", `<script type="application/json">{"embedStore":{"project":{"id":102,"name":"Book","owners":[{"displayName":"Jo"}],"covers":{"size_original_webp":{"url":"https://assets.example.org/cover.jpg"}}}}}</script>`)
		case "/cover.jpg":
			serveBytes(rw, "image/webp", "RIFF\x00\x00\x00\x00WEBP")
		case "/full.jpg":
			serveBytes(rw, "image/jpeg", sampleJPEG)
		case "/film.mp4":
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://www.behance.net/gallery/101/print")
	assertPost(t, p, "Print", "Jo")
	assertFiles(t, p, "full.jpg", "film.mp4")
	p, msg := processPost(t, w, "https://www.behance.net/gallery/102", "failed")
	if !strings.Contains(msg, "cover") {
		t.Errorf("partial result not reported: %s", msg)
	}
	assertFiles(t, p, "cover.webp")
}

func TestArtstationRetryKeepsOrder(t *testing.T) {
	for _, failure := range []string{"missing", "truncated-header", "truncated-body"} {
		t.Run(failure, func(t *testing.T) {
			testArtstationRetry(t, failure)
		})
	}
}

func testArtstationRetry(t *testing.T, failure string) {
	var fail atomic.Bool
	fail.Store(true)
	var lastDownloads atomic.Int32
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/projects/abc.json":
			serveBytes(rw, "application/json", `{"title":"Forest","user":{"full_name":"Alice"},"assets":[{"image_url":"https://cdn.example.org/2.jpg"},{"image_url":"https://cdn.example.org/1.jpg"}]}`)
		case "/2.jpg", "/1.jpg":
			if r.URL.Path == "/2.jpg" && fail.Swap(false) {
				if failure == "missing" {
					rw.WriteHeader(404)
				} else {
					rw.Header().Set("Content-Type", "image/jpeg")
					rw.Header().Set("Content-Length", "2048")
					fmt.Fprint(rw, sampleJPEG)
					if failure == "truncated-body" {
						fmt.Fprint(rw, strings.Repeat("x", 700))
					}
				}
				return
			}
			if r.URL.Path == "/1.jpg" {
				lastDownloads.Add(1)
			}
			serveBytes(rw, "image/jpeg", sampleJPEG+r.URL.Path)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://artstation.com/artwork/abc")
	assertFiles(t, p, "1.jpg")
	assertPost(t, p, "Forest", "Alice")
	assertFiles(t, arenaProcess(t, w, p), "2.jpg", "1.jpg")
	if lastDownloads.Load() != 1 {
		t.Error("downloaded an existing album member again")
	}
}

func TestFlickrOriginalAndAlbum(t *testing.T) {
	const photo = `{"id":"41","title":"Stars","license":11,"owner":{"data":{"realname":"Mo"}},"sizes":{"data":{"m":{"data":{"width":300,"url":"//cdn.example.org/small.jpg"}},"o":{"data":{"width":1800,"url":"//cdn.example.org/big.jpg"}}}}}`
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/photos/mo/41/":
			serveBytes(rw, "text/html", `<script>data={modelExport: {"main":{"photo-models":[{"data":`+photo+`}]}}}</script>`)
		case "/photos/mo/albums/42/":
			serveBytes(rw, "text/html", `<script>data={modelExport: {"main":{"set-models":[{"data":{"id":"42","title":"Night","photoCount":2,"photoPageList":{"data":{"_data":[{"data":`+photo+`}]}}}}]}}}</script>`)
		case "/services/rest/":
			if r.URL.Query().Get("api_key") != "optional" || r.URL.Query().Get("photoset_id") != "42" {
				t.Error("wrong API request")
			}
			serveBytes(rw, "application/json", `{"photoset":{"pages":1,"photo":[{"url_o":"https://cdn.example.org/big.jpg","license":"11"},{"url_l":"https://cdn.example.org/last.jpg"}]}}`)
		case "/big.jpg", "/last.jpg":
			serveBytes(rw, "image/jpeg", sampleJPEG+r.URL.Path)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://www.flickr.com/photos/mo/41/")
	assertPost(t, p, "Stars", "Mo", "CC BY 4.0")
	assertFiles(t, p, "big.jpg")
	album := "https://www.flickr.com/photos/mo/albums/42/"
	p, msg := processPost(t, w, album, "failed")
	if !strings.Contains(msg, "1 of 2") {
		t.Error(msg)
	}
	assertFiles(t, p, "big.jpg")
	w.cfg.Media.FlickrAPIKey = "optional"
	assertFiles(t, arenaProcess(t, w, p), "big.jpg", "last.jpg")
}

func TestTumblrPhotoset(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/art/123":
			serveBytes(rw, "text/html", `<script id="___INITIAL_STATE___" type="application/json">{"PeeprRoute":{"initialTimeline":{"objects":[{"id":"123","summary":"New art","blogName":"art","trail":[{"content":[{"type":"text","text":"Yesterday"},{"type":"image","media":[{"url":"https://cdn.example.org/thumb.gif","width":1},{"url":"https://cdn.example.org/full.gif","width":300}]}]}],"content":[{"type":"video","media":{"url":"https://cdn.example.org/clip.mp4"}},{"type":"text","text":"Today"}]}]}}}</script>`)
		case "/full.gif":
			serveBytes(rw, "image/gif", "GIF89a")
		case "/clip.mp4":
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://art.tumblr.com/post/123")
	assertFiles(t, p, "full.gif", "clip.mp4")
	assertPost(t, p, "New art", "art", "Yesterday\n\nToday")
}

func TestWikimediaOriginalAndLicense(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w/api.php":
			name := strings.TrimPrefix(r.URL.Query().Get("titles"), "File:")
			fmt.Fprintf(rw, `{"query":{"pages":{"1":{"title":"File:%s","imageinfo":[{"url":"https://upload.wikimedia.org/%s","extmetadata":{"ObjectName":{"value":"Field test"},"Artist":{"value":"<a>Robin</a>"},"LicenseShortName":{"value":"CC BY-SA 4.0"},"AuthorCount":{"value":1}}}]}}}}`, name, name)
		case "/wind.ogg":
			serveBytes(rw, "application/ogg", "OggS\x00vorbis")
		case "/wind.ogv":
			serveBytes(rw, "video/ogg", "OggS\x00theora")
		case "/wind.jpg":
			serveBytes(rw, "image/jpeg", sampleJPEG)
		default:
			t.Error(r.URL)
		}
	})
	for ext, kind := range map[string]string{"jpg": "image", "ogg": "audio", "ogv": "video"} {
		p := capturePost(t, w, "https://commons.wikimedia.org/wiki/File:wind."+ext)
		assertFiles(t, p, "wind."+ext)
		assertPost(t, p, "Field test", "Robin", "CC BY-SA 4.0")
		if p.Attachments[0].Kind != kind {
			t.Fatal(p.Attachments[0].Kind)
		}
	}
}

func TestSubstackArticleAndMedia(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/posts/episode":
			serveBytes(rw, "application/json", `{"title":"Update","publishedBylines":[{"name":"Jules"}],"audience":"everyone","podcast_url":"https://cdn.example.org/audio","body_html":"<p>Show notes</p><video src=\"https://cdn.example.org/clip.mp4\"></video>"}`)
		case "/api/v1/posts/vlog":
			serveBytes(rw, "application/json", `{"title":"Vlog","videoUpload":{"id":"abcdef"}}`)
		case "/audio":
			serveBytes(rw, "binary/octet-stream", sampleMP3)
		case "/clip.mp4", "/api/v1/video/upload/abcdef/src":
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://paper.substack.com/p/episode")
	assertFiles(t, p, "Update.mp3", "clip.mp4")
	assertPost(t, p, "Update", "Jules", "Show notes")
	assertFiles(t, capturePost(t, w, "https://paper.substack.com/p/vlog"), "Vlog.mp4")
}

func TestBandLabRecordingAndRevision(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1.3/posts/post1":
			serveBytes(rw, "application/json", `{"revisionId":"v1"}`)
		case "/api/v1.3/posts/sample1":
			serveBytes(rw, "application/json", `{"track":{"name":"Drums","sample":{"audioUrl":"https://cdn.example.org/kit.mp3"}}}`)
		case "/api/v1.3/revisions/v1":
			if r.URL.Query().Get("edit") != "false" {
				t.Error("expected public revision")
			}
			serveBytes(rw, "application/json", `{"song":{"name":"Tides"},"creator":{"name":"Ali"},"mixdown":{"file":"https://cdn.example.org/mix.mp3"}}`)
		case "/mix.mp3", "/kit.mp3":
			serveBytes(rw, "audio/mpeg", sampleMP3)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://bandlab.com/post/post1")
	assertPost(t, p, "Tides", "Ali")
	assertFiles(t, p, "Tides.mp3")
	assertFiles(t, capturePost(t, w, "https://bandlab.com/track/sample1"), "Drums.mp3")
}
