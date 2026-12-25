package unfurl

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	visualCSSLimit = 2 << 20
	visualMaxRules = 32768
	visualMaxDecls = 131072
)

type visualStyles struct {
	css    string
	theme  string
	hooks  visualThemeHooks
	layout map[string]bool
	paint  map[string]bool
}

var (
	visualProperty      = regexp.MustCompile(`^-?[a-zA-Z][a-zA-Z0-9_-]*$|^--[a-zA-Z0-9_-]+$`)
	visualResource      = regexp.MustCompile(`(?i)(?:url|src|image(?:-set)?|paint|element|expression|cross-fade)\s*\(|(?:javascript|vbscript|data|blob|file|https?):|</style|@import|-moz-binding|behavior\s*:`)
	visualVerticalUnit  = regexp.MustCompile(`(?i)([0-9])(?:[dls]?v(?:h|b|min|max)|cq(?:b|h|min|max))\b`)
	visualLayerName     = regexp.MustCompile(`(?i)^@layer\s+[-_a-z0-9.]+(?:\s*,\s*[-_a-z0-9.]+)*$`)
	visualAtRule        = regexp.MustCompile(`(?i)^@(media|supports|layer|container|scope|property)(?:[\s(]|$)`)
	visualSelectorKey   = regexp.MustCompile(`[.#][-_\pL0-9]+|\[data-[-a-zA-Z0-9_]+`)
	visualLayoutValue   = regexp.MustCompile(`(?i)^(?:inline-)?(?:grid|flex)(?:\s*!important)?$`)
	visualThemeSelector = regexp.MustCompile(`(?i)\[\s*(data-(?:theme|color-mode|color-scheme|bs-theme|mode|scheme|theme-mode))\s*[~^$*|]?=\s*["']?(dark|light|night|day)\b`)
	visualThemeClass    = regexp.MustCompile(`\.(dark|light|theme-dark|theme-light|dark-theme|light-theme|dark-mode|light-mode)(?:[^a-zA-Z0-9_\\-]|$)`)
)

func collectVisualStyles(sheets []StyleSheetInput) visualStyles {
	out := visualStyles{layout: make(map[string]bool), paint: make(map[string]bool)}
	parser := visualCSSParser{styles: &out}
	var buf strings.Builder
	buf.WriteString(VisualStylePrefix)
	left := visualCSSLimit
	for i, sheet := range sheets {
		if i >= 16 || left <= 0 {
			break
		}
		if len(sheet.CSS) > min(left, 512<<10) || !utf8.ValidString(sheet.CSS) {
			continue
		}
		left -= len(sheet.CSS)
		text := svgCSSUncomment(sheet.CSS)
		var rules strings.Builder
		parser.block(&rules, text, "", 0)
		if rules.Len() > 0 && buf.Len()+rules.Len()+1 <= visualCSSLimit {
			buf.WriteString(rules.String())
			buf.WriteByte('\n')
		}
	}
	out.css = buf.String()
	out.theme, out.hooks = visualTheme(out.css)
	return out
}

func visualTheme(css string) (string, visualThemeHooks) {
	h := visualThemeHooks{DarkAttrs: []visualThemeAttribute{}, LightAttrs: []visualThemeAttribute{}, DarkClasses: []string{}, LightClasses: []string{}}
	attrs, classes := map[string]bool{}, map[string]bool{}
	for _, m := range visualThemeSelector.FindAllStringSubmatch(css, 128) {
		name := strings.ToLower(m[1])
		if attrs[name] {
			continue
		}
		attrs[name] = true
		dark, light := "dark", "light"
		if strings.EqualFold(m[2], "night") || strings.EqualFold(m[2], "day") {
			dark, light = "night", "day"
		}
		h.DarkAttrs = append(h.DarkAttrs, visualThemeAttribute{name, dark})
		h.LightAttrs = append(h.LightAttrs, visualThemeAttribute{name, light})
	}
	for _, m := range visualThemeClass.FindAllStringSubmatch(css, 128) {
		dark := strings.ReplaceAll(m[1], "light", "dark")
		if classes[dark] {
			continue
		}
		classes[dark] = true
		h.DarkClasses = append(h.DarkClasses, dark)
		h.LightClasses = append(h.LightClasses, strings.ReplaceAll(dark, "dark", "light"))
	}
	lower := strings.ToLower(css)
	if len(attrs) > 0 || len(classes) > 0 || strings.Contains(lower, "prefers-color-scheme") || strings.Contains(lower, "light-dark(") {
		return "dual", h
	}
	if strings.Contains(strings.Join(strings.Fields(lower), ""), "color-scheme:dark") {
		return "dark_only", h
	}
	return "light_only", h
}

type visualCSSParser struct {
	styles                *visualStyles
	rules, declarations   int
	lastLayout, lastPaint string
}

// Keep grouping rules and nesting in source order. Only the browser interprets
// selectors and computes styles. Never concatenate raw stylesheet fragments.
func (p *visualCSSParser) block(dst *strings.Builder, src, selector string, depth int) {
	if depth > 24 {
		return
	}
	for len(src) > 0 && p.rules < visualMaxRules && p.declarations < visualMaxDecls {
		i := svgCSSFind(src, "{;}")
		if i < 0 {
			if selector != "" {
				p.declaration(dst, selector, src)
			}
			return
		}
		head, delim := strings.TrimSpace(src[:i]), src[i]
		src = src[i+1:]
		if delim == '}' {
			return
		}
		if delim == ';' {
			if selector != "" {
				p.declaration(dst, selector, head)
			} else if len(head) < 8192 && visualLayerName.MatchString(head) {
				dst.WriteString(head)
				dst.WriteByte(';')
				p.rules++
			}
			continue
		}
		end := svgCSSFind(src, "}")
		if end < 0 {
			return
		}
		body := src[:end]
		src = src[end+1:]
		p.rules++
		if !visualPreludeSafe(head) {
			continue
		}
		next := head
		if head[0] == '@' {
			if !visualAtRule.MatchString(head) {
				continue
			}
			if !strings.HasPrefix(strings.ToLower(head), "@property") {
				next = selector
			}
		}
		dst.WriteString(head)
		dst.WriteByte('{')
		p.block(dst, body, next, depth+1)
		dst.WriteByte('}')
	}
}

