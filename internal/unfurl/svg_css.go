package unfurl

import (
	"encoding/hex"
	"image/color"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/image/colornames"
	"golang.org/x/net/html"
)

// StyleSheetInput is a stylesheet in document order, including embedded style elements.
type StyleSheetInput struct {
	CSS      string
	IsInline bool
}

// CompiledStyleSheet can be shared by concurrent figure extractions.
type CompiledStyleSheet struct {
	rules       map[string][]svgRule
	inline      map[string]bool
	count, size int
}

const (
	svgCSSBytes    = 1536 << 10
	svgCSSMaxRules = 8192
	svgCSSMaxValue = 8192
	svgCSSMaxDepth = 16
)

type svgRule struct {
	sel   svgSelector
	decls []svgDecl
	order int
}

type svgDecl struct {
	name, value string
	important   bool
}

// CompileDocumentStyles parses a bounded subset of screen CSS. It never loads resources.
func CompileDocumentStyles(sheets []StyleSheetInput) *CompiledStyleSheet {
	out := &CompiledStyleSheet{rules: make(map[string][]svgRule), inline: make(map[string]bool)}
	for i, s := range sheets {
		if i >= 256 || out.count >= svgCSSMaxRules {
			break
		}
		if len(s.CSS) > 512<<10 || len(s.CSS) > svgCSSBytes-out.size {
			continue
		}
		out.size += len(s.CSS)
		if s.IsInline {
			out.inline[strings.TrimSpace(s.CSS)] = true
		}
		out.addRules(svgCSSUncomment(s.CSS), 0)
	}
	return out
}

func svgCSSUncomment(s string) string {
	if !strings.Contains(s, "/*") {
		return s
	}
	var b strings.Builder
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if quote != 0 {
			if s[i] == quote {
				quote = 0
			}
		} else if s[i] == '\'' || s[i] == '"' {
			quote = s[i]
		} else if strings.HasPrefix(s[i:], "/*") {
			b.WriteString(s[start:i])
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			i += end + 3
			start = i + 1
		}
	}
	b.WriteString(s[start:])
	return b.String()
}

// Find a delimiter outside strings and balanced component values. Starting just
// after an opener with its closer as delimiter also consumes a whole block.
func svgCSSFind(s, delims string) int {
	var stack [64]byte
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			i++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if depth == 0 && strings.IndexByte(delims, c) >= 0 {
			return i
		}
		switch c {
		case '"', '\'':
			quote = c
		case '(', '[', '{':
			if depth == len(stack) {
				return -1
			}
			stack[depth] = c + 2
			if c == '(' {
				stack[depth] = ')'
			}
			depth++
		case ')', ']', '}':
			if depth == 0 || stack[depth-1] != c {
				return -1
			}
			depth--
		}
	}
	return -1
}

func svgCSSParts(s, sep string, maxParts int) []string {
	var out []string
	for len(out) < maxParts {
		i := svgCSSFind(s, sep)
		if i < 0 {
			return append(out, strings.TrimSpace(s))
		}
		out = append(out, strings.TrimSpace(s[:i]))
		s = s[i+1:]
	}
	return nil
}

func (sheet *CompiledStyleSheet) addRules(s string, depth int) {
	if depth > 8 {
		return
	}
	for len(s) > 0 && sheet.count < svgCSSMaxRules {
		i := svgCSSFind(s, "{;")
		if i < 0 {
			return
		}
		header := strings.TrimSpace(s[:i])
		if s[i] == ';' {
			s = s[i+1:]
			continue
		}
		s = s[i+1:]
		end := svgCSSFind(s, "}")
		if end < 0 {
			return
		}
		body := s[:end]
		s = s[end+1:]
		if len(header) == 0 || len(header) > 8192 {
			continue
		}
		if header[0] == '@' {
			h := strings.ToLower(header)
			if strings.HasPrefix(h, "@layer") || strings.HasPrefix(h, "@media") && svgLightMedia(h[len("@media"):]) {
				sheet.addRules(body, depth+1)
			}
			continue
		}
		decls := svgCSSDeclarations(body)
		if len(decls) == 0 {
			continue
		}
		for _, arm := range svgCSSParts(header, ",", 128) {
			if sheet.count >= svgCSSMaxRules {
				return
			}
			sel, ok := svgParseSelector(arm, 0)
			if !ok {
				continue
			}
			sheet.count++
			key := sel.steps[len(sel.steps)-1].key
			sheet.rules[key] = append(sheet.rules[key], svgRule{sel, decls, sheet.count})
		}
	}
}

