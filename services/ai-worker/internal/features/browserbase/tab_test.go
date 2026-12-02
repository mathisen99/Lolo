package browserbase

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestTabAccessAndIsolation(t *testing.T) {
	client := New("")
	denied := errors.New("not_permitted")
	calls := 0
	auth := func(op, raw string) error {
		calls++
		if op != "rendered" || raw != "https://1.1.1.1/" {
			t.Fatal(op, raw)
		}
		return denied
	}
	for _, mode := range []string{"inspect", "screenshot", "pdf"} {
		if _, _, err := client.UseTab(t.Context(), new(Tab), "https://1.1.1.1/", mode, "", auth); !errors.Is(err, denied) {
			t.Fatal(mode, err)
		}
	}
	for _, raw := range []string{"", "http://127.0.0.1/"} {
		if _, _, err := client.UseTab(t.Context(), new(Tab), raw, "screenshot", "", auth); err == nil {
			t.Fatal(raw)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	base, _ := url.Parse("https://site.test/")
	origins := assetOrigins(`<img src="https://cdn.test/p.png"><link rel="stylesheet" href="https://css.test/a"><link rel="canonical" href="https://other.test/"><script src="https://cdn.test/s"></script>`, base)
	if !slices.Equal(origins, []string{"https://cdn.test", "https://css.test"}) {
		t.Fatal(origins)
	}
}

// Real Chromium talks only to a fixture proxy. Production URL checks and CDP
// interception see the public numeric host, without contacting that host.
func TestChromiumTabStateAndCapture(t *testing.T) {
	chrome := os.Getenv("LOLO_TEST_CHROMIUM")
	if chrome == "" {
		t.Skip("set LOLO_TEST_CHROMIUM to a local Chromium binary")
	}
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "1.1.1.1" || r.Method != "GET" {
			http.Error(w, "unexpected fixture request", 403)
			return
		}
		if r.URL.Path == "/denied" {
			http.Error(w, "forbidden", 403)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Fixture</title><details><summary>Notes</summary>Expanded evidence</details><div style="height:2000px"></div><p>Last line</p>`)
	}))
	defer fixture.Close()
	dir, err := os.MkdirTemp("", "lolo-test-chrome-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Chromium utility processes can flush their profiles just after the parent exits.
		for i := 0; i < 20; i++ {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Error("could not clean up temporary browser profile")
	})
	proc := exec.Command(chrome, "--headless", "--disable-features=HttpsUpgrades,HttpsFirstBalancedModeAutoEnable", "--disable-background-networking", "--disable-gpu", "--no-first-run", "--user-data-dir="+dir, "--remote-debugging-port=0", "--proxy-server="+fixture.URL, "about:blank")
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { proc.Process.Signal(syscall.SIGTERM); proc.Wait() }()
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	var port []byte
	for len(port) == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("Chromium failed to start")
		case <-time.After(50 * time.Millisecond):
		}
		port, _ = os.ReadFile(filepath.Join(dir, "DevToolsActivePort"))
	}
	addr, _, _ := strings.Cut(string(port), "\n")
	resp, err := http.Get("http://127.0.0.1:" + addr + "/json/list")
	if err != nil {
		t.Fatal(err)
	}
	var targets []struct{ Type, WebSocketDebuggerURL string }
	err = json.NewDecoder(resp.Body).Decode(&targets)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	idx := slices.IndexFunc(targets, func(e struct{ Type, WebSocketDebuggerURL string }) bool { return e.Type == "page" })
	if idx < 0 {
		t.Fatal("no page target")
	}
	conn, _, err := websocket.Dial(ctx, targets[idx].WebSocketDebuggerURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := url.Parse("http://1.1.1.1/")
	tab := Tab{entry: entry, browser: &browserTab{cdp: &cdp{conn: conn, hosts: []string{entry.Hostname()}}, close: func() { conn.CloseNow() }}}
	defer tab.Close()
	if err := tab.browser.prepare(ctx); err != nil {
		t.Fatal(err)
	}
	client := New("")
	auth := func(op, raw string) error {
		if op != "rendered" {
			t.Fatal(op)
		}
		return nil
	}
	step := func(raw, mode, target string) (TabView, []byte) {
		t.Helper()
		view, file, err := client.UseTab(ctx, &tab, raw, mode, target, auth)
		if err != nil {
			t.Fatal(mode, err)
		}
		return view, file
	}
	view, _ := step("http://1.1.1.1/fixture", "inspect", "")
	if !slices.Contains(view.Sections, "Notes") || strings.Contains(view.Text, "Expanded evidence") {
		t.Fatal(view)
	}
	view, _ = step("", "expand", "Notes")
	if !strings.Contains(view.Text, "Expanded evidence") {
		t.Fatal(view)
	}
	view, _ = step("", "scroll", "bottom")
	if view.ScrollY < 1000 || !strings.Contains(view.Text, "Last line") {
		t.Fatal(view)
	}
	for _, size := range []string{"viewport", "full"} {
		_, data := step("", "screenshot", size)
		img, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || img.Width < 1200 || (size == "full" && img.Height < 2000) || (size == "viewport" && (img.Height != 800 || img.Width != 1280)) {
			t.Fatal(size, img, err)
		}
	}
	_, pdf := step("", "pdf", "")
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatal("invalid PDF")
	}
	if _, b, e := client.UseTab(ctx, &tab, "http://1.1.1.1/denied", "screenshot", "", auth); e == nil || e.Error() != "page_access_denied" || b != nil || tab.browser != nil {
		t.Fatal("denied navigation", e)
	}
}
