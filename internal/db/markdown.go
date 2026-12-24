package db

import (
	"regexp"
	"strings"
)

var (
	urlRegex       = regexp.MustCompile(`(?i)https?://(?:[^\s<>()\x60"]|\([^\s<>()\x60"]*\))+`)
	hexColorRegex  = regexp.MustCompile(`^[0-9a-fA-F]{3}([0-9a-fA-F]{3}|[0-9a-fA-F]{5})?$`)
	inlineTagRegex = regexp.MustCompile(`(?:^|[\s,(*~|])(_{0,2})#([a-zA-Z][a-zA-Z0-9_-]{1,39})\b`)
)

const urlPunctuation = ".,;:!?']\""

func ExtractURLs(body string) []string {
	prose := MessageProse(body)
	matches := urlRegex.FindAllStringIndex(prose, -1)
	seen := make(map[string]struct{}, len(matches))
	out := make([]string, 0, len(matches))
	for _, span := range matches {
		cleaned := strings.TrimRight(prose[span[0]:span[1]], urlPunctuation)
		for _, marker := range []string{"***", "**", "*", "__", "_", "~~", "||"} {
			if strings.HasSuffix(prose[:span[0]], marker) && strings.HasSuffix(cleaned, marker) {
				cleaned = strings.TrimSuffix(cleaned, marker)
				break
			}
		}
		if cleaned == "" {
			continue
		}
		if _, ok := seen[cleaned]; !ok {
			seen[cleaned] = struct{}{}
			out = append(out, cleaned)
		}
	}
	return out
}

func ParseInlineTags(body string) []string {
	if !strings.Contains(body, "#") {
		return nil
	}
	prose := urlRegex.ReplaceAllString(MessageProse(body), " ")
	seen := make(map[string]bool)
	var tags []string
	for _, m := range inlineTagRegex.FindAllStringSubmatch(prose, -1) {
		tag := strings.TrimSuffix(strings.ToLower(m[2]), m[1])
		if len(tag) >= 2 && !seen[tag] && !hexColorRegex.MatchString(tag) {
			seen[tag] = true
			tags = append(tags, tag)
		}
	}
	return tags
}

// MessageProse omits code from tag and URL detection. FTS still indexes the original body.
func MessageProse(body string) string {
	if !strings.Contains(body, "`") && !strings.Contains(body, "~~~") {
		return body
	}
	body = strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	var prose strings.Builder
	writeProse(&prose, strings.Split(body, "\n"), 0)
	return prose.String()
}

func quoteLine(s, prefix string) bool {
	return strings.HasPrefix(s, prefix) && (len(s) == len(prefix) || s[len(prefix)] == ' ' || s[len(prefix)] == '\t')
}

type fenceToken struct {
	line        int
	ch          byte
	length      int
	indent      int
	info        string
	language    string
	validOpener bool
}

func isExplicitMarkdownFence(lang string) bool {
	switch lang {
	case "md", "markdown", "mdx", "mkd", "mkdn", "mdown", "mdwn", "rmd", "qmd":
		return true
	default:
		return false
	}
}

func isNestableFence(lang string) bool {
	if isExplicitMarkdownFence(lang) {
		return true
	}
	switch lang {
	case "", "txt", "text", "prompt":
		return true
	default:
		return false
	}
}

func visualIndent(line string) int {
	width := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			width++
		case '\t':
			width += 4 - (width % 4)
		default:
			return width
		}
	}
	return width
}

func parseFenceLine(line string, idx int) (fenceToken, bool) {
	pos := 0
	for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
		pos++
	}
	rem := line[pos:]
	if len(rem) < 3 || (rem[0] != '`' && rem[0] != '~') {
		return fenceToken{}, false
	}
	ch := rem[0]
	n := 0
	for n < len(rem) && rem[n] == ch {
		n++
	}
	if n < 3 {
		return fenceToken{}, false
	}
	rest := rem[n:]
	info := strings.TrimSpace(rest)
	validOpener := !(ch == '`' && strings.ContainsRune(rest, '`'))
	lang := ""
	if info != "" {
		if fields := strings.Fields(info); len(fields) > 0 {
			lang = strings.ToLower(fields[0])
		}
	}
	return fenceToken{
		line:        idx,
		ch:          ch,
		length:      n,
		indent:      visualIndent(line[:pos]),
		info:        info,
		language:    lang,
		validOpener: validOpener,
	}, true
}

