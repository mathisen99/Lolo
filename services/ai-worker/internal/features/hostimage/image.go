// Package hostimage reads a bounded image selected for publication on the local host.
package hostimage

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"lolo.local/ai-worker/internal/features/imaging"
)

const maxBytes = 20 << 20

// Paths come from a verified owner's request or a successful host command.
// Never treat arbitrary channel history, stderr or a shell expression as a path.
func Path(s string) bool {
	return filepath.IsAbs(s) && filepath.Clean(s) == s && len(s) <= 4096 && !strings.ContainsAny(s, "\x00\r\n")
}

func Read(path string) (imaging.File, error) {
	if !Path(path) {
		return imaging.File{}, errors.New("invalid_file_arguments")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return imaging.File{}, errors.New("file_unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return imaging.File{}, errors.New("file_unreadable")
	}
	if info.Size() > maxBytes {
		return imaging.File{}, errors.New("file_too_large")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return imaging.File{}, errors.New("file_unreadable")
	}
	if len(b) > maxBytes {
		return imaging.File{}, errors.New("file_too_large")
	}
	mime := http.DetectContentType(b)
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return imaging.File{Data: b, Name: "image." + strings.TrimPrefix(mime, "image/"), MIME: mime}, nil
	default:
		return imaging.File{}, errors.New("unsupported_image_format")
	}
}
