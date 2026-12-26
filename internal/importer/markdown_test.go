package importer

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNormalizeDiscordMarkdownAndCodePreservation(t *testing.T) {
	maps := ResolveMaps{
		Users:    map[string]string{"111": "alice", "222": "bob"},
		Channels: map[string]string{"333": "inspo"},
		Roles:    map[string]string{"444": "mods"},
	}

	raw := "Hey <@111> and <@!222>, check <#333> (<@&444>) <:party:555> <a:spin:666> at <t:1700000000:f> (<t:1700000000:d>)\n" +
		"Inline `<@111> <#333> <:party:555> <t:1700000000:f>` stays raw.\n" +
		"```go\n// <@111> <#333> <a:spin:666>\nconst u = \"https://code.example.com/nope\"\n```\n" +
		"After fence: <@999> <#888>"

	got := NormalizeDiscordMarkdown(raw, maps)
	want := "Hey @alice and @bob, check #inspo (@mods) :party: :spin: at 2023-11-14 22:13 UTC (2023-11-14)\n" +
		"Inline `<@111> <#333> <:party:555> <t:1700000000:f>` stays raw.\n" +
		"```go\n// <@111> <#333> <a:spin:666>\nconst u = \"https://code.example.com/nope\"\n```\n" +
		"After fence: @999 #888"

	if got != want {
		t.Fatalf("NormalizeDiscordMarkdown mismatch:\ngot:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestExtractLinksSkipsCodeAndHandlesPunctuation(t *testing.T) {
	content := "Look at (https://en.wikipedia.org/wiki/Water_(molecule)) and <https://www.shadertoy.com/view/123>, " +
		"ignore `https://inline.example.com/skip` and:\n" +
		"```\nhttps://fenced.example.com/skip\n```\n" +
		"Also [docs](https://docs.github.com/en/get-started)."
	embeds := []NormalizedEmbed{
		{URL: "https://vimeo.com/999"},
	}

	links, domains := ExtractLinks(content, embeds)

	wantLinks := []string{
		"https://en.wikipedia.org/wiki/Water_(molecule)",
		"https://www.shadertoy.com/view/123",
		"https://docs.github.com/en/get-started",
		"https://vimeo.com/999",
	}
	wantDomains := []string{
		"en.wikipedia.org",
		"shadertoy.com",
		"docs.github.com",
		"vimeo.com",
	}

	if !slices.Equal(links, wantLinks) {
		t.Fatalf("links = %#v, want %#v", links, wantLinks)
	}
	if !slices.Equal(domains, wantDomains) {
		t.Fatalf("domains = %#v, want %#v", domains, wantDomains)
	}
}

func TestSingleLineFencedCodeBlockDoesNotSwallowFollowingLines(t *testing.T) {
	maps := ResolveMaps{Users: map[string]string{"123": "alice", "456": "bob"}}
	raw := "```https://skip.example.com <@123>``` trailing <@456>\nNext line <@123> https://keep.example.com/path"

	got := NormalizeDiscordMarkdown(raw, maps)
	want := "```https://skip.example.com <@123>``` trailing @bob\nNext line @alice https://keep.example.com/path"
	if got != want {
		t.Fatalf("NormalizeDiscordMarkdown mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}

	links, domains := ExtractLinks(got, nil)
	if !slices.Equal(links, []string{"https://keep.example.com/path"}) {
		t.Fatalf("links = %#v, want [https://keep.example.com/path]", links)
	}
	if !slices.Equal(domains, []string{"keep.example.com"}) {
		t.Fatalf("domains = %#v, want [keep.example.com]", domains)
	}
}

func TestMarkdownLinearTimeOnPathologicalInputs(t *testing.T) {
	// 1. 100k '<' with no '>' must stay O(N)
	angleInput := strings.Repeat("<", 100000) + " <@123>"
	start := time.Now()
	got := NormalizeDiscordMarkdown(angleInput, ResolveMaps{Users: map[string]string{"123": "alice"}})
	if !strings.HasSuffix(got, " @alice") {
		t.Fatalf("tail mention not resolved")
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("angle-bracket stress took %s (expected O(N))", d)
	}

	// 2. Unmatched backtick runs of repeating & varying lengths must stay O(N)
	var tb strings.Builder
	for i := 0; i < 10000; i++ {
		tb.WriteString("`a``b```c")
	}
	tickInput := tb.String()
	start = time.Now()
	_ = NormalizeDiscordMarkdown(tickInput, ResolveMaps{})
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("unmatched backtick stress took %s (expected O(N))", d)
	}

	// 3. Many https:// URLs with zero http:// URLs must stay O(N)
	urlInput := strings.Repeat("https://example.com/x ", 5000)
	start = time.Now()
	links, _ := ExtractLinks(urlInput, nil)
	if len(links) != 1 || links[0] != "https://example.com/x" {
		t.Fatalf("unexpected links: %v", links)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("URL scan stress took %s (expected O(N))", d)
	}
}

func TestNormalizeDomainIdempotentAndMalformedSafe(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"..https", "https"},
		{"...www...GitHub.COM...", "github.com"},
		{"/https://.", ""},
		{"://", ""},
		{"http:///no-host", ""},
		{"https://www.sub.figma.com:443/file/1?x=1", "sub.figma.com"},
		{"a..b.com", ""},
		{"evil\x00.com", ""},
		{"has space.com", ""},
		{"....", ""},
		{"www.", "www"},
		{"www.www.example.com", "example.com"},
	}
	for _, tc := range cases {
		got := NormalizeDomain(tc.in)
		if got != tc.want {
			t.Errorf("NormalizeDomain(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if again := NormalizeDomain(got); again != got {
			t.Errorf("NormalizeDomain not idempotent for %q: first=%q second=%q", tc.in, got, again)
		}
		if strings.HasPrefix(got, ".") || strings.HasSuffix(got, ".") || strings.Contains(got, "/") {
			t.Errorf("NormalizeDomain(%q) returned dirty value %q", tc.in, got)
		}
	}
}

func TestCleanExtractedURLLinearTimeOnParens(t *testing.T) {
	raw := "https://example.com/a" + strings.Repeat(")", 100000)
	start := time.Now()
	links, _ := ExtractLinks(raw, nil)
	if len(links) != 1 || links[0] != "https://example.com/a" {
		t.Fatalf("unexpected links: %v", links)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("cleanExtractedURL took %s (expected O(N))", d)
	}
}
