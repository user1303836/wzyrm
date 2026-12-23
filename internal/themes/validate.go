package themes

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxDataURIBytes        = 128 * 1024
	MaxDataURIEncodedBytes = 256 * 1024
)

type Diagnostic struct {
	Severity   string `json:"severity"` // "error" | "warning"
	Code       string `json:"code"`
	Message    string `json:"message"`
	Line       int    `json:"line,omitempty"`
	Column     int    `json:"column,omitempty"`
	Field      string `json:"field,omitempty"`
	Suggestion string `json:"suggestion,omitempty"`
}

type ValidationResult struct {
	Valid     bool         `json:"valid"`
	Slug      string       `json:"slug,omitempty"`
	Revision  string       `json:"revision,omitempty"`
	SizeBytes int          `json:"size_bytes"`
	Meta      HeaderMeta   `json:"meta"`
	Errors    []Diagnostic `json:"errors"`
	Warnings  []Diagnostic `json:"warnings"`
}

func (r *ValidationResult) addError(d Diagnostic) {
	d.Severity = "error"
	r.Errors = append(r.Errors, d)
	r.Valid = false
}

func (r *ValidationResult) addWarning(d Diagnostic) {
	d.Severity = "warning"
	r.Warnings = append(r.Warnings, d)
}

func ValidateCSS(css string) ValidationResult {
	return Validate("", css)
}

func Validate(requestedID, css string) ValidationResult {
	res := ValidationResult{
		Valid:     true,
		SizeBytes: len(css),
		Meta:      HeaderMeta{Appearance: "light"},
		Errors:    make([]Diagnostic, 0),
		Warnings:  make([]Diagnostic, 0),
	}

	if !utf8.ValidString(css) {
		res.addError(Diagnostic{
			Code:    "encoding.invalid_utf8",
			Message: "Theme CSS must be valid UTF-8.",
		})
		return res
	}

	if len(css) > MaxCSSBytes {
		res.addError(Diagnostic{
			Code:       "size.too_large",
			Message:    fmt.Sprintf("Theme CSS is %d bytes, exceeding the %d-byte limit.", len(css), MaxCSSBytes),
			Suggestion: "Keep the stylesheet at or below 512 KiB.",
		})
	}

	if strings.TrimSpace(css) == "" {
		res.addError(Diagnostic{
			Code:    "css.empty",
			Message: "Theme CSS cannot be empty.",
		})
		return res
	}

	res.Revision = ContentRevision([]byte(css))

	validateHeader(css, &res)

	trimmedID := strings.TrimSpace(requestedID)
	if trimmedID != "" {
		slug, err := ResolveSlug(trimmedID, "")
		if err != nil {
			res.addError(Diagnostic{
				Code:       "slug.invalid",
				Field:      "id",
				Message:    fmt.Sprintf("Invalid theme slug %q.", requestedID),
				Suggestion: "Use lowercase letters, digits, and hyphens (1-48 chars, starting with a letter or digit).",
			})
		} else {
			res.Slug = slug
		}
	} else if res.Meta.Name != "" {
		if slug := SanitizeSlug(res.Meta.Name); ValidSlug(slug) {
			res.Slug = slug
		} else {
			res.addWarning(Diagnostic{
				Code:       "slug.underivable",
				Field:      "name",
				Message:    "Could not derive a valid slug from @wzyrm-theme name; pass an explicit id when installing.",
				Suggestion: "Use ASCII letters or digits in the theme name or provide an explicit id.",
			})
		}
	}

	validateCSSContent(css, &res, 0, 0)
	return res
}

func validateHeader(css string, res *ValidationResult) {
	head := css
	if len(head) > HeaderMaxBytes {
		head = head[:HeaderMaxBytes]
	}

	idx := 0
	found := false
	for {
		relStart := strings.Index(head[idx:], "/*")
		if relStart < 0 {
			break
		}
		start := idx + relStart
		relEnd := strings.Index(head[start+2:], "*/")
		if relEnd < 0 {
			if strings.Contains(head[start+2:], "@wzyrm-theme") {
				line, col := byteOffsetToLineCol(css, start)
				if strings.Index(css[start+2:], "*/") >= 0 {
					res.addError(Diagnostic{
						Code:       "header.exceeds_limit",
						Line:       line,
						Column:     col,
						Message:    fmt.Sprintf("@wzyrm-theme header comment extends beyond the first %d bytes.", HeaderMaxBytes),
						Suggestion: "Keep the @wzyrm-theme header block concise and near the top of the file.",
					})
				} else {
					res.addError(Diagnostic{
						Code:    "header.incomplete",
						Line:    line,
						Column:  col,
						Message: "Unclosed @wzyrm-theme header comment.",
					})
				}
				return
			}
			break
		}
		block := head[start+2 : start+2+relEnd]
		idx = start + 2 + relEnd + 2
		if !strings.Contains(block, "@wzyrm-theme") {
			continue
		}
		found = true
		parseAndValidateHeaderBlock(css, start+2, block, res)
		break
	}

	if !found {
		if len(css) > HeaderMaxBytes && strings.Contains(css[HeaderMaxBytes:], "@wzyrm-theme") {
			res.addWarning(Diagnostic{
				Code:       "header.after_limit",
				Message:    fmt.Sprintf("@wzyrm-theme header appears after the first %d bytes and will be ignored.", HeaderMaxBytes),
				Suggestion: "Move the @wzyrm-theme comment to the top of the stylesheet.",
			})
		} else {
			res.addWarning(Diagnostic{
				Code:       "header.missing",
				Message:    "Missing @wzyrm-theme metadata header block.",
				Suggestion: "Add a /* @wzyrm-theme ... */ header with name, appearance, and swatches.",
			})
		}
	}
}

