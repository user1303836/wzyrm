package importer

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ResolveMaps struct {
	Users    map[string]string
	Channels map[string]string
	Roles    map[string]string
}

type mdSegment struct {
	text   string
	isCode bool
}

// splitMarkdownCode partitions raw text into plain-text and fenced/inline code segments
// so Discord token rewriting and URL extraction never mutate or parse code blocks.
func splitMarkdownCode(raw string) []mdSegment {
	var segs []mdSegment
	appendSeg := func(text string, isCode bool) {
		if text == "" {
			return
		}
		if len(segs) > 0 && segs[len(segs)-1].isCode == isCode {
			segs[len(segs)-1].text += text
			return
		}
		segs = append(segs, mdSegment{text: text, isCode: isCode})
	}

	n := len(raw)
	i := 0
	plainStart := 0
	atLineStart := true
	var noMatchTicks map[int]struct{}

	for i < n {
		if atLineStart {
			j := i
			spaces := 0
			for j < n && raw[j] == ' ' && spaces < 3 {
				j++
				spaces++
			}
			if j+2 < n && raw[j] == '`' && raw[j+1] == '`' && raw[j+2] == '`' {
				fenceLen := 0
				for j+fenceLen < n && raw[j+fenceLen] == '`' {
					fenceLen++
				}
				lineEnd := j + fenceLen
				for lineEnd < n && raw[lineEnd] != '\n' {
					lineEnd++
				}
				// Handle Discord single-line triple-backtick blocks (```code```) on the same line.
				sameLineClose := -1
				for scan := j + fenceLen; scan < lineEnd; {
					if raw[scan] == '`' {
						c := 0
						for scan+c < lineEnd && raw[scan+c] == '`' {
							c++
						}
						if c >= fenceLen {
							sameLineClose = scan + c
							break
						}
						scan += c
						continue
					}
					scan++
				}
				if sameLineClose != -1 {
					appendSeg(raw[plainStart:i], false)
					appendSeg(raw[i:sameLineClose], true)
					i = sameLineClose
					plainStart = i
					atLineStart = false
					continue
				}
				// Find closing fence on a subsequent line (or consume until EOF).
				k := lineEnd
				if k < n {
					k++
				}
				end := n
				for k < n {
					lineStart := k
					ls := k
					sp := 0
					for ls < n && raw[ls] == ' ' && sp < 3 {
						ls++
						sp++
					}
					c := 0
					for ls+c < n && raw[ls+c] == '`' {
						c++
					}
					lineEnd := ls + c
					for lineEnd < n && (raw[lineEnd] == ' ' || raw[lineEnd] == '\t' || raw[lineEnd] == '\r') {
						lineEnd++
					}
					if c >= fenceLen && (lineEnd == n || raw[lineEnd] == '\n') {
						if lineEnd < n && raw[lineEnd] == '\n' {
							lineEnd++
						}
						end = lineEnd
						break
					}
					k = lineStart
					for k < n && raw[k] != '\n' {
						k++
					}
					if k < n {
						k++
					}
				}
				appendSeg(raw[plainStart:i], false)
				appendSeg(raw[i:end], true)
				i = end
				plainStart = i
				atLineStart = true
				continue
			}
		}

		if raw[i] == '`' {
			ticks := 0
			for i+ticks < n && raw[i+ticks] == '`' {
				ticks++
			}
			// If this exact backtick run length previously failed to match to EOF,
			// no later suffix can contain a closing match either.
			if _, unmatched := noMatchTicks[ticks]; !unmatched {
				k := i + ticks
				found := -1
				for k < n {
					if raw[k] == '`' {
						c := 0
						for k+c < n && raw[k+c] == '`' {
							c++
						}
						if c == ticks {
							found = k + c
							break
						}
						k += c
						continue
					}
					k++
				}
				if found != -1 {
					appendSeg(raw[plainStart:i], false)
					appendSeg(raw[i:found], true)
					atLineStart = raw[found-1] == '\n'
					i = found
					plainStart = i
					continue
				}
				if noMatchTicks == nil {
					noMatchTicks = make(map[int]struct{})
				}
				noMatchTicks[ticks] = struct{}{}
			}
			i += ticks
			atLineStart = false
			continue
		}

		atLineStart = raw[i] == '\n'
		i++
	}
	appendSeg(raw[plainStart:], false)
	return segs
}

