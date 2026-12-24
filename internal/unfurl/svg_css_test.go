package unfurl

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func svgTestInline(t *testing.T, markup string, sheets ...StyleSheetInput) CompiledSVG {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(markup))
	if err != nil {
		t.Fatal(err)
	}
	for n := range doc.Descendants() {
		if n.Type == html.ElementNode && n.Data == "svg" {
			got, err := CompileInlineSVG(n, CompileDocumentStyles(sheets))
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
	}
	t.Fatal("missing test SVG")
	return CompiledSVG{}
}

func svgTestCheck(t *testing.T, got CompiledSVG) *html.Node {
	t.Helper()
	var header struct {
		XMLName xml.Name
		Width   int `xml:"width,attr"`
		Height  int `xml:"height,attr"`
	}
	if err := xml.Unmarshal(got.Bytes, &header); err != nil {
		t.Fatal(err)
	}
	if header.XMLName != (xml.Name{Space: svgNS, Local: "svg"}) || header.Width != got.Width || header.Height != got.Height || got.Width <= 0 || got.Height <= 0 {
		t.Fatalf("unexpected root %+v, metadata %d x %d", header, got.Width, got.Height)
	}
	if got.FailedNote != "" || fmt.Sprintf("%x", sha256.Sum256(got.Bytes)) != got.SHA256 {
		t.Fatal("wrong compiled hash or failure note")
	}
	root, err := svgParseXML(got.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func svgTestContains(t *testing.T, got CompiledSVG, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !bytes.Contains(got.Bytes, []byte(want)) {
			t.Errorf("missing %q in %.900s", want, got.Bytes)
		}
	}
}

func svgTestAbsent(t *testing.T, got CompiledSVG, banned ...string) {
	t.Helper()
	lower := strings.ToLower(string(got.Bytes))
	for _, bad := range banned {
		if strings.Contains(lower, strings.ToLower(bad)) {
			t.Errorf("unexpected %q in %.900s", bad, got.Bytes)
		}
	}
}

func svgTestLabels(root *html.Node) []string {
	var labels []string
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.Data != "text" {
			continue
		}
		var b strings.Builder
		for ch := range n.Descendants() {
			if ch.Type == html.TextNode {
				b.WriteString(ch.Data)
			}
		}
		labels = append(labels, b.String())
	}
	return labels
}

func TestSVGDocumentCascade(t *testing.T) {
	got := svgTestInline(t, `<html><body><article class="post" style="--ink: #cc3300">
	<figure class="chart" data-series="log"><svg viewBox="0 0 80 50">
	<g><path id="line" class="past" d="M1 1L4 4" fill="purple" style="stroke: blue"/>
	<text class="label" style="font-size: 13px">A</text></g></svg></figure></article></body></html>`,
		StyleSheetInput{CSS: `/* x */ :root {--ink:#123; --alias:var(--ink); --mono: "IBM Plex Mono", monospace}
	.post {color:var(--ink)} .chart {--ink:#456}
	@media (prefers-color-scheme: dark) { .post {color: white} }
	@media screen and (prefers-color-scheme: light) {
	.post .chart[data-series=log] > svg g :is(.past,.ideal) {stroke:var(--alias) !important; fill:light-dark(var(--ink),white)}
	}
	.post .label {font: 500 12px/1.3 var(--mono); fill:currentColor}
	#other,.past {fill:lime}
	`}, StyleSheetInput{CSS: `.label { font-weight: 200 } #line {stroke:black}`, IsInline: true})
	svgTestCheck(t, got)
	svgTestContains(t, got, `stroke="#112233"`, `fill="#445566"`, `fill="#cc3300"`, `font-family="&#34;IBM Plex Mono&#34;, monospace"`, `font-size="13px"`, `font-weight="500"`)
	svgTestAbsent(t, got, "var(", "light-dark(", "!important", "currentColor", " style=")
}

