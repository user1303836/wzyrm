package unfurl

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func svgTestStandalone(t *testing.T, raw string) CompiledSVG {
	t.Helper()
	got, err := SanitizeStandaloneSVG([]byte(raw), len(raw))
	if err != nil {
		t.Fatal(err)
	}
	svgTestCheck(t, got)
	return got
}

func TestSVGStandaloneRoundTrip(t *testing.T) {
	got := svgTestStandalone(t, "\xef\xbb\xbf"+`<?xml version="1.0" encoding="UTF-8"?>
	<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="5 -3 270 42" width="100%" aria-labelledby="heading caption">
	<title id="heading">Latency &amp; load</title><desc id="caption">50 &lt; 100</desc>
	<style><![CDATA[:root{--accent: #145} .item {fill:var(--accent)}]]></style>
	<defs>
	<symbol id="point"><circle cx="5" cy="5" r="3"/></symbol>
	<path id="base" d="M0 0 L90 0"/>
	<linearGradient id="scale"><stop stop-color="red" offset="0"/></linearGradient>
	<linearGradient id="copy" xlink:href="#scale"/>
	</defs>
	<use xlink:href="#point" x="17" y="10" class="item"/>
	<rect x="10" y="5" width="20" height="18" fill="url('#copy')"/>
	<text><textPath href="#base">A &amp; B</textPath></text>
	</svg><!-- end -->`)
	if got.Width != 270 || got.Height != 42 || got.AltText != "Latency & load 50 < 100" || !got.Transparent {
		t.Fatalf("unexpected metadata %dx%d %q transparent=%t", got.Width, got.Height, got.AltText, got.Transparent)
	}
	svgTestContains(t, got, `fill="#114455"`, `href="#point"`, `href="#scale"`, `fill="url(#copy)"`, `href="#base"`, "A &amp; B")
	svgTestAbsent(t, got, "xlink:", "style=", "<style", "<?", "<!--", "<![CDATA")
	again := svgTestStandalone(t, string(got.Bytes))
	if !bytes.Equal(got.Bytes, again.Bytes) {
		t.Fatalf("resanitization changed bytes\n%s\n%s", got.Bytes, again.Bytes)
	}
}

func TestSVGReactFragmentsAndAnchors(t *testing.T) {
	got := svgTestInline(t, `<svg viewBox="0 0 320 50" aria-label="Chart &amp; legend">
	<g aria-hidden="true"><path d="M1 0L5 2" stroke="black"/><text>Better</text></g>
	<a href="javascript:alert(1)" onmouseover="alert(2)" transform="translate(4 2)" fill="teal">
	<text>85.7<!-- -->% · <!-- -->$4.73<tspan x="0" dy="1.2em">A &amp; B &lt; C</tspan></text></a>
	<text><a href="https://offsite.test/">Link<!-- -->ed</a></text>
	</svg>`)
	if got.AltText != "Chart & legend" {
		t.Fatalf("alt = %q", got.AltText)
	}
	svgTestContains(t, got, "Better", "85.7% · $4.73", "A &amp; B &lt; C", "Linked", `fill="#008080"`, `transform="translate(4 2)"`, `dy="1.2em"`)
	svgTestAbsent(t, got, "<a ", "href", "alert", "onmouseover", "aria-hidden", "<!--", "offsite.test")
}

func TestSVGMermaidForeignObjectLabels(t *testing.T) {
	for _, source := range []string{"inline", "standalone"} {
		t.Run(source, func(t *testing.T) {
			raw := `<svg viewBox="0 0 350 80"><g transform="translate(12,8)" fill="none">
			<foreignObject x="10" y="20" width="180" height="40" color="#134">
			<div xmlns="http://www.w3.org/1999/xhtml"><span>Request<!-- -->s &amp; replies</span><br/><strong>&lt;cache&gt;</strong>
			<script>bad()</script><img src="http://offsite.test/track" onerror="bad()"/></div></foreignObject></g></svg>`
			var got CompiledSVG
			if source == "inline" {
				got = svgTestInline(t, raw)
			} else {
				got = svgTestStandalone(t, raw)
			}
			svgTestContains(t, got, `<text `, `x="100"`, `y="40"`, `text-anchor="middle"`, `fill="#113344"`, `transform="translate(12,8)"`, "Requests &amp; replies &lt;cache&gt;")
			svgTestAbsent(t, got, "foreignobject", "<div", "<span", "<img", "<script", "bad()", "offsite.test")
		})
	}
}