func NormalizeDiscordMarkdown(raw string, maps ResolveMaps) string {
	if raw == "" {
		return ""
	}
	segs := splitMarkdownCode(raw)
	var out strings.Builder
	out.Grow(len(raw))
	for _, seg := range segs {
		if seg.isCode {
			out.WriteString(seg.text)
			continue
		}
		out.WriteString(rewriteDiscordTokens(seg.text, maps))
	}
	return out.String()
}

func rewriteDiscordTokens(s string, maps ResolveMaps) string {
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	i := 0
	for i < n {
		if s[i] == '<' {
			// Bound scan to 128 bytes: valid Discord mention/emoji/timestamp tokens are short and single-line.
			window := s[i+1 : min(n, i+128)]
			if closeIdx := strings.IndexByte(window, '>'); closeIdx > 0 {
				token := window[:closeIdx]
				if !strings.ContainsAny(token, "\n\r") {
					if repl, ok := decodeDiscordToken(token, maps); ok {
						b.WriteString(repl)
						i += closeIdx + 2
						continue
					}
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func decodeDiscordToken(token string, maps ResolveMaps) (string, bool) {
	if len(token) < 2 {
		return "", false
	}
	switch {
	case strings.HasPrefix(token, "@&"):
		id := token[2:]
		if !isASCIIUnsignedDigits(id) {
			return "", false
		}
		if name := maps.Roles[id]; name != "" {
			return "@" + name, true
		}
		return "@" + id, true

	case strings.HasPrefix(token, "@!"):
		id := token[2:]
		if !isASCIIUnsignedDigits(id) {
			return "", false
		}
		if name := maps.Users[id]; name != "" {
			return "@" + name, true
		}
		return "@" + id, true

	case token[0] == '@':
		id := token[1:]
		if !isASCIIUnsignedDigits(id) {
			return "", false
		}
		if name := maps.Users[id]; name != "" {
			return "@" + name, true
		}
		return "@" + id, true

	case token[0] == '#':
		id := token[1:]
		if !isASCIIUnsignedDigits(id) {
			return "", false
		}
		if name := maps.Channels[id]; name != "" {
			return "#" + name, true
		}
		return "#" + id, true

	case token[0] == ':' || strings.HasPrefix(token, "a:"):
		rest := token[1:]
		if strings.HasPrefix(token, "a:") {
			rest = token[2:]
		}
		colon := strings.IndexByte(rest, ':')
		if colon <= 0 || colon == len(rest)-1 {
			return "", false
		}
		name := rest[:colon]
		id := rest[colon+1:]
		if !isValidEmojiName(name) || !isASCIIUnsignedDigits(id) {
			return "", false
		}
		return ":" + name + ":", true

	case strings.HasPrefix(token, "t:"):
		rest := token[2:]
		unixPart := rest
		fmtCode := ""
		if colon := strings.IndexByte(rest, ':'); colon >= 0 {
			unixPart = rest[:colon]
			fmtCode = rest[colon+1:]
		}
		sec, err := strconv.ParseInt(unixPart, 10, 64)
		if err != nil {
			return "", false
		}
		return formatDiscordTimestamp(sec, fmtCode), true
	}
	return "", false
}

func formatDiscordTimestamp(sec int64, fmtCode string) string {
	t := time.Unix(sec, 0).UTC()
	switch fmtCode {
	case "d", "D":
		return t.Format("2006-01-02")
	case "t":
		return t.Format("15:04 UTC")
	case "T":
		return t.Format("15:04:05 UTC")
	case "f", "F", "R", "":
		return t.Format("2006-01-02 15:04 UTC")
	default:
		return t.Format("2006-01-02 15:04 UTC")
	}
}

func isASCIIUnsignedDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidEmojiName(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func ExtractLinks(content string, embeds []NormalizedEmbed) (links []string, domains []string) {
	addURL := func(raw string) {
		cleaned := cleanExtractedURL(raw)
		if cleaned == "" {
			return
		}
		u, err := url.Parse(cleaned)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return
		}
		if !slices.Contains(links, cleaned) {
			links = append(links, cleaned)
		}
		if dom := NormalizeDomain(u.Hostname()); dom != "" && !slices.Contains(domains, dom) {
			domains = append(domains, dom)
		}
	}

	for _, seg := range splitMarkdownCode(content) {
		if seg.isCode {
			continue
		}
		for _, candidate := range scanURLCandidates(seg.text) {
			addURL(candidate)
		}
	}
	for _, e := range embeds {
		if e.URL != "" {
			addURL(e.URL)
		} else if e.Domain != "" {
			if dom := NormalizeDomain(e.Domain); dom != "" && !slices.Contains(domains, dom) {
				domains = append(domains, dom)
			}
		}
	}
	return links, domains
}

func scanURLCandidates(s string) []string {
	var out []string
	i := 0
	n := len(s)
	nextHTTP := -2
	nextHTTPS := -2
	for i < n {
		if nextHTTP != -1 && nextHTTP < i {
			if idx := strings.Index(s[i:], "http://"); idx >= 0 {
				nextHTTP = i + idx
			} else {
				nextHTTP = -1
			}
		}
		if nextHTTPS != -1 && nextHTTPS < i {
			if idx := strings.Index(s[i:], "https://"); idx >= 0 {
				nextHTTPS = i + idx
			} else {
				nextHTTPS = -1
			}
		}
		start := -1
		switch {
		case nextHTTP >= 0 && nextHTTPS >= 0:
			start = min(nextHTTP, nextHTTPS)
		case nextHTTP >= 0:
			start = nextHTTP
		case nextHTTPS >= 0:
			start = nextHTTPS
		default:
			return out
		}
		// Ensure URL doesn't start mid-word (e.g. foohttps://).
		if start > 0 {
			prev := s[start-1]
			if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') {
				i = start + 7
				continue
			}
		}
		end := start
		for end < n {
			c := s[end]
			if c <= ' ' || c == '<' || c == '>' || c == '"' || c == '`' {
				break
			}
			end++
		}
		out = append(out, s[start:end])
		i = end
	}
	return out
}

func cleanExtractedURL(raw string) string {
	s := strings.TrimSpace(raw)
	openParens := strings.Count(s, "(")
	closeParens := strings.Count(s, ")")
	for len(s) > 0 {
		last := s[len(s)-1]
		switch last {
		case '.', ',', ';', ':', '!', '?', '\'', '"', '>', ']', '}':
			s = s[:len(s)-1]
		case ')':
			if closeParens > openParens {
				s = s[:len(s)-1]
				closeParens--
			} else {
				return s
			}
		default:
			return s
		}
	}
	return s
}

func NormalizeDomain(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return ""
		}
		s = strings.ToLower(u.Hostname())
	} else {
		if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
			s = s[:idx]
		}
		if colon := strings.IndexByte(s, ':'); colon >= 0 {
			s = s[:colon]
		}
	}
	for {
		prev := s
		s = strings.Trim(s, ".")
		s = strings.TrimPrefix(s, "www.")
		s = strings.Trim(s, ".")
		if s == prev {
			break
		}
	}
	if s == "" || strings.Contains(s, "..") {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f || c == '/' || c == '\\' || c == ':' || c == '@' {
			return ""
		}
	}
	return s
}

func ExtractDomain(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return NormalizeDomain(u.Hostname())
}