func parseAndValidateHeaderBlock(fullCSS string, blockStartOffset int, block string, res *ValidationResult) {
	seenKeys := make(map[string]int)
	baseLine, _ := byteOffsetToLineCol(fullCSS, blockStartOffset)
	lines := strings.Split(block, "\n")

	for i, rawLine := range lines {
		lineNum := baseLine + i
		line := strings.TrimSpace(rawLine)
		line = strings.TrimLeft(line, "*")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "@wzyrm-theme") {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			res.addWarning(Diagnostic{
				Code:    "header.malformed_line",
				Line:    lineNum,
				Message: fmt.Sprintf("Unrecognized header line %q (expected 'key: value').", line),
			})
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])

		if prevLine, dup := seenKeys[key]; dup {
			res.addWarning(Diagnostic{
				Code:    "header.duplicate_key",
				Line:    lineNum,
				Field:   key,
				Message: fmt.Sprintf("Duplicate header key %q (previously defined on line %d).", key, prevLine),
			})
		} else {
			seenKeys[key] = lineNum
		}

		if val == "" {
			res.addWarning(Diagnostic{
				Code:    "header.empty_value",
				Line:    lineNum,
				Field:   key,
				Message: fmt.Sprintf("Header field %q has an empty value.", key),
			})
			continue
		}

		switch key {
		case "name":
			if utf8.RuneCountInString(val) > 80 {
				res.addWarning(Diagnostic{
					Code:    "header.value_too_long",
					Line:    lineNum,
					Field:   "name",
					Message: "Header 'name' exceeds 80 characters and will be truncated.",
				})
			}
			res.Meta.Name = truncateRunes(val, 80)
		case "author":
			if utf8.RuneCountInString(val) > 80 {
				res.addWarning(Diagnostic{
					Code:    "header.value_too_long",
					Line:    lineNum,
					Field:   "author",
					Message: "Header 'author' exceeds 80 characters and will be truncated.",
				})
			}
			res.Meta.Author = truncateRunes(val, 80)
		case "description":
			if utf8.RuneCountInString(val) > 200 {
				res.addWarning(Diagnostic{
					Code:    "header.value_too_long",
					Line:    lineNum,
					Field:   "description",
					Message: "Header 'description' exceeds 200 characters and will be truncated.",
				})
			}
			res.Meta.Description = truncateRunes(val, 200)
		case "appearance":
			v := strings.ToLower(val)
			if v != "light" && v != "dark" {
				res.addError(Diagnostic{
					Code:       "header.invalid_appearance",
					Line:       lineNum,
					Field:      "appearance",
					Message:    fmt.Sprintf("Invalid appearance %q (must be 'light' or 'dark').", val),
					Suggestion: "Set 'appearance: light' or 'appearance: dark'.",
				})
			} else {
				res.Meta.Appearance = v
			}
		case "swatches":
			parts := strings.Split(val, ",")
			var sw []string
			for _, part := range parts {
				c := strings.TrimSpace(part)
				if !hexColorRe.MatchString(c) {
					res.addError(Diagnostic{
						Code:       "header.invalid_swatch",
						Line:       lineNum,
						Field:      "swatches",
						Message:    fmt.Sprintf("Invalid swatch color %q (expected #RGB or #RRGGBB).", c),
						Suggestion: "Provide 1-4 comma-separated hex colors such as #f6f2e7, #275343.",
					})
					continue
				}
				if len(sw) < 4 {
					sw = append(sw, c)
				}
			}
			if len(parts) > 4 {
				res.addWarning(Diagnostic{
					Code:    "header.too_many_swatches",
					Line:    lineNum,
					Field:   "swatches",
					Message: fmt.Sprintf("Header specifies %d swatches; only the first 4 are used.", len(parts)),
				})
			}
			res.Meta.Swatches = sw
		default:
			res.addWarning(Diagnostic{
				Code:    "header.unknown_key",
				Line:    lineNum,
				Field:   key,
				Message: fmt.Sprintf("Unknown @wzyrm-theme header key %q.", key),
			})
		}
	}

	if _, ok := seenKeys["name"]; !ok {
		res.addWarning(Diagnostic{
			Code:    "header.missing_name",
			Field:   "name",
			Message: "@wzyrm-theme header omits 'name'.",
		})
	}
	if _, ok := seenKeys["appearance"]; !ok {
		res.addWarning(Diagnostic{
			Code:    "header.missing_appearance",
			Field:   "appearance",
			Message: "@wzyrm-theme header omits 'appearance' (defaulting to 'light').",
		})
	}
	if _, ok := seenKeys["swatches"]; !ok {
		res.addWarning(Diagnostic{
			Code:    "header.missing_swatches",
			Field:   "swatches",
			Message: "@wzyrm-theme header omits 'swatches'.",
		})
	}
}

