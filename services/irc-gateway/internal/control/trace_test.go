package control

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOccupiedTracePathPreservesFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "control.sock")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if closeTrace, err := New().Listen(dir, func(string) {}); err == nil {
		closeTrace()
		t.Fatal("started over an existing file")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "keep" {
		t.Fatalf("existing file changed: %q, %v", got, err)
	}
}