func TestSVGBackdrop(t *testing.T) {
	for _, tc := range []struct {
		name, attrs, content string
		transparent          bool
		bg                   string
	}{
		{"light ink", "", `<g color="#fafafa"><text fill="currentColor">Legend</text><path fill="none" stroke="#eee" d="M0 1L4 4"/></g>`, false, "#16181d"},
		{"light line", "", `<line x2="29" stroke="white"/>`, false, "#16181d"},
		{"dark ink", "", `<text>Plain</text>`, true, ""},
		{"existing mat", "", `<rect x="-10" y="24" width="360" height="120" fill="#202020"/><text fill="white">Keys</text>`, false, ""},
		{"translucent", "", `<rect x="-10" y="24" width="360" height="120" fill="#20202088"/>`, true, ""},
		{"partial", "", `<rect x="-10" y="24" width="350" height="120" fill="#202020"/>`, true, ""},
		{"defs ignored", "", `<defs><rect x="-10" y="24" width="360" height="120"/></defs><text fill="white">Key</text>`, false, "#16181d"},
		{"authored background", `style="background: #101520"`, `<text fill="#eee">Legend</text>`, false, "#101520"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := svgTestStandalone(t, `<svg viewBox="-10 24 360 120" `+tc.attrs+`>`+tc.content+`</svg>`)
			if got.Transparent != tc.transparent {
				t.Fatalf("transparent=%t, %s", got.Transparent, got.Bytes)
			}
			if tc.bg != "" {
				first := svgTestCheck(t, got).FirstChild
				if first == nil || first.Data != "rect" || getAttr(first, "x") != "-10" || getAttr(first, "y") != "24" || getAttr(first, "width") != "360" || getAttr(first, "height") != "120" || getAttr(first, "fill") != tc.bg {
					t.Fatalf("wrong full-viewBox backdrop %s", got.Bytes)
				}
			} else {
				svgTestAbsent(t, got, "#16181d")
			}
		})
	}
}