func TestSVGCustomPropertiesAndColors(t *testing.T) {
	for _, tc := range []struct{ css, want string }{
		{"--a:var(--b);--b:var(--a);fill:var(--a, #bcd)", "#bbccdd"},
		{"--one:var(--one, #123);fill:var(--one, red)", "#ff0000"},
		{"fill:var(--none, var(--also-missing, rgba(10 20 30 / 50%)))", "#0a141e80"},
		{"fill:light-dark(color-mix(in srgb, #5f5d57 38%, #fbfaf8),#000)", "#c0bebb"},
		{"fill:color-mix(in srgb,transparent,blue 40%)", "#0000ff66"},
		{"fill:color-mix(in srgb,25% red, 75% blue)", "#4000bf"},
		{"--ink:200 80 99;fill:rgb(var(--ink))", "#c85063"},
		{"fill:hsl(240,100%,50%)", "#0000ff"},
		{"fill:currentColor;color:light-dark(#123, white)", "#112233"},
		{"--light:initial;--dark: ;fill:var(--light,#175) var(--dark,#ffe)", "#117755"},
	} {
		t.Run(tc.css, func(t *testing.T) {
			got := svgTestInline(t, `<svg viewBox="0 0 4 4"><circle cx="1" cy="1" r="1" style="`+tc.css+`"/></svg>`)
			svgTestContains(t, got, `fill="`+tc.want+`"`)
		})
	}
}

func TestSVGPatternInheritsFromDefinition(t *testing.T) {
	got := svgTestInline(t, `<article class="site"><svg viewBox="0 0 80 50">
	<defs><pattern id="hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
	<line y2="6" stroke="currentColor" stroke-opacity=".4"/></pattern></defs>
	<rect class="bar" width="30" height="25" fill="url(#hatch)"/></svg></article>`,
		StyleSheetInput{CSS: `:root{--ink:#111}.site{color:var(--ink);--ink:#302f2b;--secondary:#5f5d57}
	.bar{color:#ff0000;stroke:color-mix(in srgb,var(--secondary) 55%,#fbfaf8)}`})
	svgTestContains(t, got, `<line stroke="#302f2b" stroke-opacity="0.4"`, `<rect color="#ff0000" fill="url(#hatch)"`, `stroke="#a5a49f"`, `patternTransform="rotate(45)"`)
	svgTestAbsent(t, got, "currentColor", "var(", "color-mix(")
}