func svgLightMedia(s string) bool {
	for _, branch := range svgCSSParts(strings.ToLower(s), ",", 32) {
		rest := strings.Join(strings.Fields(branch), "")
		rest = strings.TrimPrefix(rest, "only")
		if rest == "all" || rest == "screen" {
			return true
		}
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, "screenand"), "alland")
		if rest == "(prefers-color-scheme:light)" || rest == "(prefers-reduced-motion:reduce)" {
			return true
		}
	}
	return false
}

func svgCSSDeclarations(body string) []svgDecl {
	var ds []svgDecl
	for _, field := range svgCSSParts(body, ";", 4096) {
		k, v, ok := strings.Cut(field, ":")
		k = strings.TrimSpace(k)
		if !ok || len(k) == 0 || len(k) > 128 || len(v) > svgCSSMaxValue {
			continue
		}
		if !strings.HasPrefix(k, "--") {
			k = strings.ToLower(k)
			if !svgPresentation(k) && k != "background-color" && k != "background" && k != "font" {
				continue
			}
		}
		v = strings.TrimSpace(v)
		important := false
		if i := strings.LastIndexByte(v, '!'); i >= 0 && strings.EqualFold(strings.TrimSpace(v[i+1:]), "important") {
			v = strings.TrimSpace(v[:i])
			important = true
		}
		ds = append(ds, svgDecl{k, v, important})
	}
	return ds
}

type svgSelector struct {
	steps       []svgSelectorStep
	specificity int
}

type svgSelectorStep struct {
	key   string
	tests []svgSelectorTest
	child bool
}

type svgSelectorTest struct {
	op   byte
	k, v string
	subs []svgSelector
}