func TestSVGActiveContentAndRemoteResources(t *testing.T) {
	raw := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:evil="urn:evil"
		xml:base="https://evil.test/base" viewBox="0 0 10 10" onload="run()">
		<style>@import "https://evil.test/style";@font-face{font-family:xx;src:url(http://evil.test/font)}
		.bad {stroke:url(//evil.test/r);fill:var(--p);--p:url(http://169.254.169.254/);filter:url(#f)}
		.ok{fill: #abc;stroke-width:expression(run());font-family:url(data:text/html,bad)}</style>
		<script xlink:href="//evil.test">run()</script><evil:script>run()</evil:script>
		<image href="http://127.0.0.1:8080"/><image xlink:href="data:image/svg+xml,bad"/>
		<filter id="f"><feImage href="//evil.test/pixel"/></filter><animate attributeName="href" values="javascript:run()"/>
		<set attributeName="onload" to="run()"/><animateMotion><mpath href="//evil.test/r"/></animateMotion>
		<use href="https://evil.test/file.svg#x"/><use xlink:href="java&#x73;cript:run()"/>
		<g id="bad value" onclick="run()" onbegin="run()" style="clip-path:url(#ok) url(//evil.test)">
		<path class="bad" d="M0 0L2 6" fill="url(data:image/svg+xml,bad)" marker-end="url(#unknown)"/>
		<rect class="ok" id="ok" width="2" height="2" stroke="u\72l(//evil.test)" mask="url(#ok)" filter="url(#f)"/>
		<a href="javascript:run()" target="_blank"><text>Keep me</text></a>
		<text style="fill: url(&#x27;file:///private/secret&#x27;)" font-family="x;src:url(//evil.test)">A &amp; B</text>
		</g></svg>`
	for _, source := range []string{"standalone", "inline"} {
		t.Run(source, func(t *testing.T) {
			var got CompiledSVG
			if source == "inline" {
				got = svgTestInline(t, raw)
			} else {
				got = svgTestStandalone(t, raw)
			}
			svgTestContains(t, got, `fill="#aabbcc"`, "Keep me", "A &amp; B")
			svgTestAbsent(t, got, "<script", "onload", "onclick", "onbegin", "href", "xml:base", "<image", "<feImage", "<filter", "<animate", "<set", "<style", "url(", "javascript:", "evil.test", "data:", "file:", "run()", "169.254", "127.0.0.1", "expression(", "<a ", "<mpath", "<foreignObject")
		})
	}
}

func TestSVGRejectInvalidDocuments(t *testing.T) {
	for name, raw := range map[string]string{
		"doctype":         `<!DOCTYPE svg><svg><text>OK</text></svg>`,
		"billion laughs":  `<!DOCTYPE svg [<!ENTITY a "lol"><!ENTITY b "&a;&a;&a;&a;&a;&a;&a;&a;&a;&a;"><!ENTITY c "&b;&b;&b;&b;&b;&b;&b;&b;&b;&b;">]><svg><text>&c;</text></svg>`,
		"external entity": `<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg><text>&x;</text></svg>`,
		"unknown entity":  `<svg><text>&payload;</text></svg>`,
		"stylesheet PI":   `<?xml-stylesheet href="https://evil.test/style"?><svg><rect/></svg>`,
		"duplicate attr":  `<svg><rect width="2" width="3"/></svg>`,
		"wrong namespace": `<svg xmlns="urn:bad"><rect/></svg>`,
		"two roots":       `<svg><rect/></svg><svg/>`,
		"extra text":      `<svg><rect/></svg>trailing`,
		"truncated":       `<svg><g><text>test`,
		"html":            `<html><svg><rect/></svg></html>`,
		"active only":     `<svg><script>1</script><image href="https://evil.test"/></svg>`,
		"nan":             `<svg viewBox="NaN 0 1 1"><rect/></svg>`,
		"huge viewport":   `<svg viewBox="0 0 30000 30000"><rect/></svg>`,
		"deep":            `<svg>` + strings.Repeat("<g>", 65) + "<rect/>" + strings.Repeat("</g>", 65) + "</svg>",
		"nodes":           "<svg>" + strings.Repeat("<rect/>", 10001) + "</svg>",
		"duplicate id":    `<svg><g id="same"/><path id="same" d="M1 1Z"/></svg>`,
		"use self":        `<svg><use id="x" href="#x"/></svg>`,
		"ancestor":        `<svg><g id="a"><use href="#a"/></g></svg>`,
		"indirect":        `<svg><defs><g id="x"><use href="#y"/></g><g id="y"><use href="#x"/></g></defs><use href="#x"/></svg>`,
		"gradient cycle":  `<svg><defs><linearGradient id="x" href="#y"/><linearGradient id="y" href="#x"/></defs><rect fill="url(#x)"/></svg>`,
		"pattern cycle":   `<svg><pattern id="x"><rect fill="url(#x)"/></pattern><rect fill="url(#x)"/></svg>`,
	} {
		t.Run(name, func(t *testing.T) { svgTestReject(t, raw, len(raw)) })
	}
}

func svgTestReject(t *testing.T, raw string, limit int) {
	t.Helper()
	got, err := SanitizeStandaloneSVG([]byte(raw), limit)
	if err == nil || got.FailedNote == "" || len(got.Bytes) > 0 || got.SHA256 != "" {
		t.Fatalf("rejection returned %v, %.160s", err, got.Bytes)
	}
}

func TestSVGProcessingLimits(t *testing.T) {
	raw := `<svg><rect width="10" height="4"/></svg>`
	svgTestReject(t, raw, len(raw)-1)
	svgTestReject(t, raw, 0)
	var b strings.Builder
	b.WriteString(`<svg><defs><g id="n0"><rect width="1" height="1"/></g>`)
	for i := 1; i <= 19; i++ {
		fmt.Fprintf(&b, `<g id="n%d"><use href="#n%d"/><use href="#n%d"/></g>`, i, i-1, i-1)
	}
	b.WriteString(`</defs><use href="#n19"/></svg>`)
	svgTestReject(t, b.String(), b.Len())
	b.Reset()
	b.WriteString(`<svg><defs><rect id="n0" width="1" height="1"/>`)
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&b, `<use id="n%d" href="#n%d"/>`, i, i-1)
	}
	b.WriteString(`</defs><use href="#n80"/></svg>`)
	svgTestReject(t, b.String(), b.Len())
	if _, err := CompileInlineSVG(nil, nil); err == nil {
		t.Error("accepted nil node")
	}
	root := &html.Node{Type: html.ElementNode, Data: "svg"}
	root.AppendChild(&html.Node{Type: html.TextNode, Data: strings.Repeat("x", svgInlineLimit+1)})
	if _, err := CompileInlineSVG(root, nil); err == nil {
		t.Error("accepted oversized inline SVG")
	}
}

func TestSVGCSSVariableExpansionBound(t *testing.T) {
	var b strings.Builder
	b.WriteString(`<svg><style>:root{--v0:x;`)
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&b, "--v%d:var(--v%d)var(--v%d);", i, i-1, i-1)
	}
	b.WriteString(`}text{fill:var(--v40, #789)}</style><text>Safe</text></svg>`)
	got := svgTestStandalone(t, b.String())
	svgTestContains(t, got, `fill="#778899"`, "Safe")
}