func byteOffsetToLineCol(s string, offset int) (int, int) {
	if offset > len(s) {
		offset = len(s)
	}
	line, col := 1, 1
	for i := 0; i < offset; {
		b := s[i]
		if b == '\r' {
			line++
			col = 1
			if i+1 < offset && s[i+1] == '\n' {
				i += 2
			} else {
				i++
			}
			continue
		}
		if b == '\n' || b == '\f' {
			line++
			col = 1
			i++
			continue
		}
		_, w := utf8.DecodeRuneInString(s[i:])
		i += w
		col++
	}
	return line, col
}

// --- CSS Syntax Module Level 3 Tokenizer ---

type cssTokKind int

const (
	tokEOF cssTokKind = iota
	tokComment
	tokWhitespace
	tokIdent
	tokFunction
	tokAtKeyword
	tokHash
	tokString
	tokBadString
	tokURL
	tokBadURL
	tokLBrace
	tokRBrace
	tokLParen
	tokRParen
	tokLBracket
	tokRBracket
	tokOther
)

type cssToken struct {
	Kind  cssTokKind
	Value string
	Line  int
	Col   int
}

type cssLexer struct {
	src    string
	pos    int
	line   int
	col    int
	errors []Diagnostic
}

func newCSSLexer(src string) *cssLexer {
	return &cssLexer{src: src, line: 1, col: 1}
}

func (l *cssLexer) eof() bool {
	return l.pos >= len(l.src)
}

func (l *cssLexer) peekByte(offset int) byte {
	if l.pos+offset >= len(l.src) {
		return 0
	}
	return l.src[l.pos+offset]
}

func (l *cssLexer) peekRune() (rune, int) {
	if l.pos >= len(l.src) {
		return 0, 0
	}
	return utf8.DecodeRuneInString(l.src[l.pos:])
}

func (l *cssLexer) nextRune() rune {
	if l.pos >= len(l.src) {
		return 0
	}
	b := l.src[l.pos]
	if b == '\r' {
		l.pos++
		if l.pos < len(l.src) && l.src[l.pos] == '\n' {
			l.pos++
		}
		l.line++
		l.col = 1
		return '\n'
	}
	if b == '\n' || b == '\f' {
		l.pos++
		l.line++
		l.col = 1
		return '\n'
	}
	r, w := utf8.DecodeRuneInString(l.src[l.pos:])
	l.pos += w
	l.col++
	return r
}

func isCSSWhitespaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

func isCSSNewlineByte(b byte) bool {
	return b == '\n' || b == '\r' || b == '\f'
}

func isHexByte(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func hexVal(b byte) rune {
	switch {
	case b >= '0' && b <= '9':
		return rune(b - '0')
	case b >= 'a' && b <= 'f':
		return rune(b-'a') + 10
	default:
		return rune(b-'A') + 10
	}
}

func isIdentStartRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_' || r >= 0x80
}

func isIdentRune(r rune) bool {
	return isIdentStartRune(r) || (r >= '0' && r <= '9') || r == '-'
}

func (l *cssLexer) startsValidEscapeAt(offset int) bool {
	if l.pos+offset >= len(l.src) || l.src[l.pos+offset] != '\\' {
		return false
	}
	if l.pos+offset+1 >= len(l.src) {
		return false
	}
	return !isCSSNewlineByte(l.src[l.pos+offset+1])
}

func (l *cssLexer) wouldStartIdentAt(offset int) bool {
	if l.pos+offset >= len(l.src) {
		return false
	}
	b := l.src[l.pos+offset]
	if b == '-' {
		if l.pos+offset+1 >= len(l.src) {
			return false
		}
		b2 := l.src[l.pos+offset+1]
		if b2 == '-' {
			return true
		}
		if b2 == '\\' {
			return l.startsValidEscapeAt(offset + 1)
		}
		r, _ := utf8.DecodeRuneInString(l.src[l.pos+offset+1:])
		return isIdentStartRune(r)
	}
	if b == '\\' {
		return l.startsValidEscapeAt(offset)
	}
	r, _ := utf8.DecodeRuneInString(l.src[l.pos+offset:])
	return isIdentStartRune(r)
}

