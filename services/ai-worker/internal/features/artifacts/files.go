package artifacts

import (
	"bytes"
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

type File struct {
	Name, MIME string
	Data       []byte
	Generated  bool
}
type Set struct {
	sync.Mutex
	receipts     []Receipt
	publications map[string]func() (string, error)
	files        map[string]File
	size         int
}

func (s *Set) Put(f File) (string, error) {
	s.Lock()
	defer s.Unlock()
	if len(s.files) >= 12 || s.size+len(f.Data) > 24<<20 {
		return "", errors.New("file_budget_exceeded")
	}
	if s.files == nil {
		s.files = map[string]File{}
	}
	h := rand.Text()
	s.files[h] = f
	s.size += len(f.Data)
	return h, nil
}
func (s *Set) Get(h string) (File, bool) {
	s.Lock()
	defer s.Unlock()
	f, ok := s.files[h]
	return f, ok
}

// Selected copies only handles explicitly included in the delegated task.
func (s *Set) Selected(task string) *Set {
	child := &Set{files: map[string]File{}}
	for _, token := range strings.FieldsFunc(task, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if _, exists := child.files[token]; exists {
			continue
		}
		if f, ok := s.Get(token); ok {
			child.files[token] = f
			child.size += len(f.Data)
		}
	}
	return child
}

// A retry of the same output handle shares the authenticated upload receipt.
func (s *Set) Publish(handle string, upload func() (string, error)) (string, error) {
	s.Lock()
	if s.publications == nil {
		s.publications = map[string]func() (string, error){}
	}
	once := s.publications[handle]
	if once == nil {
		once = sync.OnceValues(upload)
		s.publications[handle] = once
	}
	s.Unlock()
	return once()
}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}\.(png|csv|json|txt|pdf)$`)

func ValidName(name string) bool { return namePattern.MatchString(name) }
func Output(name string, b []byte) (File, error) {
	bad := errors.New("invalid_output_file")
	if !ValidName(name) || len(b) == 0 || len(b) > 8<<20 {
		return File{}, bad
	}
	ext := filepath.Ext(name)
	mime := http.DetectContentType(b)
	switch ext {
	case ".png":
		if mime != "image/png" {
			return File{}, bad
		}
	case ".pdf":
		if mime != "application/pdf" {
			return File{}, bad
		}
	default:
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 || !strings.HasPrefix(mime, "text/plain") {
			return File{}, bad
		}
		switch ext {
		case ".json":
			if !json.Valid(b) {
				return File{}, bad
			}
			mime = "application/json"
		case ".csv":
			r := csv.NewReader(bytes.NewReader(b))
			for {
				_, err := r.Read()
				if err == io.EOF {
					break
				}
				if err != nil {
					return File{}, bad
				}
			}
			mime = "text/csv"
		default:
			mime = "text/plain"
		}
	}
	return File{name, mime, b, true}, nil
}
