package suno

import (
	"strings"
	"testing"
)

func TestHostingHelperIsolation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("OPENAI_API_KEY", "test-provider")
	t.Setenv("BOTBIN_PAGE_KEY", "test-publisher")
	t.Setenv("BOTBIN_TOKEN", "test-ambient")
	for _, token := range []string{"", "test-upload"} {
		out, err := runHostingCommand(t.Context(), dir, "/usr/bin/env", token)
		if err != nil || strings.Contains(out, "test-") != (token != "") ||
			strings.Contains(out, "test-ambient") || strings.Contains(out, "test-provider") || strings.Contains(out, "test-publisher") ||
			!strings.Contains(out, "HOME="+dir) || strings.Contains(out, "BOTBIN_TOKEN=test-upload") != (token != "") {
			t.Fatal("unexpected helper environment", err)
		}
	}
	out, err := runHostingCommand(t.Context(), dir, "/usr/bin/bash", "", "-c", "printf '%06000d' 1")
	if err != nil || len(out) != 4096 {
		t.Fatal("stdout cap", len(out), err)
	}
	for token, want := range map[string]string{
		"":            "Suno MP3 preparation failed",
		"test-upload": "Botbin MP3 upload failed",
	} {
		out, err = runHostingCommand(t.Context(), dir, "/usr/bin/bash", token, "-c", "echo private-output; echo private-diagnostic >&2; exit 1")
		if err == nil || out != "" || err.Error() != want {
			t.Fatal("expected a safe, stage-specific error")
		}
	}
	if _, err := DownloadMP3(t.Context(), "https://example.org/song", 1024); err == nil {
		t.Fatal("unexpected download origin")
	}
}