func svgCSSIdent(s string) (string, string) {
	i := 0
	for i < len(s) {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i += 2
			continue
		}
		if !(c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 128) {
			break
		}
		i++
	}
	return strings.ReplaceAll(s[:i], `\`, ""), s[i:]
}

func svgParseSelector(s string, depth int) (svgSelector, bool) {
	var sel svgSelector
	if depth > 4 || len(s) > 1024 {
		return sel, false
	}
	s = strings.TrimSpace(s)
	for s != "" {
		if len(sel.steps) >= 16 {
			return sel, false
		}
		var step svgSelectorStep
		if len(sel.steps) > 0 && s[0] == '>' {
			step.child = true
			s = strings.TrimSpace(s[1:])
		}
		for len(s) > 0 && strings.IndexByte(" >\t\n\f\r", s[0]) < 0 {
			var t svgSelectorTest
			t.op = s[0]
			switch t.op {
			case '*':
				s = s[1:]
			case '.', '#':
				t.k, s = svgCSSIdent(s[1:])
				if t.k == "" {
					return sel, false
				}
				if t.op == '#' {
					sel.specificity += 1 << 20
					step.key = "#" + t.k
				} else {
					sel.specificity += 1 << 10
					if !strings.HasPrefix(step.key, "#") {
						step.key = "." + t.k
					}
				}
			case '[':
				end := svgCSSFind(s[1:], "]")
				if end < 0 {
					return sel, false
				}
				a := strings.TrimSpace(s[1 : end+1])
				s = s[end+2:]
				name, op := svgCSSIdent(a)
				if name == "" {
					return sel, false
				}
				t.k = name
				op = strings.TrimSpace(op)
				if op != "" {
					if strings.HasPrefix(op, "~=") {
						t.op = '~'
						op = op[1:]
					} else {
						t.op = '='
					}
					if op[0] != '=' {
						return sel, false
					}
					t.v = strings.TrimSpace(op[1:])
					if len(t.v) >= 2 && (t.v[0] == '\'' || t.v[0] == '"') && t.v[0] == t.v[len(t.v)-1] {
						t.v = t.v[1 : len(t.v)-1]
					}
				}
				sel.specificity += 1 << 10
			case ':':
				t.k, s = svgCSSIdent(s[1:])
				switch t.k {
				case "root", "first-child", "last-child":
					sel.specificity += 1 << 10
				case "is", "where", "not":
					if !strings.HasPrefix(s, "(") {
						return sel, false
					}
					end := svgCSSFind(s[1:], ")")
					if end < 0 {
						return sel, false
					}
					best := 0
					for _, arm := range svgCSSParts(s[1:end+1], ",", 32) {
						sub, ok := svgParseSelector(arm, depth+1)
						if !ok {
							return sel, false
						}
						t.subs = append(t.subs, sub)
						best = max(best, sub.specificity)
					}
					if len(t.subs) == 0 {
						return sel, false
					}
					if t.k != "where" {
						sel.specificity += best
					}
					s = s[end+2:]
				default:
					return sel, false
				}
			default:
				if len(step.tests) > 0 {
					return sel, false
				}
				t.op = 't'
				t.k, s = svgCSSIdent(s)
				if t.k == "" {
					return sel, false
				}
				step.key = strings.ToLower(t.k)
				sel.specificity++
			}
			step.tests = append(step.tests, t)
		}
		if len(step.tests) == 0 {
			return sel, false
		}
		sel.steps = append(sel.steps, step)
		s = strings.TrimSpace(s)
	}
	return sel, len(sel.steps) > 0
}

func svgHasToken(s, k string) bool {
	for word := range strings.FieldsSeq(s) {
		if word == k {
			return true
		}
	}
	return false
}

func (sel svgSelector) matches(n *html.Node, idx int, budget *int) bool {
	if n == nil || n.Type != html.ElementNode || *budget <= 0 {
		return false
	}
	step := sel.steps[idx]
	*budget -= 1 + len(step.tests) + len(n.Attr)/8
	for _, t := range step.tests {
		switch t.op {
		case 't':
			if !strings.EqualFold(n.Data, t.k) {
				return false
			}
		case '.':
			classes := getAttr(n, "class")
			*budget -= len(classes) / 32
			if *budget <= 0 || !svgHasToken(classes, t.k) {
				return false
			}
		case '#':
			if getAttr(n, "id") != t.k {
				return false
			}
		case '[':
			if !hasAttr(n, t.k) {
				return false
			}
		case '=':
			if !hasAttr(n, t.k) || getAttr(n, t.k) != t.v {
				return false
			}
		case '~':
			value := getAttr(n, t.k)
			*budget -= len(value) / 32
			if *budget <= 0 || !svgHasToken(value, t.v) {
				return false
			}
		case ':':
			switch t.k {
			case "root":
				if n.Parent != nil && n.Parent.Type != html.DocumentNode {
					return false
				}
			case "first-child", "last-child":
				first := t.k == "first-child"
				sib := n.PrevSibling
				if !first {
					sib = n.NextSibling
				}
				for sib != nil {
					*budget--
					if *budget <= 0 || sib.Type == html.ElementNode {
						return false
					}
					if first {
						sib = sib.PrevSibling
					} else {
						sib = sib.NextSibling
					}
				}
			default:
				found := false
				for _, sub := range t.subs {
					if sub.matches(n, len(sub.steps)-1, budget) {
						found = true
						break
					}
				}
				if found == (t.k == "not") {
					return false
				}
			}
		}
	}
	if idx == 0 {
		return true
	}
	for p := n.Parent; p != nil && *budget > 0; p = p.Parent {
		if sel.matches(p, idx-1, budget) {
			return true
		}
		if step.child {
			break
		}
	}
	return false
}

func svgPresentation(name string) bool {
	switch name {
	case "color", "fill", "fill-opacity", "fill-rule", "clip-rule", "clip-path", "mask",
		"stroke", "stroke-width", "stroke-linecap", "stroke-linejoin", "stroke-miterlimit",
		"stroke-dasharray", "stroke-dashoffset", "stroke-opacity", "stop-color", "stop-opacity",
		"marker-start", "marker-mid", "marker-end", "opacity", "paint-order", "vector-effect",
		"font-family", "font-size", "font-weight", "font-style", "letter-spacing", "word-spacing",
		"text-anchor", "dominant-baseline", "alignment-baseline", "baseline-shift", "text-decoration",
		"visibility", "display", "shape-rendering", "text-rendering", "direction", "writing-mode":
		return true
	}
	return false
}

func svgInherits(name string) bool {
	switch name {
	case "clip-path", "mask", "opacity", "display", "vector-effect", "stop-color", "stop-opacity",
		"alignment-baseline", "baseline-shift", "text-decoration", "background", "background-color":
		return false
	}
	return true
}

type svgCascade struct {
	sheets []*CompiledStyleSheet
	budget int
}

type svgStyle struct {
	vars  map[string]string
	props map[string]string
	local map[string]string
}

type svgWinner struct {
	svgDecl
	specificity, order int
}

func (c *svgCascade) winners(n *html.Node) map[string]svgWinner {
	out := make(map[string]svgWinner)
	apply := func(key string, w svgWinner) {
		old, exists := out[key]
		if !exists || w.important && !old.important || w.important == old.important &&
			(w.specificity > old.specificity || w.specificity == old.specificity && w.order >= old.order) {
			out[key] = w
		}
	}
	add := func(d svgDecl, spec, order int) {
		w := svgWinner{d, spec, order}
		switch d.name {
		case "font":
			for _, k := range []string{"font-size", "font-family", "font-weight", "font-style"} {
				apply(k, w)
			}
		case "background":
			apply("background-color", w)
		default:
			apply(d.name, w)
		}
	}
	for _, a := range n.Attr {
		if a.Namespace == "" && svgPresentation(a.Key) && len(a.Val) <= svgCSSMaxValue {
			add(svgDecl{name: a.Key, value: a.Val}, 0, 0)
		}
	}
	keys := []string{"", strings.ToLower(n.Data)}
	if id := getAttr(n, "id"); id != "" {
		keys = append(keys, "#"+id)
	}
	for token := range strings.FieldsSeq(getAttr(n, "class")) {
		if len(keys) > 256 {
			break
		}
		keys = append(keys, "."+token)
	}
	for j, s := range c.sheets {
		if s == nil {
			continue
		}
		for _, key := range keys {
			for _, rule := range s.rules[key] {
				if c.budget <= 0 {
					return out
				}
				if rule.sel.matches(n, len(rule.sel.steps)-1, &c.budget) {
					c.budget -= len(rule.decls)
					for _, d := range rule.decls {
						add(d, rule.sel.specificity, j*svgCSSMaxRules+rule.order)
					}
				}
			}
		}
	}
	for _, d := range svgCSSDeclarations(svgCSSUncomment(getAttr(n, "style"))) {
		add(d, 1<<30, 1<<30)
	}
	return out
}

// Custom property substitution happens on the defining element. An inherited
// alias must keep its value when a descendant overrides its source variable.
type svgVars struct {
	decls  map[string]svgWinner
	values map[string]string
	state  map[string]byte
	stack  []string
	budget *int
}

func (v *svgVars) lookup(k string, depth int) (string, bool) {
	w, local := v.decls[k]
	if !local || v.state[k] == 2 || w.value == "inherit" || w.value == "unset" {
		val, ok := v.values[k]
		return val, ok
	}
	if v.state[k] == 1 {
		for i := len(v.stack) - 1; i >= 0; i-- {
			v.state[v.stack[i]] = 3
			if v.stack[i] == k {
				break
			}
		}
		return "", false
	}
	if v.state[k] == 3 || depth > svgCSSMaxDepth {
		return "", false
	}
	v.state[k] = 1
	v.stack = append(v.stack, k)
	res, valid := v.expand(w.value, depth+1)
	v.stack = v.stack[:len(v.stack)-1]
	if !valid || v.state[k] == 3 || res == "initial" {
		delete(v.values, k)
		v.state[k] = 3
		return "", false
	}
	v.state[k] = 2
	v.values[k] = res
	return res, true
}

func (v *svgVars) expand(s string, depth int) (string, bool) {
	*v.budget -= 1 + len(s)/32
	if depth > svgCSSMaxDepth || *v.budget <= 0 {
		return "", false
	}
	var b strings.Builder
	for {
		i := strings.Index(s, "var(")
		if i < 0 {
			break
		}
		b.WriteString(s[:i])
		s = s[i+4:]
		j := svgCSSFind(s, ")")
		if j < 0 {
			return "", false
		}
		k, fallback, hasFallback := strings.Cut(s[:j], ",")
		k = strings.TrimSpace(k)
		if !strings.HasPrefix(k, "--") {
			return "", false
		}
		val, ok := v.lookup(k, depth)
		if !ok && hasFallback {
			val, ok = v.expand(fallback, depth+1)
		}
		if !ok || b.Len()+len(val) > svgCSSMaxValue {
			return "", false
		}
		b.WriteString(val)
		s = s[j+1:]
		*v.budget -= 1 + len(val)/32
		if *v.budget <= 0 {
			return "", false
		}
	}
	if b.Len()+len(s) > svgCSSMaxValue {
		return "", false
	}
	b.WriteString(s)
	return strings.TrimSpace(b.String()), true
}

var svgFontSize = regexp.MustCompile(`(?i)(^|\s)([0-9]*\.?[0-9]+(?:px|pt|em|rem|%))(?:\s*/\s*[^\s]+)?\s+`)

func svgFontPart(value, key string) string {
	m := svgFontSize.FindStringSubmatchIndex(value)
	if m == nil {
		return ""
	}
	switch key {
	case "font-size":
		return value[m[4]:m[5]]
	case "font-family":
		return strings.TrimSpace(value[m[1]:])
	}
	for _, field := range strings.Fields(value[:m[0]]) {
		if key == "font-style" && (field == "italic" || field == "oblique") {
			return field
		}
		if key == "font-weight" {
			if _, err := strconv.Atoi(field); err == nil || field == "bold" || field == "bolder" || field == "lighter" {
				return field
			}
		}
	}
	return "normal"
}

func (c *svgCascade) style(n *html.Node, parent svgStyle) svgStyle {
	winners := c.winners(n)
	keys := slices.Sorted(maps.Keys(winners))
	v := svgVars{decls: winners, values: parent.vars, budget: &c.budget}
	for _, k := range keys {
		if !strings.HasPrefix(k, "--") {
			continue
		}
		if v.state == nil {
			c.budget -= len(parent.vars)
			if c.budget <= 0 {
				break
			}
			v.state = make(map[string]byte)
			v.values = make(map[string]string, len(parent.vars))
			maps.Copy(v.values, parent.vars)
		}
		v.lookup(k, 0)
		if len(v.values) > 2048 {
			c.budget = -1
			break
		}
	}
	st := svgStyle{vars: v.values, props: make(map[string]string), local: make(map[string]string)}
	for k, val := range parent.props {
		if svgInherits(k) {
			st.props[k] = val
		}
	}
	// color must be computed before any currentColor paint on this element.
	for _, k := range append([]string{"color"}, keys...) {
		w, ok := winners[k]
		if !ok || strings.HasPrefix(k, "--") || st.local[k] != "" {
			continue
		}
		val, ok := v.expand(w.value, 0)
		if !ok {
			continue
		}
		if w.name == "font" {
			val = svgFontPart(val, k)
		}
		if val == "inherit" || val == "unset" && svgInherits(k) {
			val = parent.props[k]
		}
		if val == "initial" || val == "unset" {
			switch k {
			case "color", "fill", "stop-color":
				val = "black"
			case "stroke":
				val = "none"
			default:
				continue
			}
		}
		if val = svgSafeProperty(k, val, st.props["color"]); val != "" {
			st.props[k] = val
			st.local[k] = val
		}
	}
	return st
}

func svgColorString(c color.NRGBA) string {
	b := []byte{c.R, c.G, c.B, c.A}
	if c.A == 255 {
		b = b[:3]
	}
	return "#" + hex.EncodeToString(b)
}

func svgColor(s, current string, depth int) (color.NRGBA, bool) {
	var zero color.NRGBA
	if depth > svgCSSMaxDepth || len(s) > 1024 {
		return zero, false
	}
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "currentcolor":
		if current == "" {
			return color.NRGBA{A: 255}, true
		}
		return svgColor(current, "", depth+1)
	case "transparent":
		return zero, true
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		if len(h) == 3 || len(h) == 4 {
			var b strings.Builder
			for _, r := range h {
				b.WriteRune(r)
				b.WriteRune(r)
			}
			h = b.String()
		}
		if len(h) == 6 {
			h += "ff"
		}
		if len(h) != 8 {
			return zero, false
		}
		b, err := hex.DecodeString(h)
		if err != nil {
			return zero, false
		}
		return color.NRGBA{R: b[0], G: b[1], B: b[2], A: b[3]}, true
	}
	if c, ok := colornames.Map[s]; ok {
		return color.NRGBA(c), true
	}
	name, body, ok := strings.Cut(s, "(")
	if !ok || !strings.HasSuffix(body, ")") {
		return zero, false
	}
	body = body[:len(body)-1]
	switch name {
	case "light-dark":
		if parts := svgCSSParts(body, ",", 2); len(parts) == 2 {
			return svgColor(parts[0], current, depth+1)
		}
	case "color-mix":
		parts := svgCSSParts(body, ",", 3)
		if len(parts) != 3 || strings.Join(strings.Fields(parts[0]), " ") != "in srgb" {
			return zero, false
		}
		var colors [2]color.NRGBA
		weights := [2]float64{-1, -1}
		for i, part := range parts[1:] {
			fields := strings.Fields(part)
			if len(fields) > 1 {
				pct := fields[len(fields)-1]
				if strings.HasSuffix(fields[0], "%") {
					pct = fields[0]
					part = strings.TrimPrefix(part, pct)
				}
				if strings.HasSuffix(pct, "%") {
					part = strings.TrimSuffix(part, pct)
					n, ok := svgNumber(strings.TrimSuffix(pct, "%"))
					if !ok || n < 0 || n > 100 {
						return zero, false
					}
					weights[i] = n / 100
				}
			}
			c, ok := svgColor(part, current, depth+1)
			if !ok {
				return zero, false
			}
			colors[i] = c
		}
		x, y := weights[0], weights[1]
		switch {
		case x < 0 && y < 0:
			x, y = .5, .5
		case x < 0:
			x = 1 - y
		case y < 0:
			y = 1 - x
		}
		if x+y == 0 {
			return zero, false
		}
		a, b := colors[0], colors[1]
		p, q := x*float64(a.A), y*float64(b.A)
		if p+q == 0 {
			return zero, true
		}
		mix := func(l, r uint8) uint8 { return uint8(math.Round((p*float64(l) + q*float64(r)) / (p + q))) }
		return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: uint8(math.Round((p + q) / max(1, x+y)))}, true
	case "rgb", "rgba", "hsl", "hsla":
		parts := strings.Fields(strings.NewReplacer(",", " ", "/", " ").Replace(body))
		if len(parts) != 3 && len(parts) != 4 {
			return zero, false
		}
		hsl := name[0] == 'h'
		v := [4]float64{0, 0, 0, 1}
		for i, part := range parts {
			pct := strings.HasSuffix(part, "%")
			if hsl && i == 0 {
				part = strings.TrimSuffix(part, "deg")
			}
			n, ok := svgNumber(strings.TrimSuffix(part, "%"))
			if !ok {
				return zero, false
			}
			switch {
			case hsl && i == 0:
				v[i] = math.Mod(math.Mod(n, 360)+360, 360) / 30
			case pct:
				v[i] = n / 100
			case i == 3:
				v[i] = n
			case hsl:
				return zero, false
			default:
				v[i] = n / 255
			}
		}
		if hsl {
			h, s, l := v[0], v[1], v[2]
			channel := func(n float64) float64 {
				k := math.Mod(n+h, 12)
				return l - s*min(l, 1-l)*max(-1, min(k-3, 9-k, 1))
			}
			v[0], v[1], v[2] = channel(0), channel(8), channel(4)
		}
		ch := func(n float64) uint8 { return uint8(math.Round(min(1, max(0, n)) * 255)) }
		return color.NRGBA{R: ch(v[0]), G: ch(v[1]), B: ch(v[2]), A: ch(v[3])}, true
	}
	return zero, false
}
