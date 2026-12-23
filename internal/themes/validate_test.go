package themes

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func hasCode(diags []Diagnostic, code string) bool {
	for _, d := range diags {
		if d.Code == code {
			return true
		}
	}
	return false
}

func TestValidateValidCompleteTheme(t *testing.T) {
	css := `/* @wzyrm-theme
 * name: Archive Slate
 * author: @example
 * appearance: dark
 * description: Warm paper and quiet archival typography
 * swatches: #14171c, #1d222a, #4e8df5, #e6e8ec
 */
:root[data-custom-theme="archive-slate"] {
  --bg-canvas: #14171c;
  --accent: #4e8df5;
  background-image: linear-gradient(180deg, #14171c, #1d222a);
}
[data-wzyrm-part="card"] {
  border-radius: calc(var(--radius-card) + 2px);
  content: "@import url(https://not-executed-in-string.example)";
}
/* @import url(https://not-executed-in-comment.example); */
`
	res := Validate("archive-slate", css)
	if !res.Valid {
		t.Fatalf("expected valid theme, got errors: %+v", res.Errors)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("expected zero warnings for complete header, got %+v", res.Warnings)
	}
	if res.Slug != "archive-slate" || res.Meta.Name != "Archive Slate" || res.Meta.Appearance != "dark" || len(res.Revision) != 16 {
		t.Fatalf("unexpected validation result: %+v", res)
	}

	// Ensure JSON structure matches contract (non-null arrays).
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"errors":[]`) || !strings.Contains(string(raw), `"warnings":[]`) {
		t.Fatalf("expected empty JSON arrays for errors/warnings, got %s", string(raw))
	}
}

func TestValidateHeaderDiagnostics(t *testing.T) {
	// Missing header with explicit id -> valid with warning.
	rNoHeader := Validate("minimal", `:root { --accent: #123456; }`)
	if !rNoHeader.Valid || !hasCode(rNoHeader.Warnings, "header.missing") {
		t.Fatalf("expected valid + header.missing warning, got %+v", rNoHeader)
	}

	// Duplicate key, unknown key, invalid appearance, invalid swatch, too many swatches.
	css := `/* @wzyrm-theme
 * name: Test One
 * name: Test Two
 * appearance: neon
 * extra_key: foo
 * swatches: #111, not-a-color, #222, #333, #444, #555
 */
:root { --accent: #111; }
`
	r := Validate("test-one", css)
	if r.Valid {
		t.Fatalf("expected invalid result for bad appearance/swatch, got %+v", r)
	}
	for _, code := range []string{"header.invalid_appearance", "header.invalid_swatch"} {
		if !hasCode(r.Errors, code) {
			t.Errorf("missing expected error %s; got %+v", code, r.Errors)
		}
	}
	for _, code := range []string{"header.duplicate_key", "header.unknown_key", "header.too_many_swatches"} {
		if !hasCode(r.Warnings, code) {
			t.Errorf("missing expected warning %s; got %+v", code, r.Warnings)
		}
	}
}

func TestValidateSyntaxErrors(t *testing.T) {
	cases := []struct {
		name string
		css  string
		code string
	}{
		{"invalid utf8", ":root { --x: \"\xff\"; }", "encoding.invalid_utf8"},
		{"empty", "   \n\t ", "css.empty"},
		{"oversized", ":root { --x: '" + strings.Repeat("a", MaxCSSBytes) + "'; }", "size.too_large"},
		{"unclosed comment", ":root { --x: 1; } /* oops", "css.unclosed_comment"},
		{"unterminated string", ":root { --x: \"hello\n; }", "css.unterminated_string"},
		{"unclosed brace", ":root { --x: 1;", "css.unclosed_delimiter"},
		{"unexpected close brace", ":root { --x: 1; }}", "css.unexpected_close"},
		{"mismatched delimiter", ":root { width: calc(10px]; }", "css.mismatched_delimiter"},
		{"unclosed paren", ":root { width: calc(10px + 2px; }", "css.mismatched_delimiter"},
		{"unclosed url", ":root { background: url(data:image/png;base64,AA", "css.unclosed_url"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Validate("syntax-test", tc.css)
			if r.Valid {
				t.Fatalf("expected invalid result for %s", tc.name)
			}
			if !hasCode(r.Errors, tc.code) {
				t.Fatalf("expected error %s, got %+v", tc.code, r.Errors)
			}
		})
	}
}