// consumeEscape assumes the leading '\' has already been consumed.
func (l *cssLexer) consumeEscape() rune {
	if l.eof() {
		return unicode.ReplacementChar
	}
	if isHexByte(l.peekByte(0)) {
		var cp rune
		for i := 0; i < 6 && !l.eof() && isHexByte(l.peekByte(0)); i++ {
			b := l.peekByte(0)
			l.nextRune()
			cp = cp*16 + hexVal(b)
		}
		if !l.eof() && isCSSWhitespaceByte(l.peekByte(0)) {
			l.nextRune()
		}
		if cp == 0 || cp > unicode.MaxRune || (cp >= 0xD800 && cp <= 0xDFFF) {
			return unicode.ReplacementChar
		}
		return cp
	}
	return l.nextRune()
}

func (l *cssLexer) consumeIdent() string {
	var sb strings.Builder
	for !l.eof() {
		if l.startsValidEscapeAt(0) {
			l.nextRune() // consume '\'
			sb.WriteRune(l.consumeEscape())
			continue
		}
		r, _ := l.peekRune()
		if isIdentRune(r) {
			sb.WriteRune(l.nextRune())
			continue
		}
		break
	}
	return sb.String()
}

func (l *cssLexer) consumeString(quote byte, startLine, startCol int) cssToken {
	l.nextRune() // consume opening quote
	var sb strings.Builder
	for !l.eof() {
		b := l.peekByte(0)
		if b == quote {
			l.nextRune()
			return cssToken{Kind: tokString, Value: sb.String(), Line: startLine, Col: startCol}
		}
		if isCSSNewlineByte(b) {
			l.errors = append(l.errors, Diagnostic{
				Severity: "error",
				Code:     "css.unterminated_string",
				Line:     startLine,
				Column:   startCol,
				Message:  "Unterminated CSS string literal.",
			})
			return cssToken{Kind: tokBadString, Value: sb.String(), Line: startLine, Col: startCol}
		}
		if b == '\\' {
			l.nextRune()
			if l.eof() {
				break
			}
			if isCSSNewlineByte(l.peekByte(0)) {
				l.nextRune() // escaped newline continuation
				continue
			}
			sb.WriteRune(l.consumeEscape())
			continue
		}
		sb.WriteRune(l.nextRune())
	}
	l.errors = append(l.errors, Diagnostic{
		Severity: "error",
		Code:     "css.unterminated_string",
		Line:     startLine,
		Column:   startCol,
		Message:  "Unterminated CSS string literal at end of file.",
	})
	return cssToken{Kind: tokBadString, Value: sb.String(), Line: startLine, Col: startCol}
}

func (l *cssLexer) consumeUnquotedURL(startLine, startCol int) cssToken {
	for !l.eof() && isCSSWhitespaceByte(l.peekByte(0)) {
		l.nextRune()
	}
	var sb strings.Builder
	for !l.eof() {
		b := l.peekByte(0)
		if b == ')' {
			l.nextRune()
			return cssToken{Kind: tokURL, Value: sb.String(), Line: startLine, Col: startCol}
		}
		if isCSSWhitespaceByte(b) {
			for !l.eof() && isCSSWhitespaceByte(l.peekByte(0)) {
				l.nextRune()
			}
			if !l.eof() && l.peekByte(0) == ')' {
				l.nextRune()
				return cssToken{Kind: tokURL, Value: sb.String(), Line: startLine, Col: startCol}
			}
			l.consumeBadURLRemnants()
			l.errors = append(l.errors, Diagnostic{
				Severity: "error",
				Code:     "css.bad_url",
				Line:     startLine,
				Column:   startCol,
				Message:  "Malformed unquoted url(...) token.",
			})
			return cssToken{Kind: tokBadURL, Value: sb.String(), Line: startLine, Col: startCol}
		}
		if b == '"' || b == '\'' || b == '(' || (b <= 0x08 || b == 0x0B || (b >= 0x0E && b <= 0x1F) || b == 0x7F) {
			l.consumeBadURLRemnants()
			l.errors = append(l.errors, Diagnostic{
				Severity: "error",
				Code:     "css.bad_url",
				Line:     startLine,
				Column:   startCol,
				Message:  "Invalid character inside unquoted url(...) token.",
			})
			return cssToken{Kind: tokBadURL, Value: sb.String(), Line: startLine, Col: startCol}
		}
		if b == '\\' {
			if l.startsValidEscapeAt(0) {
				l.nextRune()
				sb.WriteRune(l.consumeEscape())
				continue
			}
			l.consumeBadURLRemnants()
			l.errors = append(l.errors, Diagnostic{
				Severity: "error",
				Code:     "css.bad_url",
				Line:     startLine,
				Column:   startCol,
				Message:  "Invalid escape inside unquoted url(...) token.",
			})
			return cssToken{Kind: tokBadURL, Value: sb.String(), Line: startLine, Col: startCol}
		}
		sb.WriteRune(l.nextRune())
	}
	l.errors = append(l.errors, Diagnostic{
		Severity: "error",
		Code:     "css.unclosed_url",
		Line:     startLine,
		Column:   startCol,
		Message:  "Unclosed url(...) token at end of file.",
	})
	return cssToken{Kind: tokBadURL, Value: sb.String(), Line: startLine, Col: startCol}
}

