package unfurl

import (
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func visualTestUnit(t *testing.T, src string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	unit := findFirstElement(doc, "figure")
	if unit == nil {
		t.Fatal("expected a figure")
	}
	return unit
}

func TestVisualSanitizeInertTree(t *testing.T) {
	root := visualTestUnit(t, `<figure id="wzyrm-site" name="head" data-wzyrm-asset="x" onclick="attack()">
        <div class="flow" style="position:fixed;height:100dvh;display:grid;background:url(//outside)">
          <a href="javascript:attack()" target="_top" ping="//outside" id="querySelector" name="body">Open</a>
          <a href="#local" download>Local</a>
          <div id="doCumentElement" data-kind="after" data-href="//outside" data-wzyrm-injected="yes"></div>
          <img id="images" src="/chart.png" srcset="/wide.png 1400w" onerror="attack()" data-wzyrm-asset="x" alt="Pixels">
          <form><input name="body" autofocus></form><meta http-equiv="refresh" content="0;url=//outside">
          <script>attack()</script><style>body{color:crimson}</style><iframe srcdoc="attack()"></iframe>
          <svg viewBox="0 0 120 72" aria-hidden="true">
            <a xlink:href="#local" href="//outside"><text x="1" y="2">Label &amp; name</text></a>
            <marker id="arrow"><path d="M0 0L1 1" /></marker>
            <path d="M10 10L30 30" stroke="var(--ink)" marker-end="url(#arrow)" fill="url(//outside)"/>
            <script>attack()</script><set attributeName="href" to="//outside" />
          </svg>
          <math><mfrac><mi>x</mi><mn>2</mn></mfrac><annotation-xml encoding="text/html"><script>attack()</script></annotation-xml></math>
        </div>
    </figure>`)
	base, _ := url.Parse("https://source.test/posts/item")
	content, err := sanitizeVisual(root, nil, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Open", "Local", `class="flow"`, `data-kind="after"`, "display:grid", "position:relative", `data-wzyrm-asset="asset-0"`, `aria-hidden="true"`, `viewBox="0 0 120 72"`, `stroke="var(--ink)"`, `marker-end="url(#arrow)"`, "Label &amp; name", "<mfrac>"} {
		if !strings.Contains(content.html, want) {
			t.Errorf("lost %q in %s", want, content.html)
		}
	}
	for _, bad := range []string{"attack", "outside", "data-wzyrm-injected", " href=", "xlink:", " name=", "src=", "srcset=", "fixed", "dvh", "onclick", "onerror", "wzyrm-site", "querySelector", "doCumentElement", `id="images"`, "<input", "<script", "<meta", "<iframe", "<form", "<style", "<set", "annotation-xml"} {
		if strings.Contains(content.html, bad) {
			t.Errorf("leaked %q in %s", bad, content.html)
		}
	}
	if len(content.assets) != 1 || content.assets["asset-0"].OriginalURL != "https://source.test/wide.png" {
		t.Fatal(content.assets)
	}
}

func TestVisualSanitizeFragmentReferences(t *testing.T) {
	root := visualTestUnit(t, `<figure><svg viewBox="0 0 40 40"><defs><g id="local"><rect width="2" height="2"/></g></defs><use xlink:href="#local"/><use href="https://outside.invalid/s.svg#x"/></svg></figure>`)
	content, err := sanitizeVisual(root, nil, nil, nil)
	if err != nil || strings.Count(content.html, "href=") != 1 || !strings.Contains(content.html, `href="#local"`) {
		t.Fatalf("local references: %v %s", err, content.html)
	}
	root = visualTestUnit(t, `<figure><svg><g id="parent-node"><use href="#parent-node"/></g></svg></figure>`)
	if _, err := sanitizeVisual(root, nil, nil, nil); err == nil {
		t.Fatal("recursive <use> accepted")
	}
}

func TestVisualSanitizeImageBinding(t *testing.T) {
	root := visualTestUnit(t, `<figure><img src="javascript:evil"><img src="//bad:pass@outside.invalid/secret"><img src="#wzyrm-capsule-cap-1">
	<img src="http://localhost/a"><img src="http://[::1]/b"><svg><image href="http://169.254.169.254/secret"/></svg>
    <img src="/a"><img src="/a"><svg><image xlink:href="/b"/></svg></figure>`)
	base, _ := url.Parse("https://source.test/article")
	content, err := sanitizeVisual(root, nil, nil, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(content.assets) != 2 || content.assets["asset-0"].OriginalURL != "https://source.test/a" || content.assets["asset-1"].OriginalURL != "https://source.test/b" || strings.Count(content.html, "asset-0") != 2 || strings.Contains(content.html, "outside") || strings.Contains(content.html, "href") {
		t.Fatalf("%s %+v", content.html, content.assets)
	}
}