func TestSVGStyleOrderAndConcurrency(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<svg viewBox="0 0 60 20"><style>.a { fill:red }</style><text class="a">Label</text></svg>`))
	if err != nil {
		t.Fatal(err)
	}
	var svg *html.Node
	for n := range doc.Descendants() {
		if n.Data == "svg" {
			svg = n
			break
		}
	}
	styles := CompileDocumentStyles([]StyleSheetInput{{CSS: ".a { fill:red }", IsInline: true}, {CSS: ".a { fill:green }"}})
	first, err := CompileInlineSVG(svg, styles)
	if err != nil {
		t.Fatal(err)
	}
	svgTestContains(t, first, `fill="#008000"`)
	for i := range 8 {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			got, err := CompileInlineSVG(svg, styles)
			if err != nil || !reflect.DeepEqual(got, first) {
				t.Fatalf("unstable compilation, err=%v", err)
			}
		})
	}
}

// The frozen article and its six stylesheet files are external test data.
// Set WZYRM_ARTICLE_FIXTURES when running outside the article fidelity workspace.
func TestSVGHatcheryFigures(t *testing.T) {
	dir := os.Getenv("WZYRM_ARTICLE_FIXTURES")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Skip("set WZYRM_ARTICLE_FIXTURES to run the frozen corpus")
		}
		matches, err := filepath.Glob(filepath.Join(home, ".gemini", "antigravity-cli", "brain", "*", "scratch", "hillclimb-article-fidelity", "fixtures", "hatchery-article.html"))
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) == 0 {
			t.Skip("set WZYRM_ARTICLE_FIXTURES to run the frozen corpus")
		}
		dir = filepath.Dir(matches[0])
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	doc, err := html.Parse(bytes.NewReader(read("hatchery-article.html")))
	if err != nil {
		t.Fatal(err)
	}
	var sheets []StyleSheetInput
	var diagrams []*html.Node
	icons := 0
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "link" && getAttr(n, "rel") == "stylesheet" {
			file := filepath.Base(getAttr(n, "href"))
			sheets = append(sheets, StyleSheetInput{CSS: string(read(filepath.Join("hatchery-css", file)))})
		}
		if n.Data == "svg" {
			if getAttr(n, "role") == "img" {
				diagrams = append(diagrams, n)
			} else {
				icons++
			}
		}
	}
	if len(sheets) != 6 || len(diagrams) != 25 || icons != 5 {
		t.Fatalf("got %d sheets, %d diagrams, %d icons", len(sheets), len(diagrams), icons)
	}
	styles := CompileDocumentStyles(sheets)
	counts := map[string]int{}
	for i, src := range diagrams {
		t.Run(fmt.Sprintf("figure-%02d", i+1), func(t *testing.T) {
			got, err := CompileInlineSVG(src, styles)
			if err != nil {
				t.Fatal(err)
			}
			out := svgTestCheck(t, got)
			if got.AltText != getAttr(src, "aria-label") || getAttr(src, "viewBox") != getAttr(out, "viewBox") || !got.Transparent {
				t.Errorf("incorrect metadata for %q", got.AltText)
			}
			if !reflect.DeepEqual(svgTestLabels(src), svgTestLabels(out)) {
				t.Error("text labels changed")
			}
			svgTestAbsent(t, got, "var(", "light-dark(", "color-mix(", "currentColor", "<a ", "<style", " style=", "https://", "<!--")
			for node := range out.Descendants() {
				if node.Type != html.ElementNode {
					continue
				}
				counts[node.Data]++
				if getAttr(node, "id") != "" {
					counts["ids"]++
				}
				for _, a := range node.Attr {
					if strings.HasPrefix(a.Val, "url(#") {
						counts["ref-"+a.Key]++
					}
				}
				if node.Data == "marker" && getAttr(node, "orient") != "auto-start-reverse" {
					t.Error("lost marker orientation")
				}
				if node.Data == "text" && node.FirstChild != nil && node.FirstChild.Data == "Better" {
					counts["better"]++
				}
				if i == 0 && node.Data == "path" && len(getAttr(node, "d")) != 32056 {
					t.Error("river path was truncated")
				}
			}
			switch i {
			case 0:
				svgTestContains(t, got, `fill="#1f3d9e"`, `height="132"`, `width="640"`)
			case 1:
				svgTestContains(t, got, `stroke="#1f3d9e"`, `stroke-width="2px"`, `fill="none"`, `mask="url(#`, `stop-color="#ffffff"`)
			case 2:
				svgTestContains(t, got, `stroke="#2448ff"`, `stroke="#96938b"`, `font-size="18px"`, `fill="#302f2b"`)
			case 18:
				svgTestContains(t, got, "85.7% · $4.73", "Graphon V1", "Built-in", "Hindsight", "Mem0", "Honcho", "Supermemory", `fill="#2448ff"`, `font-weight="500"`, `font-size="12px"`, "IBM Plex Mono")
			case 21:
				svgTestContains(t, got, `fill="#c0bebb"`, `stroke="#a5a49f"`, `color="#5f5d57"`, `patternTransform="rotate(45)"`)
				if bytes.Count(got.Bytes, []byte(`<line stroke="#302f2b"`)) != 7 {
					t.Errorf("CL-Bench definition and grid colors changed, %.850s", got.Bytes)
				}
			case 23:
				svgTestContains(t, got, `clip-path="url(#`)
			}
		})
	}
	for k, want := range map[string]int{"text": 385, "marker": 35, "defs": 24, "pattern": 4, "linearGradient": 1, "mask": 1, "clipPath": 1, "ids": 42, "ref-marker-end": 43, "ref-marker-start": 5, "ref-fill": 11, "ref-mask": 1, "ref-clip-path": 1, "better": 3} {
		if got := counts[k]; got != want {
			t.Errorf("%s count = %d, want %d", k, got, want)
		}
	}
}
