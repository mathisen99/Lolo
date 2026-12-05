package hostimage

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestOnlyRegularRasterFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "text.png")
	if err := os.WriteFile(path, []byte("private text"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "alias.png")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "pipe.png")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{path, "unsupported_image_format"}, {dir, "file_unreadable"}, {link, "file_unavailable"},
		{fifo, "file_unreadable"}, {"relative.png", "invalid_file_arguments"},
	} {
		if _, err := Read(tc.path); err == nil || err.Error() != tc.want {
			t.Errorf("%s: %v", tc.path, err)
		}
	}
	if err := os.Truncate(path, maxBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(path); err == nil || err.Error() != "file_too_large" {
		t.Fatal(err)
	}
}
