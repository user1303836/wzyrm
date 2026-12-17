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

// Each quoted group has its own fence scope, including Discord's quote-to-end form.
func writeProse(out *strings.Builder, lines []string, depth int) {
	var fence string
	for i := 0; i < len(lines); {
		line := lines[i]
		i++
		trimmed := strings.Trim(line, " \t")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			n := len(trimmed) - len(strings.TrimLeft(trimmed, trimmed[:1]))
			if trimmed[0] == '~' || !strings.Contains(trimmed[n:], "`") {
				fence = trimmed[:n]
				continue
			}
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