func (l *cssLexer) consumeBadURLRemnants() {
	for !l.eof() {
		if l.startsValidEscapeAt(0) {
			l.nextRune()
			l.consumeEscape()
			continue
		}
		r := l.nextRune()
		if r == ')' {
			return
		}
	}
}

func (l *cssLexer) nextToken() cssToken {
	if l.eof() {
		return cssToken{Kind: tokEOF, Line: l.line, Col: l.col}
	}

	startLine, startCol := l.line, l.col
	b := l.peekByte(0)

	// Comments
	if b == '/' && l.peekByte(1) == '*' {
		l.nextRune()
		l.nextRune()
		for !l.eof() {
			if l.peekByte(0) == '*' && l.peekByte(1) == '/' {
				l.nextRune()
				l.nextRune()
				return cssToken{Kind: tokComment, Line: startLine, Col: startCol}
			}
			l.nextRune()
		}
		l.errors = append(l.errors, Diagnostic{
			Severity: "error",
			Code:     "css.unclosed_comment",
			Line:     startLine,
			Column:   startCol,
			Message:  "Unclosed CSS block comment.",
		})
		return cssToken{Kind: tokComment, Line: startLine, Col: startCol}
	}

	// Whitespace
	if isCSSWhitespaceByte(b) {
		for !l.eof() && isCSSWhitespaceByte(l.peekByte(0)) {
			l.nextRune()
		}
		return cssToken{Kind: tokWhitespace, Line: startLine, Col: startCol}
	}

	// Strings
	if b == '"' || b == '\'' {
		return l.consumeString(b, startLine, startCol)
	}

	// Hash
	if b == '#' {
		l.nextRune()
		if !l.eof() && (isIdentRune(func() rune { r, _ := l.peekRune(); return r }()) || l.startsValidEscapeAt(0)) {
			val := l.consumeIdent()
			return cssToken{Kind: tokHash, Value: val, Line: startLine, Col: startCol}
		}
		return cssToken{Kind: tokOther, Value: "#", Line: startLine, Col: startCol}
	}

	// At-keyword
	if b == '@' {
		if l.wouldStartIdentAt(1) {
			l.nextRune()
			val := l.consumeIdent()
			return cssToken{Kind: tokAtKeyword, Value: val, Line: startLine, Col: startCol}
		}
		l.nextRune()
		return cssToken{Kind: tokOther, Value: "@", Line: startLine, Col: startCol}
	}

	// Delimiters
	switch b {
	case '{':
		l.nextRune()
		return cssToken{Kind: tokLBrace, Value: "{", Line: startLine, Col: startCol}
	case '}':
		l.nextRune()
		return cssToken{Kind: tokRBrace, Value: "}", Line: startLine, Col: startCol}
	case '(':
		l.nextRune()
		return cssToken{Kind: tokLParen, Value: "(", Line: startLine, Col: startCol}
	case ')':
		l.nextRune()
		return cssToken{Kind: tokRParen, Value: ")", Line: startLine, Col: startCol}
	case '[':
		l.nextRune()
		return cssToken{Kind: tokLBracket, Value: "[", Line: startLine, Col: startCol}
	case ']':
		l.nextRune()
		return cssToken{Kind: tokRBracket, Value: "]", Line: startLine, Col: startCol}
	}

	// Ident / Function / URL
	if l.wouldStartIdentAt(0) {
		ident := l.consumeIdent()
		if !l.eof() && l.peekByte(0) == '(' {
			l.nextRune() // consume '('
			if strings.EqualFold(ident, "url") {
				// Peek past whitespace to decide quoted url("...") vs unquoted url(...)
				savePos, saveLine, saveCol := l.pos, l.line, l.col
				for !l.eof() && isCSSWhitespaceByte(l.peekByte(0)) {
					l.nextRune()
				}
				if !l.eof() && (l.peekByte(0) == '"' || l.peekByte(0) == '\'') {
					l.pos, l.line, l.col = savePos, saveLine, saveCol
					return cssToken{Kind: tokFunction, Value: ident, Line: startLine, Col: startCol}
				}
				l.pos, l.line, l.col = savePos, saveLine, saveCol
				return l.consumeUnquotedURL(startLine, startCol)
			}
			return cssToken{Kind: tokFunction, Value: ident, Line: startLine, Col: startCol}
		}
		return cssToken{Kind: tokIdent, Value: ident, Line: startLine, Col: startCol}
	}

	// Any other rune
	r := l.nextRune()
	return cssToken{Kind: tokOther, Value: string(r), Line: startLine, Col: startCol}
}

