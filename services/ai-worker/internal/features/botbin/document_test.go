package botbin

import "testing"

func TestPasteDocument(t *testing.T) {
	for _, tc := range []struct{ name, input, file, media, body string }{
		{"Python source", "\n```python\nif True:\n\tprint('[red]')  \n\n```\n", "lolo.py", "text/x-python", "if True:\n\tprint('[red]')  \n\n"},
		{"alias with CRLF", "~~~PY3\r\nprint(3)\r\n~~~", "lolo.py", "text/x-python", "print(3)\r\n"},
		{"long fence", "````js\nconst s = '```';\n````", "lolo.js", "text/javascript", "const s = '```';\n"},
		{"closer at least as long", "  ~~~golang\n  package main\n  ~~~~", "lolo.go", "text/x-go", "package main\n"},
		{"unlabelled", "```\n x\n```", "lolo.txt", "text/plain", " x\n"},
		{"untrusted label", "```../../file.py\nx\n```", "lolo.txt", "text/plain", "x\n"},
		{"mixed", "[blue]Example[/blue]\n```python\nx='[red]'\n```", "lolo.md", "text/markdown", "Example\n```python\nx='[red]'\n```"},
		{"multiple", "```py\na\n```\n```py\nb\n```", "lolo.md", "text/markdown", "```py\na\n```\n```py\nb\n```"},
		{"malformed", "```python\ntext\n~~~", "lolo.md", "text/markdown", "```python\ntext\n~~~"},
		{"prose", "Use `[red]` for [red]errors[/red].", "lolo.md", "text/markdown", "Use `[red]` for errors."},
		{"IRC colors", "See \x0304,01warning\x0f.", "lolo.md", "text/markdown", "See warning."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pasteDocument(tc.input)
			if d.name != tc.file || d.media != tc.media || d.body != tc.body {
				t.Fatalf("%+v", d)
			}
		})
	}
}
