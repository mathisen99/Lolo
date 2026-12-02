// Package ircformat turns model Markdown into bounded channel messages.
package ircformat

import (
	"regexp"
	"strings"
	"unicode"
)

var rawColor = regexp.MustCompile("\x03(?:[0-9]{1,2}(?:,[0-9]{1,2})?)?|\x04(?:[a-fA-F0-9]{6}(?:,[a-fA-F0-9]{6})?)?")
var markdownLink = regexp.MustCompile(`\[([^]\n]+)\]\((https?://[^)\s]+)\)`)
var table = regexp.MustCompile(`(?m)^\s*\|?\s*:?-{3,}:?\s*\|`)
var styles = regexp.MustCompile("https?://[^\\s]+|\\*\\*[^*\\n]+\\*\\*|__[^_\\n]+__|\\*[^*\\n]+\\*|(?:^|\\s)_[^_\\n]+_|\\x60[^\\x60\\n]+\\x60|\\[(?:red|green|blue|yellow)\\][^\\[\\n]+\\[/(?:red|green|blue|yellow)\\]")

func Clean(s string) string {
	s = rawColor.ReplaceAllString(s, "")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		if r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) || r == '\u202e' || r == '\u202d' {
			return -1
		}
		return r
	}, s))
}

var colors = map[string]string{"red": "04", "green": "03", "blue": "12", "yellow": "08"}

func styled(s, style string) string {
	if style == "" {
		return s
	}
	return style + s + "\x0f"
}

// Track generated styles so a wrapped IRC line can reopen the span.
func styleAfter(word, active string) string {
	for i := 0; i < len(word); i++ {
		switch word[i] {
		case '\x02', '\x1d':
			active = word[i : i+1]
		case '\x03':
			end := i + 1
			for end < len(word) && end-i <= 2 && word[end] >= '0' && word[end] <= '9' {
				end++
			}
			active = word[i:end]
			i = end - 1
		case '\x0f':
			active = ""
		}
	}
	return active
}
func PlainLinks(s string) string {
	return markdownLink.ReplaceAllStringFunc(s, func(match string) string {
		parts := markdownLink.FindStringSubmatch(match)
		if parts[1] == parts[2] {
			return parts[2]
		}
		return parts[1] + " (" + parts[2] + ")"
	})
}
func inline(s string) string {
	s = PlainLinks(s)
	return styles.ReplaceAllStringFunc(s, func(m string) string {
		switch {
		case strings.HasPrefix(m, "http"):
			return m
		case strings.HasPrefix(m, "**") || strings.HasPrefix(m, "__"):
			return styled(m[2:len(m)-2], "\x02")
		case strings.HasPrefix(m, "*"):
			return styled(m[1:len(m)-1], "\x1d")
		case strings.HasPrefix(strings.TrimSpace(m), "_"):
			t := strings.TrimSpace(m)
			return strings.TrimSuffix(m, t) + styled(t[1:len(t)-1], "\x1d")
		case m[0] == '\x60':
			return m[1 : len(m)-1]
		case m[0] == '[':
			end := strings.IndexByte(m, ']')
			tag := m[1:end]
			endTag := "[/" + tag + "]"
			if strings.HasSuffix(m, endTag) {
				return styled(m[end+1:len(m)-len(endTag)], "\x03"+colors[tag])
			}
		}
		return m
	})
}

// Lines returns nil when preserving the answer needs a paste. Limit is the
// usable payload after accounting for the IRC frame and relayed sender prefix.
// An empty nick formats an unaddressed channel message.
func Lines(nick, answer string, limit int) []string {
	answer = Clean(answer)
	if answer == "" || strings.Contains(answer, "\x60\x60\x60") || strings.Contains(answer, "~~~") || table.MatchString(answer) {
		return nil
	}
	var lines []string
	for _, p := range strings.Split(answer, "\n") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		heading := strings.TrimLeft(p, "#")
		if len(heading) < len(p) && strings.HasPrefix(heading, " ") {
			p = styled(strings.TrimSpace(heading), "\x02")
		} else {
			if strings.HasPrefix(p, "- ") || strings.HasPrefix(p, "* ") {
				p = "• " + p[2:]
			}
			p = inline(p)
		}
		words := strings.Fields(p)
		states := make([]string, len(words)+1)
		for i, w := range words {
			states[i+1] = styleAfter(w, states[i])
		}
		for len(words) > 0 {
			if len(lines) == 3 {
				return nil
			}
			prefix := ""
			if len(lines) == 0 && nick != "" {
				prefix = nick + ": "
			}
			used := len(prefix) + len(states[0])
			n, lastSentence := 0, 0
			for n < len(words) {
				size := len(words[n])
				if n > 0 {
					size++
				}
				reset := 0
				if states[n+1] != "" {
					reset = 1
				}
				if used+size+reset > limit {
					break
				}
				used += size
				n++
				word := strings.TrimRight(words[n-1], "\x0f")
				if strings.HasSuffix(word, ".") || strings.HasSuffix(word, "!") || strings.HasSuffix(word, "?") {
					lastSentence = n
				}
			}
			if n == 0 {
				return nil
			}
			if n < len(words) && lastSentence > 0 {
				n = lastSentence
			}
			line := prefix + states[0] + strings.Join(words[:n], " ")
			if states[n] != "" {
				line += "\x0f"
			}
			lines = append(lines, line)
			states = states[n:]
			words = words[n:]
		}
	}
	return lines
}
func Overflow(nick, summary, link string, limit int, sources ...string) []string {
	summary = strings.Join(strings.Fields(Clean(summary)), " ")
	if link != "" {
		summary = strings.TrimSpace(strings.ReplaceAll(summary, link, ""))
	}
	if fit := Lines(nick, strings.TrimSpace(summary+" "+link), limit); len(fit) > 0 {
		return fit
	}
	// When a bibliography has no paste, reserve space for a source the
	// writer included in the public summary before trimming sentences.
	if link == "" {
		for _, source := range sources {
			if strings.Contains(summary, source) && len(Lines(nick, source, limit)) > 0 {
				link = source
				summary = strings.TrimSpace(strings.ReplaceAll(summary, source, ""))
				break
			}
		}
	}
	// Preserve complete sentences when a fallback summary is itself too long.
	var best []string
	for i, r := range summary {
		if i > 3*limit {
			break
		}
		if strings.ContainsRune(".!?。！？", r) {
			end := i + len(string(r))
			if end < len(summary) && summary[end] != ' ' {
				continue
			}
			if fit := Lines(nick, summary[:end]+" "+link, limit); len(fit) > 0 {
				best = fit
			}
		}
	}
	if len(best) > 0 {
		return best
	}
	return Lines(nick, link, limit)
}
