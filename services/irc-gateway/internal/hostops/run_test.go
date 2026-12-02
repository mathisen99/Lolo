package hostops

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLocalJobSelection(t *testing.T) {
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", d)
	p := filepath.Join(d, "lolo", "host-jobs")
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "report.bash"), []byte("echo report"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("report.bash", filepath.Join(p, "alias.bash")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "shared.bash"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(p, "shared.bash"), 0666); err != nil {
		t.Fatal(err)
	}
	names, err := Jobs()
	if err != nil || !slices.Equal(names, []string{"report"}) {
		t.Fatal(names, err)
	}
	for _, bad := range []string{"../report", "alias", "shared", "report.bash", "report with argument"} {
		if _, err := jobSource(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestInstalledOwnerShell(t *testing.T) {
	if os.Getenv("LOLO_TEST_HOST_RUNTIME") != "1" {
		t.Skip("requires the local user manager and bubblewrap")
	}
	ctx := context.Background()
	res, status := Run(ctx, "diagnostics", "set -eu\n[[ ! -e /home && ! -e /run/user && ! -e /proc/1/environ ]]\nfree -b\ncat /proc/uptime")
	if status != "ok" || !strings.Contains(res.Text, "Mem:") {
		t.Fatal(status, res)
	}
	// Read a real accounting file through a model-style pipeline without any
	// installed host jobs. The systemd user service used by this test has a cgroup.
	res, status = Run(ctx, "diagnostics", `set -eu
file=$(find /sys/fs/cgroup -type f -name memory.current -print -quit)
awk '/^[0-9]+$/ { print "measured", $1 }' "$file"
[[ ! -w "$file" ]]`)
	if status != "ok" || !strings.Contains(res.Text, "measured ") {
		t.Fatal(status, res)
	}
	res, status = Run(ctx, "diagnostics", "exit 17")
	if status != "command_failed" || res.Exit != 17 {
		t.Fatal(status, res)
	}
	res, status = Run(ctx, "diagnostics", "head -c 8192 /dev/urandom | base64")
	if status != "ok" || !res.Truncated {
		t.Fatal(status, res.Exit, res.Truncated)
	}

	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	jobDir := filepath.Join(dir, "lolo", "host-jobs")
	if err := os.MkdirAll(jobDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jobDir, "report.bash"), []byte("id -u; pwd"), 0600); err != nil {
		t.Fatal(err)
	}
	res, status = Run(ctx, "job", "report")
	home, _ := os.UserHomeDir()
	if status != "ok" || !strings.Contains(res.Text, home) {
		t.Fatal(status, res)
	}

	ready, after := filepath.Join(dir, "ready"), filepath.Join(dir, "escaped")
	// This locally installed fixture starts a child in the same transient unit.
	source := "touch '" + ready + "'\n(sleep 2; touch '" + after + "') &\nwait"
	if err := os.WriteFile(filepath.Join(jobDir, "wait.bash"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan string, 1)
	go func() { _, s := Run(child, "job", "wait"); done <- s }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if s := <-done; s != "cancelled" {
		t.Fatal(s)
	}
	time.Sleep(2100 * time.Millisecond)
	if _, err := os.Stat(after); !os.IsNotExist(err) {
		t.Fatal("cancelled child survived", err)
	}
}

func TestInstalledHostCommandAccess(t *testing.T) {
	if os.Getenv("LOLO_TEST_HOST_RUNTIME") != "1" {
		t.Skip("requires the local user manager")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "host-network\n")
	}))
	defer server.Close()
	resultFile := filepath.Join(t.TempDir(), "result")
	script := "set -eu\n[[ $PWD == \"$HOME\" && -w $HOME ]]\n" +
		"printf persisted > '" + resultFile + "'\n" +
		"curl --fail --silent --show-error --noproxy '*' '" + server.URL + "'\n" +
		"printf 'host-stdout\\n'\n"
	_, codexErr := exec.LookPath("codex")
	if codexErr == nil {
		script += "codex --version\n"
	}
	script += "head -c 8192 /dev/zero | tr '\\0' x >&2\n"
	out, status := Run(t.Context(), "shell", script)
	if status != "ok" || out.Exit != 0 || !out.Truncated || !strings.HasPrefix(out.Text, "host-network\nhost-stdout\n") {
		t.Fatal(status, out.Exit, out.Truncated)
	}
	if codexErr == nil && !strings.Contains(out.Text, "codex-cli") {
		t.Fatal("Codex was not available from the host shell")
	}
	if data, err := os.ReadFile(resultFile); err != nil || string(data) != "persisted" {
		t.Fatal(string(data), err)
	}

	cancelled, stop := context.WithCancel(t.Context())
	defer stop()
	timer := time.AfterFunc(250*time.Millisecond, stop)
	defer timer.Stop()
	_, status = Run(cancelled, "shell", "sleep 30")
	if status != "cancelled" {
		t.Fatal(status)
	}
}

func TestPingTargetIsOneAddress(t *testing.T) {
	for _, target := range []string{"google.com", "localhost", "dns.example.", "192.0.2.1", "2001:db8::1"} {
		if !pingTarget(target) {
			t.Fatal(target)
		}
	}
	for _, target := range []string{"", "-f", "host;id", "host another", "https://example.org", "example..org", "224.0.0.1", "ff02::1", "example\n.org"} {
		if pingTarget(target) {
			t.Fatal(target)
		}
	}
}