func TestValidateResourcePolicyAndCSSEscapes(t *testing.T) {
	rejectCases := []struct {
		name string
		css  string
		code string
	}{
		{"import lowercase", `@import "https://evil.example/a.css"; :root{}`, "policy.import_disallowed"},
		{"IMPORT uppercase", `@IMPORT url("https://evil.example/a.css"); :root{}`, "policy.import_disallowed"},
		{"escaped @import", `@\69mport "https://evil.example/a.css"; :root{}`, "policy.import_disallowed"},
		{"escaped @import with trailing space", `@\69 mport "./local.css"; :root{}`, "policy.import_disallowed"},
		{"remote http url", `:root { background: url(http://evil.example/bg.png); }`, "policy.remote_url"},
		{"remote https quoted url", `:root { background: url("https://evil.example/bg.png"); }`, "policy.remote_url"},
		{"protocol-relative url", `:root { background: url(//evil.example/bg.png); }`, "policy.remote_url"},
		{"escaped u\\72l unquoted", `:root { background: u\72l(https://evil.example/bg.png); }`, "policy.remote_url"},
		{"escaped \\75\\72\\6c with space", `:root { background: \75\72\6c (https://evil.example/bg.png); }`, "policy.remote_url"},
		{"escaped URL uppercase", `:root { background: U\52L("ht\74ps://evil.example/bg.png"); }`, "policy.remote_url"},
		{"escaped scheme inside url", `:root { background: url(ht\74ps://evil.example/bg.png); }`, "policy.remote_url"},
		{"javascript scheme", `:root { background: url("javascript:alert(1)"); }`, "policy.unsafe_url_scheme"},
		{"escaped javascript scheme", `:root { background: u\72l("j\61vascript:alert(1)"); }`, "policy.unsafe_url_scheme"},
		{"file scheme", `:root { background: url(file:///etc/passwd); }`, "policy.unsafe_url_scheme"},
		{"relative path", `:root { background: url(/api/v1/blobs/abc); }`, "policy.external_url"},
		{"image-set bare string", `:root { background: image-set("https://evil.example/bg.png" 1x); }`, "policy.remote_url"},
		{"escaped image-set with space", `:root { background: image-\73 et("https://evil.example/bg.png" 1x); }`, "policy.remote_url"},
		{"escaped image-set 6-hex", `:root { background: image-\000073et("https://evil.example/bg.png" 1x); }`, "policy.remote_url"},
		{"font-face src function", `@font-face { font-family: X; src: src("https://evil.example/f.woff2"); }`, "policy.remote_url"},
		{"data text/html", `:root { background: url("data:text/html,<script>alert(1)</script>"); }`, "policy.unsafe_data_uri"},
		{"svg with script tag", `:root { background: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>"); }`, "policy.unsafe_svg"},
		{"svg with onload handler", `:root { background: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg' onload='alert(1)'/>"); }`, "policy.unsafe_svg"},
		{"svg base64 with script", `:root { background: url("data:image/svg+xml;base64,` + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)) + `"); }`, "policy.unsafe_svg"},
		{"svg with foreignObject", `:root { background: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg'><foreignObject><div/></foreignObject></svg>"); }`, "policy.unsafe_svg"},
		{"svg with style @import", `:root { background: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg'><style>@import url(https://evil.example/a.css);</style></svg>"); }`, "policy.import_disallowed"},
		{"svg with external href", `:root { background: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg'><image href='https://evil.example/x.png'/></svg>"); }`, "policy.unsafe_svg"},
		{"svg with entity javascript href", `:root { background: url("data:image/svg+xml;utf8,<svg xmlns='http://www.w3.org/2000/svg'><a href='&#106;avascript:alert(1)'/></svg>"); }`, "policy.unsafe_svg"},
		{"oversized data uri", `:root { background: url("data:image/png;base64,` + base64.StdEncoding.EncodeToString(make([]byte, MaxDataURIBytes+1)) + `"); }`, "policy.data_uri_too_large"},
	}

	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			r := Validate("policy-test", tc.css)
			if r.Valid {
				t.Fatalf("expected invalid for %s, got valid", tc.name)
			}
			if !hasCode(r.Errors, tc.code) {
				t.Fatalf("expected error code %s for %s, got %+v", tc.code, tc.name, r.Errors)
			}
		})
	}
}

func TestValidateAllowsSafeDataImageAndNativeCSS(t *testing.T) {
	// 1x1 transparent PNG
	pngB64 := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNkYAAAAAYAAjCB0C8AAAAASUVORK5CYII="
	svgSafe := `<svg xmlns="http://www.w3.org/2000/svg" width="8" height="8"><defs><linearGradient id="g"><stop offset="0" stop-color="#000"/></linearGradient></defs><rect width="8" height="8" fill="url(#g)"/></svg>`
	svgB64 := base64.StdEncoding.EncodeToString([]byte(svgSafe))

	css := `/* @wzyrm-theme
 * name: Paper Grain
 * appearance: light
 * swatches: #f6f2e7, #20231e
 */
:root[data-custom-theme="paper-grain"] {
  --bg-canvas: #f6f2e7;
  background-image:
    radial-gradient(circle at 20% 20%, rgba(0, 0, 0, 0.03), transparent),
    url("data:image/png;base64,` + pngB64 + `"),
    url("data:image/svg+xml;base64,` + svgB64 + `"),
    image-set(url("data:image/png;base64,` + pngB64 + `") type("image/png") 1x);
  clip-path: url(#local-clip);
}
`
	r := Validate("paper-grain", css)
	if !r.Valid {
		t.Fatalf("expected safe data:image/ and native CSS to pass, got errors: %+v", r.Errors)
	}
}