func visualPreludeSafe(s string) bool {
	if len(s) == 0 || len(s) > 8192 || strings.ContainsAny(s, "\x00{};") || visualResource.MatchString(s) {
		return false
	}
	return visualBalanced(s, true)
}

// Detect malformed strings and component values before joining independently
// sanitized declarations. An unfinished quote must never consume the next rule.
func visualBalanced(s string, selector bool) bool {
	var stack [48]byte
	var quote byte
	depth := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\\' {
			if i+1 >= len(s) || (!selector && quote == 0) || strings.ContainsRune("\r\n\f", rune(s[i+1])) {
				return false
			}
			i++
			continue
		}
		if quote != 0 {
			if ch == '\n' || ch == '\r' || ch == '\f' {
				return false
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '\'', '"':
			quote = ch
		case '(', '[':
			if depth >= len(stack) {
				return false
			}
			stack[depth] = ')'
			if ch == '[' {
				stack[depth] = ']'
			}
			depth++
		case ')', ']':
			if depth == 0 || stack[depth-1] != ch {
				return false
			}
			depth--
		case '{', '}', ';':
			return false
		}
	}
	return quote == 0 && depth == 0
}

func visualInlineStyle(src string) string {
	if len(src) > 32<<10 || !utf8.ValidString(src) {
		return ""
	}
	src = svgCSSUncomment(src)
	var dst strings.Builder
	var p visualCSSParser
	for len(src) > 0 && p.declarations < 256 {
		i := svgCSSFind(src, ";{}")
		if i < 0 {
			p.declaration(&dst, "", src)
			break
		}
		if src[i] != ';' {
			return ""
		}
		p.declaration(&dst, "", src[:i])
		src = src[i+1:]
	}
	return dst.String()
}

func (p *visualCSSParser) declaration(dst *strings.Builder, selector, src string) {
	p.declarations++
	key, value, ok := strings.Cut(src, ":")
	if !ok {
		return
	}
	key = strings.TrimSpace(key)
	if len(key) > 192 || !visualProperty.MatchString(key) {
		return
	}
	custom := strings.HasPrefix(key, "--")
	if !custom {
		key = strings.ToLower(key)
		switch key {
		case "behavior", "-ms-behavior", "-moz-binding", "-webkit-user-modify", "-webkit-app-region", "-webkit-box-reflect", "cursor", "will-change", "view-transition-name":
			return
		}
		if strings.HasPrefix(key, "animation") || strings.HasPrefix(key, "transition") || strings.HasPrefix(key, "-webkit-animation") || strings.HasPrefix(key, "-webkit-transition") {
			return
		}
	}
	value = strings.TrimSpace(value)
	if value == "" && custom {
		value = " "
	} else {
		value = visualCSSValue(key, value)
		if value == "" {
			return
		}
	}
	if p.styles != nil && len(selector) > 0 {
		var hints map[string]bool
		var last *string
		switch {
		case key == "display" && visualLayoutValue.MatchString(value), strings.HasPrefix(key, "grid-template"), key == "grid-area", key == "grid":
			hints, last = p.styles.layout, &p.lastLayout
		case key == "background", key == "background-color", key == "background-image", key == "content", key == "border", key == "border-color", key == "fill", key == "stroke":
			hints, last = p.styles.paint, &p.lastPaint
		}
		if hints != nil && len(hints) < 8192 && *last != selector {
			*last = selector
			for _, m := range visualSelectorKey.FindAllString(selector, 48) {
				hints[m] = true
			}
		}
	}
	dst.WriteString(key)
	dst.WriteByte(':')
	dst.WriteString(value)
	dst.WriteByte(';')
}

func visualCSSValue(key, value string) string {
	if len(value) == 0 || len(value) > 16384 || strings.ContainsAny(value, "\x00{}@") || !visualBalanced(value, false) {
		return ""
	}
	if visualResource.MatchString(value) {
		switch key {
		case "fill", "stroke", "marker", "marker-start", "marker-mid", "marker-end", "mask", "clip-path":
			if m := svgLocalURL.FindStringSubmatch(value); m != nil {
				id := m[1] + m[2] + m[3]
				if visualSafeID(id) {
					return "url(#" + id + ")"
				}
			}
		}
		return ""
	}
	if key == "position" {
		switch strings.ToLower(strings.TrimSpace(strings.SplitN(value, "!", 2)[0])) {
		case "absolute", "relative", "static":
		default:
			return "relative"
		}
	}
	if strings.ContainsAny(value, "vVcC") && visualVerticalUnit.MatchString(value) {
		// An article viewport has no meaningful height inside a frame sized
		// to its content. Drop the override so a prior fixed size can win.
		switch key {
		case "height", "min-height", "max-height", "block-size", "min-block-size", "max-block-size":
			return ""
		}
		if strings.HasPrefix(key, "--") {
			return ""
		}
		value = visualVerticalUnit.ReplaceAllString(value, "${1}vw")
	}
	return value
}
