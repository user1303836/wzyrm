package unfurl

import (
	"strings"
	"testing"
)

func TestVisualCSSPreservesBrowserLayoutAndCascade(t *testing.T) {
	c := collectVisualStyles([]StyleSheetInput{
		{CSS: `@layer base, ui;
		@layer base { :root{--ink:oklch(55% .1 240); --on: ; --paper: light-dark(white,black)}
		[data-theme="dark"] .site { --ink: white } }
		@supports (display:grid) { @container pane (width > 10em) {
		:where(.box):has(.item) { display:grid;grid-template-areas:"label ." "x y"; & > .item { grid-area:x; } }
		} }
		.label[data-kind='alpha']::before {content:"";background:color-mix(in srgb,var(--ink) 14%,var(--paper)); }
		.dark\:text-white:is(.dark *) { color:white }
		#tiny {fill:url("#hatch");clip-path:url(#crop)}
		`},
		{CSS: `@media (prefers-color-scheme:dark) and (width<500px) { .site { color:red } }`},
		{CSS: `.site { color:green }`},
	})
	for _, want := range []string{
		"@layer base, ui;", "@layer base", "@supports (display:grid)", "@container pane (width > 10em)",
		":where(.box):has(.item)", "display:grid", `grid-template-areas:"label ." "x y"`, "& > .item",
		"grid-area:x", `content:""`, "color-mix(", "oklch(", "light-dark(", "--on:", "url(#hatch)", "url(#crop)",
		"@media (prefers-color-scheme:dark) and (width<500px)", `.dark\:text-white:is(.dark *)`,
	} {
		if !strings.Contains(c.css, want) {
			t.Errorf("lost %q in %q", want, c.css)
		}
	}
	if strings.Index(c.css, "color:red") > strings.Index(c.css, "color:green") || c.theme != "dual" {
		t.Fatalf("lost cascade or theme support: %+v", c)
	}
}

func TestVisualCSSDiscardLoadsEvenInNestedOrEscapedValues(t *testing.T) {
	cases := []string{
		`background-image:URL("https://outside.invalid/a")`, `filter:url(//outside.invalid/x)`,
		`cursor:u\72l(/outside),auto`, `list-style-image:u/**/rl(outside)`,
		`--img: image-set("outside" 1x, "x" 2x)`, `mask:-webkit-image-set("outside" 1x)`,
		`background:cross-fade(url(outside),red,50%)`, `background:image('outside', green)`,
		`background:src("outside")`, `content:attr(data-url type(<url>),url(outside))`,
		`width:expression(outside)`, `behavior:outside`, `-moz-binding:outside`,
		`fill:url(#safe) url(outside)`, `stroke:url(data:image/svg+xml,outside)`,
		`background:url(blob:outside)`, `background:url(../outside)`, `fill:var(--a,url(/outside))`,
		`background:uRl(" #outside")`, `background:url(#outside)`,
		`content:"</style><script>outside</script>"`, `--x:outside\` + "\n" + `url(test)`,
	}
	for _, prop := range cases {
		got := visualInlineStyle("display:flex;" + prop + ";color:blue")
		if strings.Contains(got, "outside") || !strings.Contains(got, "display:flex") {
			t.Errorf("unsafe or lost layout for %q: %q", prop, got)
		}
	}
	c := collectVisualStyles([]StyleSheetInput{{CSS: `
		@import "outside" screen;
		@\69mport url(//outside);
		@font-face{font-family:outside;src:url(outside.woff2)}
		@namespace svg url(outside);
		@layer a { @import "outside"; .ok { display:flex; color:blue; background:url("outside"); } }
		@keyframes loop { from { opacity: 0 } }
	`}})
	if strings.Contains(c.css, "outside") || strings.Contains(c.css, "@keyframes") || !strings.Contains(c.css, "display:flex") {
		t.Fatalf("stylesheet filtering = %q", c.css)
	}
}

func TestVisualCSSPreventsViewportFeedback(t *testing.T) {
	got := visualInlineStyle(`position:fixed !important; min-height:100dvh; height:calc(50VH + 2svh + 1.5lvh); width:calc(100vw - 1px); z-index:2; transition:all 2s; animation: forever 2s infinite`)
	if !strings.Contains(got, "position:relative") || strings.Contains(strings.ToLower(got), "vh") || !strings.Contains(got, "100vw") || strings.Contains(got, "transition") || strings.Contains(got, "animation") {
		t.Fatal(got)
	}
}

func TestVisualCSSRemovesViewportHeightsWithoutInflatingFrames(t *testing.T) {
	for _, size := range []string{"100vh", "100dvh!important", "calc(100SVH - 2em)", "max(30px, 99.5lvh)", "100vb", "var(--fallback, 100VH)"} {
		for _, prop := range []string{"height", "min-height", "block-size", "min-block-size"} {
			src := prop + ":72px;" + prop + ":" + size + ";width:90vw;color:navy"
			got := visualInlineStyle(src)
			if got != prop+":72px;width:90vw;color:navy;" {
				t.Errorf("inline %q: %q", src, got)
			}
		}
	}
	css := collectVisualStyles([]StyleSheetInput{{CSS: `:root{--screen:100dvh;--ink:blue}
    @media screen {.page .frame {min-height:5em;min-height:100dvh;height:96px;height:calc(95vh - 2em);width:100%}}
    .frame svg{height:6.5em;max-height:480px;fill:var(--ink)}`}}).css
	for _, bad := range []string{"100vw", "95vw", "dvh", "95vh", "--screen:"} {
		if strings.Contains(css, bad) {
			t.Errorf("retained viewport height %q in %s", bad, css)
		}
	}
	for _, want := range []string{"min-height:5em", "height:96px", "height:6.5em", "max-height:480px", "--ink:blue", "width:100%"} {
		if !strings.Contains(css, want) {
			t.Errorf("lost %q in %s", want, css)
		}
	}
}
