package botbin

import (
	"regexp"
	"strings"
	"unicode"
)

type document struct{ name, media, body string }
type fileType struct{ ext, media string }

// These extensions and MIME types match Botbin's text uploader.
var languages = map[string]fileType{
	"python": {"py", "text/x-python"}, "javascript": {"js", "text/javascript"}, "typescript": {"ts", "text/typescript"},
	"go": {"go", "text/x-go"}, "rust": {"rs", "text/x-rust"}, "java": {"java", "text/x-java"}, "c": {"c", "text/x-c"},
	"cpp": {"cpp", "text/x-c++"}, "csharp": {"cs", "text/x-csharp"}, "php": {"php", "text/x-php"}, "ruby": {"rb", "text/x-ruby"},
	"shell": {"sh", "text/x-shell"}, "sql": {"sql", "text/x-sql"}, "css": {"css", "text/css"}, "json": {"json", "application/json"},
	"yaml": {"yaml", "text/yaml"}, "markdown": {"md", "text/markdown"}, "toml": {"toml", "text/plain"}, "text": {"txt", "text/plain"},
}
var aliases = map[string]string{"py": "python", "py3": "python", "python3": "python", "js": "javascript", "ts": "typescript", "golang": "go", "rs": "rust", "c++": "cpp", "cs": "csharp", "c#": "csharp", "rb": "ruby", "sh": "shell", "bash": "shell", "zsh": "shell", "yml": "yaml", "md": "markdown", "txt": "text", "plaintext": "text"}
var proseTag = regexp.MustCompile(`\[/?(?:red|green|blue|yellow)\]`)
var ircColor = regexp.MustCompile("\x03(?:[0-9]{1,2}(?:,[0-9]{1,2})?)?|\x04(?:[a-fA-F0-9]{6}(?:,[a-fA-F0-9]{6})?)?")

type fence struct {
	mark          byte
	width, indent int
	info          string
}

func marker(line string) (f fence, ok bool) {
	line = strings.TrimRight(line, "\r\n")
	for f.indent < len(line) && line[f.indent] == ' ' {
		f.indent++
	}
	if f.indent > 3 || f.indent == len(line) {
		return f, false
	}
	s := line[f.indent:]
	f.mark = s[0]
	if f.mark != '\x60' && f.mark != '~' {
		return f, false
	}
	for f.width < len(s) && s[f.width] == f.mark {
		f.width++
	}
	f.info = strings.TrimSpace(s[f.width:])
	return f, f.width >= 3 && !(f.mark == '\x60' && strings.ContainsRune(f.info, '\x60'))
}
func (f fence) closes(other fence) bool {
	return other.mark == f.mark && other.width >= f.width && other.info == ""
}

func removeProseColors(line string) string {
	// Preserve literal markers inside inline code and remove Lolo's color tags in prose.
	if !strings.Contains(line, "[") {
		return line
	}
	var b strings.Builder
	for len(line) > 0 {
		i := strings.IndexByte(line, '\x60')
		if i < 0 {
			b.WriteString(proseTag.ReplaceAllString(line, ""))
			break
		}
		b.WriteString(proseTag.ReplaceAllString(line[:i], ""))
		line = line[i:]
		n := len(line) - len(strings.TrimLeft(line, "\x60"))
		closeAt := strings.Index(line[n:], line[:n])
		if closeAt < 0 {
			b.WriteString(line[:n])
			line = line[n:]
			continue
		}
		end := n + closeAt + n
		b.WriteString(line[:end])
		line = line[end:]
	}
	return b.String()
}

func pasteDocument(answer string) document {
	// Source tabs and line endings are significant in Python, Makefiles and literal strings.
	answer = ircColor.ReplaceAllString(answer, "")
	answer = strings.Map(func(r rune) rune {
		if (unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t') || r == '\u202e' || r == '\u202d' {
			return -1
		}
		return r
	}, answer)
	lines := strings.SplitAfter(answer, "\n")
	first, last := 0, len(lines)-1
	for first <= last && strings.TrimSpace(lines[first]) == "" {
		first++
	}
	for last >= first && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	var open fence
	opening := -1
	for i, line := range lines {
		f, ok := marker(line)
		if opening < 0 {
			if ok {
				open = f
				opening = i
			} else {
				lines[i] = removeProseColors(line)
			}
			continue
		}
		if !ok || !open.closes(f) {
			continue
		}
		if opening == first && i == last {
			kind := "text"
			if fields := strings.Fields(strings.ToLower(open.info)); len(fields) > 0 {
				kind = fields[0]
			}
			if canonical, ok := aliases[kind]; ok {
				kind = canonical
			}
			typ, ok := languages[kind]
			if !ok {
				typ = languages["text"]
			}
			var body strings.Builder
			for _, source := range lines[opening+1 : i] {
				for n := 0; n < open.indent && strings.HasPrefix(source, " "); n++ {
					source = source[1:]
				}
				body.WriteString(source)
			}
			return document{"lolo." + typ.ext, typ.media, body.String()}
		}
		opening = -1
	}
	return document{"lolo.md", "text/markdown", strings.Join(lines, "")}
}
