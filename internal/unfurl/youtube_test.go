package unfurl

import (
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func TestIsYouTubeURL(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", true},
		{"https://youtube.com/shorts/abc123", true},
		{"https://m.youtube.com/watch?v=abc123", true},
		{"https://music.youtube.com/watch?v=abc123", true},
		{"https://consent.youtube.com/m?continue=https://www.youtube.com", true},
		{"https://youtu.be/dQw4w9WgXcQ", true},
		{"https://notyoutube.com/watch?v=abc", false},
		{"https://example.com/youtube.com", false},
	}
	for _, tc := range cases {
		u, err := url.Parse(tc.raw)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.raw, err)
		}
		if got := isYouTubeURL(u); got != tc.want {
			t.Errorf("isYouTubeURL(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestYouTubeUnfurlExtractsDescriptionWithoutFooterChrome(t *testing.T) {
	const footerGarbage = `AboutPressCopyrightContact usCreatorsAdvertiseDevelopersTermsPrivacyPolicy & SafetyHow YouTube worksTest new featuresNFL Sunday Ticket© 2026 Google LLC`
	ytHTML := `<!doctype html><html><head>
		<title>Fallback Title - YouTube</title>
		<meta property="og:title" content="OG Synth Jam">
		<meta property="og:description" content="Short OG description">
		<script>var ytInitialPlayerResponse = {"videoDetails":{"videoId":"abc12345678","title":"Modular Breakbeat Jam in Renoise","author":"BreakbeatLab","shortDescription":"Full patch notes for the breakbeat session.\n\nGear: Renoise 3.4, Octatrack, tape saturation.","thumbnail":{"thumbnails":[{"url":"https://i.ytimg.com/vi/abc12345678/hqdefault.jpg","width":480,"height":360},{"url":"https://i.ytimg.com/vi/abc12345678/maxresdefault.jpg","width":1280,"height":720}]}}};</script>
	</head><body>
		<main><p>` + footerGarbage + `</p></main>
		<footer>` + footerGarbage + `</footer>
	</body></html>`

	doc, err := html.Parse(strings.NewReader(ytHTML))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://www.youtube.com/watch?v=abc12345678")
	meta := parseHTMLMetaNode(doc, u)
	articleMD, articleText := extractContentForURL(doc, u, u, &meta)

	if meta.Title != "Modular Breakbeat Jam in Renoise" {
		t.Fatalf("meta.Title = %q, want videoDetails.title", meta.Title)
	}
	if !strings.Contains(articleText, "Full patch notes for the breakbeat session.") {
		t.Fatalf("articleText missing real description: %q", articleText)
	}
	if articleMD != articleText {
		t.Fatalf("articleMD mismatch: %q vs %q", articleMD, articleText)
	}
	if strings.Contains(articleText, "NFL Sunday Ticket") || strings.Contains(articleText, "AboutPressCopyright") || strings.Contains(meta.Description, "NFL Sunday Ticket") {
		t.Fatalf("YouTube footer chrome leaked into embed: desc=%q article=%q", meta.Description, articleText)
	}
	if meta.ImageURL != "https://i.ytimg.com/vi/abc12345678/maxresdefault.jpg" {
		t.Fatalf("meta.ImageURL = %q, want highest-res thumbnail", meta.ImageURL)
	}
}

func TestYouTubeUnfurlWithoutPlayerResponseNeverScrapesFooter(t *testing.T) {
	ytHTML := `<!doctype html><html><head>
		<meta property="og:title" content="Unavailable Video">
		<meta property="og:description" content="Clean OG fallback">
	</head><body>
		<article><p>AboutPressCopyrightContact usCreatorsAdvertiseDevelopersTermsPrivacyPolicy &amp; SafetyHow YouTube worksTest new featuresNFL Sunday Ticket© 2026 Google LLC</p></article>
	</body></html>`

	doc, err := html.Parse(strings.NewReader(ytHTML))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://youtu.be/Y1X3PSzrKIE")
	meta := parseHTMLMetaNode(doc, u)
	articleMD, articleText := extractContentForURL(doc, u, u, &meta)

	if articleMD != "" || articleText != "" {
		t.Fatalf("expected empty article on YouTube page without player response, got md=%q text=%q", articleMD, articleText)
	}
	if meta.Description != "Clean OG fallback" {
		t.Fatalf("meta.Description = %q, want og:description fallback", meta.Description)
	}
}