func (l *cssLexer) tokenizeAll() []cssToken {
	var out []cssToken
	for {
		tok := l.nextToken()
		if tok.Kind == tokEOF {
			break
		}
		out = append(out, tok)
	}
	return out
}

type openDelim struct {
	kind     byte // '{', '(', '['
	funcName string
	line     int
	col      int
}

func validateCSSContent(css string, res *ValidationResult, depth int, lineOffset int) {
	lexer := newCSSLexer(css)
	tokens := lexer.tokenizeAll()
	for _, errDiag := range lexer.errors {
		if lineOffset > 0 && errDiag.Line > 0 {
			errDiag.Line += lineOffset
		}
		res.addError(errDiag)
	}

	var stack []openDelim
	for _, tok := range tokens {
		line := tok.Line
		if lineOffset > 0 && line > 0 {
			line += lineOffset
		}
		switch tok.Kind {
		case tokLBrace:
			stack = append(stack, openDelim{kind: '{', line: line, col: tok.Col})
		case tokLParen:
			stack = append(stack, openDelim{kind: '(', line: line, col: tok.Col})
		case tokLBracket:
			stack = append(stack, openDelim{kind: '[', line: line, col: tok.Col})
		case tokFunction:
			fn := strings.ToLower(tok.Value)
			stack = append(stack, openDelim{kind: '(', funcName: fn, line: line, col: tok.Col})
			if fn == "expression" {
				res.addError(Diagnostic{
					Code:    "policy.unsafe_function",
					Line:    line,
					Column:  tok.Col,
					Message: "CSS expression() is disallowed.",
				})
			}
		case tokRBrace, tokRParen, tokRBracket:
			want := byte('{')
			gotChar := byte('}')
			if tok.Kind == tokRParen {
				want = '('
				gotChar = ')'
			} else if tok.Kind == tokRBracket {
				want = '['
				gotChar = ']'
			}
			if len(stack) == 0 {
				res.addError(Diagnostic{
					Code:    "css.unexpected_close",
					Line:    line,
					Column:  tok.Col,
					Message: fmt.Sprintf("Unexpected closing %q without a matching opener.", gotChar),
				})
				continue
			}
			top := stack[len(stack)-1]
			if top.kind != want {
				res.addError(Diagnostic{
					Code:    "css.mismatched_delimiter",
					Line:    line,
					Column:  tok.Col,
					Message: fmt.Sprintf("Mismatched closing %q (opened %q at line %d, col %d).", gotChar, top.kind, top.line, top.col),
				})
				// Try to resynchronize if matching opener exists lower in stack.
				for i := len(stack) - 2; i >= 0; i-- {
					if stack[i].kind == want {
						stack = stack[:i]
						break
					}
				}
				continue
			}
			stack = stack[:len(stack)-1]

		case tokAtKeyword:
			if strings.EqualFold(tok.Value, "import") {
				res.addError(Diagnostic{
					Code:       "policy.import_disallowed",
					Line:       line,
					Column:     tok.Col,
					Message:    "@import rules are disallowed in portable offline-safe themes.",
					Suggestion: "Inline all rules inside the single theme CSS file without external imports.",
				})
			}

		case tokURL:
			validateResourceURL(tok.Value, line, tok.Col, res, depth)

		case tokString:
			// Check direct string arguments of url(), src(), image(), image-set(), -webkit-image-set().
			if len(stack) > 0 {
				fn := stack[len(stack)-1].funcName
				switch fn {
				case "url", "src", "image", "image-set", "-webkit-image-set":
					validateResourceURL(tok.Value, line, tok.Col, res, depth)
				}
			}
		}
	}

	for _, unclosed := range stack {
		res.addError(Diagnostic{
			Code:    "css.unclosed_delimiter",
			Line:    unclosed.line,
			Column:  unclosed.col,
			Message: fmt.Sprintf("Unclosed %q opened at line %d, col %d.", unclosed.kind, unclosed.line, unclosed.col),
		})
	}
}

func stripURLControlChars(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b == '\t' || b == '\n' || b == '\r' {
			continue
		}
		sb.WriteByte(b)
	}
	return strings.TrimSpace(sb.String())
}