func indexFenceTokens(lines []string, from int) []fenceToken {
	var tokens []fenceToken
	for idx := from; idx < len(lines); idx++ {
		if tok, ok := parseFenceLine(lines[idx], idx); ok {
			tokens = append(tokens, tok)
		}
	}
	return tokens
}

func isCloserShaped(lines []string, tokens []fenceToken, tokIdx int) bool {
	tok := tokens[tokIdx]
	if tok.line == 0 || strings.TrimSpace(lines[tok.line-1]) == "" {
		return false
	}
	if tok.line+1 >= len(lines) || strings.TrimSpace(lines[tok.line+1]) == "" {
		return true
	}
	if tokIdx+1 < len(tokens) && tokens[tokIdx+1].line == tok.line+1 {
		nextTok := tokens[tokIdx+1]
		return nextTok.info == "" && nextTok.ch == tok.ch && nextTok.length >= tok.length
	}
	return false
}

// findFenceClose matches nested fences inside Markdown/text code blocks while falling back to CommonMark.
func findFenceClose(lines []string, tokens []fenceToken, openTokIdx int, budget *int) int {
	opener := tokens[openTokIdx]
	simpleTokIdx := -1
	for t := openTokIdx + 1; t < len(tokens); t++ {
		tok := tokens[t]
		if tok.ch == opener.ch && tok.length >= opener.length && tok.info == "" {
			simpleTokIdx = t
			break
		}
	}
	if simpleTokIdx < 0 {
		return len(lines)
	}
	simpleClose := tokens[simpleTokIdx].line
	if !isNestableFence(opener.language) {
		return simpleClose
	}

	type frame struct {
		ch         byte
		length     int
		indent     int
		nestable   bool
		explicitMd bool
		tokIdx     int
	}
	stack := []frame{{
		ch:         opener.ch,
		length:     opener.length,
		indent:     opener.indent,
		nestable:   true,
		explicitMd: isExplicitMarkdownFence(opener.language),
		tokIdx:     openTokIdx,
	}}
	bareSimpleOpened := false
	bareSimpleClosed := false

	for t := openTokIdx + 1; t < len(tokens); t++ {
		*budget--
		if *budget < 0 {
			return simpleClose
		}
		tok := tokens[t]
		top := stack[len(stack)-1]
		if tok.ch == top.ch && tok.length < top.length {
			continue
		}
		if tok.info != "" {
			if tok.validOpener && top.nestable {
				stack = append(stack, frame{
					ch:         tok.ch,
					length:     tok.length,
					indent:     tok.indent,
					nestable:   isNestableFence(tok.language),
					explicitMd: isExplicitMarkdownFence(tok.language),
					tokIdx:     t,
				})
			}
			continue
		}

		prevBlank := tok.line > tokens[top.tokIdx].line+1 && strings.TrimSpace(lines[tok.line-1]) == ""
		nextBlank := tok.line+1 >= len(lines) || strings.TrimSpace(lines[tok.line+1]) == ""
		nextBlocksOpener := false
		if t+1 < len(tokens) && tokens[t+1].line == tok.line+1 {
			adj := tokens[t+1]
			nextBlocksOpener = adj.ch == tok.ch && adj.length >= tok.length
		}
		canOpenBare := top.nestable && !nextBlank && !nextBlocksOpener
		strongBareOpen := canOpenBare && (prevBlank || tok.indent > top.indent)
		tightBareOpen := false
		if canOpenBare && !strongBareOpen && top.explicitMd && t+1 < len(tokens) {
			next := tokens[t+1]
			if next.info == "" && next.ch == tok.ch && next.length >= tok.length && isCloserShaped(lines, tokens, t+1) {
				tightBareOpen = true
			}
		}

		if tok.ch != top.ch {
			if strongBareOpen || tightBareOpen {
				stack = append(stack, frame{ch: tok.ch, length: tok.length, indent: tok.indent, tokIdx: t})
			}
			continue
		}

		if strongBareOpen || tightBareOpen {
			if t == simpleTokIdx && strongBareOpen {
				bareSimpleOpened = true
			}
			stack = append(stack, frame{ch: tok.ch, length: tok.length, indent: tok.indent, tokIdx: t})
			continue
		}

		popped := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if bareSimpleOpened && popped.tokIdx == simpleTokIdx {
			bareSimpleClosed = true
		}
		if len(stack) == 0 {
			return tok.line
		}
	}

	if len(stack) == 1 && bareSimpleClosed {
		return len(lines)
	}
	return simpleClose
}

