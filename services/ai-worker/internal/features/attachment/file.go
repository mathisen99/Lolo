package attachment

import (
	"archive/zip"
	"bytes"
	"errors"
	"lolo.local/ai-worker/internal/features/publicweb"
	v1 "lolo.local/contracts/v1"
	"mime"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const MaxBytes = 8 << 20

var links = regexp.MustCompile(`https?://[^\s<>"\x60]+`)

func Links(text string) []string {
	var list []string
	for _, s := range links.FindAllString(text, -1) {
		s = strings.TrimRight(s, ".,;!?")
		for strings.HasSuffix(s, ")") && strings.Count(s, ")") > strings.Count(s, "(") {
			s = strings.TrimSuffix(s, ")")
		}
		if _, err := publicweb.Parse(s); err == nil && !slices.Contains(list, s) {
			list = append(list, s)
		}
	}
	return list
}
func Shared(q v1.Request, raw string) bool {
	if slices.Contains(q.ResourceURLs, raw) || slices.Contains(Links(q.Ask.Text), raw) {
		return true
	}
	for _, l := range q.History {
		if slices.Contains(Links(l.Text), raw) {
			return true
		}
	}
	return false
}

func AvailableLinks(q v1.Request) []string {
	links := slices.Clone(q.ResourceURLs)
	for _, l := range append(slices.Clip(q.History), q.Ask) {
		for _, url := range Links(l.Text) {
			if !slices.Contains(links, url) {
				links = append(links, url)
			}
		}
	}
	return links
}

type Document struct {
	Data       []byte
	MIME, Name string
	Text       bool
}

func (d Document) Image() bool { return strings.HasPrefix(d.MIME, "image/") }

var unsupported = errors.New("unsupported_file_type")

func Identify(f publicweb.File) (Document, error) { return IdentifyBounded(f, 64<<10) }
func IdentifyBounded(f publicweb.File, textLimit int) (Document, error) {
	d := Document{Data: f.Bytes, MIME: http.DetectContentType(f.Bytes)}
	switch d.MIME {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		d.Name = "attachment." + strings.TrimPrefix(d.MIME, "image/")
		return d, nil
	case "application/pdf":
		d.Name = "attachment.pdf"
		return d, nil
	case "application/zip":
		z, err := zip.NewReader(bytes.NewReader(f.Bytes), int64(len(f.Bytes)))
		if err != nil || len(z.File) > 2048 {
			return Document{}, unsupported
		}
		var total uint64
		for _, part := range z.File {
			if part.UncompressedSize64 > 32<<20-total {
				return Document{}, errors.New("file_too_large")
			}
			total += part.UncompressedSize64
			switch part.Name {
			case "word/document.xml":
				d.Name = "attachment.docx"
				d.MIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
			case "ppt/presentation.xml":
				d.Name = "attachment.pptx"
				d.MIME = "application/vnd.openxmlformats-officedocument.presentationml.presentation"
			case "xl/workbook.xml":
				d.Name = "attachment.xlsx"
				d.MIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
			}
		}
		if d.Name != "" {
			return d, nil
		}
	default:
		typ, _, _ := mime.ParseMediaType(f.Type)
		if !utf8.Valid(f.Bytes) || bytes.IndexByte(f.Bytes, 0) >= 0 || !strings.HasPrefix(d.MIME, "text/plain") {
			break
		}
		if strings.HasPrefix(typ, "text/") || typ == "application/json" || slices.Contains([]string{".json", ".csv", ".txt", ".md", ".log", ".tsv"}, strings.ToLower(path.Ext(f.Path))) {
			if len(f.Bytes) > textLimit {
				return Document{}, errors.New("text_file_too_large")
			}
			d.Text = true
			d.Name = path.Base(f.Path)
			if d.Name == "." || d.Name == "/" || len(d.Name) > 128 {
				d.Name = "attachment.txt"
			}
			return d, nil
		}
	}
	return Document{}, unsupported
}
