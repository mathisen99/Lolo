package suno

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHostingExecutable(t *testing.T) {
	home := t.TempDir()
	path := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", path)
	for _, name := range []string{"suno-downloader", "botbin"} {
		local := filepath.Join(home, ".local", "bin", name)
		if got := hostingExecutable(name); got != local {
			t.Fatalf("user install: got %q, want %q", got, local)
		}
		existing := filepath.Join(path, name)
		if err := os.WriteFile(existing, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if got := hostingExecutable(name); got != existing {
			t.Fatalf("existing service PATH: got %q, want %q", got, existing)
		}
	}
}