// FencedLineMask reports which lines belong to fenced code blocks, including nested Markdown fences.
func FencedLineMask(lines []string) []bool {
	mask, _ := FencedLineMaskAndOpenCloser(lines)
	return mask
}

// FencedLineMaskAndOpenCloser reports which lines belong to fenced code blocks
// and, if the final fenced block is unclosed at EOF, returns the exact closing
// fence marker (matching opening character and run length) needed to close it.
func FencedLineMaskAndOpenCloser(lines []string) ([]bool, string) {
	mask := make([]bool, len(lines))
	var tokens []fenceToken
	tokenPos := 0
	budget := 0
	openCloser := ""
	for i := 0; i < len(lines); {
		if opener, ok := parseFenceLine(lines[i], i); ok && opener.validOpener {
			if tokens == nil {
				tokens = indexFenceTokens(lines, i)
				budget = max(4096, len(tokens)*4)
			}
			for tokenPos < len(tokens) && tokens[tokenPos].line < i {
				tokenPos++
			}
			closeLine := findFenceClose(lines, tokens, tokenPos, &budget)
			end := min(closeLine, len(lines)-1)
			for k := i; k <= end; k++ {
				mask[k] = true
			}
			if closeLine >= len(lines) {
				openCloser = strings.Repeat(string(opener.ch), opener.length)
			}
			i = closeLine + 1
			continue
		}
		i++
	}
	return mask, openCloser
}

// Each quoted group has its own fence scope, including Discord's quote-to-end form.
func writeProse(out *strings.Builder, lines []string, depth int) {
	var tokens []fenceToken
	tokenPos := 0
	budget := 0
	for i := 0; i < len(lines); {
		lineIdx := i
		line := lines[i]
		i++
		if opener, ok := parseFenceLine(line, lineIdx); ok && opener.validOpener {
			if tokens == nil {
				tokens = indexFenceTokens(lines, lineIdx)
				budget = max(4096, len(tokens)*4)
			}
			for tokenPos < len(tokens) && tokens[tokenPos].line < lineIdx {
				tokenPos++
			}
			closeLine := findFenceClose(lines, tokens, tokenPos, &budget)
			i = closeLine + 1
			continue
		}
		if depth < 8 && quoteLine(line, ">>>") {
			lines[i-1] = line[min(4, len(line)):]
			writeProse(out, lines[i-1:], depth+1)
			return
		}
		if depth < 8 && quoteLine(line, ">") {
			start := i - 1
			for i < len(lines) && quoteLine(lines[i], ">") {
				i++
			}
			for j := start; j < i; j++ {
				lines[j] = lines[j][min(2, len(lines[j])):]
			}
			writeProse(out, lines[start:i], depth+1)
			continue
		}
		out.WriteString(inlineProse(line))
		out.WriteByte('\n')
	}
}

var backticks = regexp.MustCompile("`+")

func inlineProse(line string) string {
	if !strings.Contains(line, "`") {
		return line
	}
	runs := backticks.FindAllStringIndex(line, -1)
	next := make([]int, len(runs))
	last := make(map[int]int)
	for i, run := range runs {
		n := run[1] - run[0]
		if prev, ok := last[n]; ok {
			next[prev] = i
		}
		last[n] = i
	}
	var prose strings.Builder
	start := 0
	for i := 0; i < len(runs); i++ {
		if next[i] == 0 {
			continue
		}
		prose.WriteString(line[start:runs[i][0]])
		prose.WriteByte(' ')
		i = next[i]
		start = runs[i][1]
	}
	prose.WriteString(line[start:])
	return prose.String()
}