func extractURLScheme(s string) (string, bool) {
	if s == "" {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b == ':' {
			if i == 0 {
				return "", false
			}
			return strings.ToLower(s[:i]), true
		}
		if i == 0 {
			if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')) {
				return "", false
			}
		} else {
			if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.') {
				return "", false
			}
		}
	}
	return "", false
}

func validateResourceURL(raw string, line, col int, res *ValidationResult, depth int) {
	cleaned := stripURLControlChars(raw)
	if cleaned == "" || strings.HasPrefix(cleaned, "#") {
		return
	}
	if strings.HasPrefix(cleaned, "//") {
		res.addError(Diagnostic{
			Code:       "policy.remote_url",
			Line:       line,
			Column:     col,
			Message:    "Protocol-relative remote URLs are disallowed in portable offline-safe themes.",
			Suggestion: "Use CSS gradients/patterns or a bounded safe data:image/ URI.",
		})
		return
	}

	scheme, hasScheme := extractURLScheme(cleaned)
	if !hasScheme {
		res.addError(Diagnostic{
			Code:       "policy.external_url",
			Line:       line,
			Column:     col,
			Message:    fmt.Sprintf("External or relative resource URL %q is disallowed in portable offline-safe themes.", truncateRunes(cleaned, 80)),
			Suggestion: "Use CSS-native values or a bounded safe data:image/ URI.",
		})
		return
	}

	switch scheme {
	case "http", "https":
		res.addError(Diagnostic{
			Code:       "policy.remote_url",
			Line:       line,
			Column:     col,
			Message:    fmt.Sprintf("Remote %s:// URLs are disallowed in portable offline-safe themes.", scheme),
			Suggestion: "Remove remote resource references; themes must work offline.",
		})
	case "data":
		if depth > 0 {
			res.addError(Diagnostic{
				Code:    "policy.unsafe_svg",
				Line:    line,
				Column:  col,
				Message: "Nested data: URIs inside embedded SVG styles are disallowed.",
			})
			return
		}
		validateDataImageURI(cleaned, line, col, res)
	default:
		res.addError(Diagnostic{
			Code:    "policy.unsafe_url_scheme",
			Line:    line,
			Column:  col,
			Message: fmt.Sprintf("URL scheme %q is disallowed in portable themes.", scheme+":"),
		})
	}
}

var allowedDataImageMIME = map[string]bool{
	"image/png":                true,
	"image/jpeg":               true,
	"image/jpg":                true,
	"image/webp":               true,
	"image/gif":                true,
	"image/avif":               true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
	"image/svg+xml":            true,
}

func validateDataImageURI(cleaned string, line, col int, res *ValidationResult) {
	if len(cleaned) > MaxDataURIEncodedBytes {
		res.addError(Diagnostic{
			Code:    "policy.data_uri_too_large",
			Line:    line,
			Column:  col,
			Message: fmt.Sprintf("Embedded data: URI exceeds %d-byte encoded limit.", MaxDataURIEncodedBytes),
		})
		return
	}

	rest := cleaned[len("data:"):]
	metaPart, payload, ok := strings.Cut(rest, ",")
	if !ok {
		res.addError(Diagnostic{
			Code:    "policy.invalid_data_uri",
			Line:    line,
			Column:  col,
			Message: "Malformed data: URI (missing comma separator).",
		})
		return
	}

	parts := strings.Split(metaPart, ";")
	mime := strings.ToLower(strings.TrimSpace(parts[0]))
	if !allowedDataImageMIME[mime] {
		res.addError(Diagnostic{
			Code:       "policy.unsafe_data_uri",
			Line:       line,
			Column:     col,
			Message:    fmt.Sprintf("Disallowed data: URI media type %q (only safe data:image/ types are permitted).", mime),
			Suggestion: "Use data:image/png, data:image/webp, data:image/jpeg, data:image/gif, or sanitized data:image/svg+xml.",
		})
		return
	}

	isBase64 := false
	for _, p := range parts[1:] {
		if strings.EqualFold(strings.TrimSpace(p), "base64") {
			isBase64 = true
		}
	}

	var decoded []byte
	var err error
	if isBase64 {
		compact := strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, payload)
		decoded, err = base64.StdEncoding.DecodeString(compact)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(compact)
		}
		if err != nil {
			res.addError(Diagnostic{
				Code:    "policy.invalid_data_uri",
				Line:    line,
				Column:  col,
				Message: "Invalid base64 payload in data: URI.",
			})
			return
		}
	} else {
		unescaped, uerr := url.PathUnescape(payload)
		if uerr != nil {
			res.addError(Diagnostic{
				Code:    "policy.invalid_data_uri",
				Line:    line,
				Column:  col,
				Message: "Invalid percent-encoding in data: URI.",
			})
			return
		}
		decoded = []byte(unescaped)
	}

	if len(decoded) > MaxDataURIBytes {
		res.addError(Diagnostic{
			Code:    "policy.data_uri_too_large",
			Line:    line,
			Column:  col,
			Message: fmt.Sprintf("Decoded data:image/ payload is %d bytes, exceeding the %d-byte limit.", len(decoded), MaxDataURIBytes),
		})
		return
	}

	if mime == "image/svg+xml" {
		validateSanitizedSVG(decoded, line, col, res)
	}
}

var disallowedSVGElements = map[string]bool{
	"script":        true,
	"foreignobject": true,
	"iframe":        true,
	"object":        true,
	"embed":         true,
	"applet":        true,
	"link":          true,
	"meta":          true,
	"base":          true,
	"handler":       true,
	"listener":      true,
}

func validateSanitizedSVG(raw []byte, line, col int, res *ValidationResult) {
	if !utf8.Valid(raw) {
		res.addError(Diagnostic{
			Code:    "policy.unsafe_svg",
			Line:    line,
			Column:  col,
			Message: "Embedded SVG data: URI must be valid UTF-8.",
		})
		return
	}

	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = true
	dec.Entity = map[string]string{}

	inStyle := false
	sawRoot := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			res.addError(Diagnostic{
				Code:    "policy.unsafe_svg",
				Line:    line,
				Column:  col,
				Message: "Embedded SVG data: URI contains malformed XML.",
			})
			return
		}

		switch t := tok.(type) {
		case xml.ProcInst:
			if strings.EqualFold(t.Target, "xml-stylesheet") {
				res.addError(Diagnostic{
					Code:    "policy.unsafe_svg",
					Line:    line,
					Column:  col,
					Message: "External xml-stylesheet processing instructions are disallowed in embedded SVG.",
				})
			}
		case xml.Directive:
			upper := strings.ToUpper(string(t))
			if strings.Contains(upper, "ENTITY") || strings.Contains(upper, "DOCTYPE") {
				res.addError(Diagnostic{
					Code:    "policy.unsafe_svg",
					Line:    line,
					Column:  col,
					Message: "DOCTYPE and ENTITY declarations are disallowed in embedded SVG.",
				})
			}
		case xml.StartElement:
			tag := strings.ToLower(t.Name.Local)
			if !sawRoot {
				sawRoot = true
				if tag != "svg" {
					res.addError(Diagnostic{
						Code:    "policy.unsafe_svg",
						Line:    line,
						Column:  col,
						Message: fmt.Sprintf("Embedded SVG data: URI root element must be <svg>, got <%s>.", tag),
					})
					return
				}
			}
			if disallowedSVGElements[tag] {
				res.addError(Diagnostic{
					Code:    "policy.unsafe_svg",
					Line:    line,
					Column:  col,
					Message: fmt.Sprintf("Disallowed <%s> element in embedded SVG data: URI.", tag),
				})
			}
			if tag == "style" {
				inStyle = true
			}
			var smilTargetAttr string
			for _, attr := range t.Attr {
				aname := strings.ToLower(attr.Name.Local)
				aval := strings.TrimSpace(attr.Value)
				if strings.HasPrefix(aname, "on") {
					res.addError(Diagnostic{
						Code:    "policy.unsafe_svg",
						Line:    line,
						Column:  col,
						Message: fmt.Sprintf("Disallowed SVG event handler attribute %q.", attr.Name.Local),
					})
					continue
				}
				switch aname {
				case "attributename":
					smilTargetAttr = strings.ToLower(aval)
				case "href", "src", "action", "formaction":
					cleaned := stripURLControlChars(aval)
					if cleaned != "" && !strings.HasPrefix(cleaned, "#") {
						res.addError(Diagnostic{
							Code:    "policy.unsafe_svg",
							Line:    line,
							Column:  col,
							Message: fmt.Sprintf("Disallowed external/script reference in SVG %s attribute.", attr.Name.Local),
						})
					}
				case "style":
					validateCSSContent(aval, res, 1, line-1)
				}
			}
			if smilTargetAttr != "" && (strings.HasPrefix(smilTargetAttr, "on") || smilTargetAttr == "href" || smilTargetAttr == "xlink:href") {
				res.addError(Diagnostic{
					Code:    "policy.unsafe_svg",
					Line:    line,
					Column:  col,
					Message: fmt.Sprintf("Disallowed SMIL animation targeting %q in embedded SVG.", smilTargetAttr),
				})
			}
		case xml.EndElement:
			if strings.EqualFold(t.Name.Local, "style") {
				inStyle = false
			}
		case xml.CharData:
			if inStyle && strings.TrimSpace(string(t)) != "" {
				validateCSSContent(string(t), res, 1, line-1)
			}
		}
	}

	if !sawRoot {
		res.addError(Diagnostic{
			Code:    "policy.unsafe_svg",
			Line:    line,
			Column:  col,
			Message: "Embedded SVG data: URI does not contain an <svg> element.",
		})
	}
}
