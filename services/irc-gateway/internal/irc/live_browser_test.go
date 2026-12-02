package irc

import (
	"bytes"
	"image/png"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

// Only this opt-in replay uploads public example.com captures to Botbin for 24 hours.
func TestLiveBrowserCaptureDelivery(t *testing.T) {
	if os.Getenv("LOLO_TEST_BROWSER_PUBLISH") != "1" {
		t.Skip("requires Browserbase and disposable Botbin publications")
	}
	withLiveAgentEnv(t, nil, func(s *session, mention liveMention) {
		if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule IN (?,?)", s.g.DB.Network, toolspec.Files.Name, toolspec.Page.Name); err != nil {
			t.Fatal(err)
		}
		if err := s.handle(girc.ParseEvent(":Visitor!u@fixture JOIN #fixture")); err != nil {
			t.Fatal(err)
		}
		answer, calls := mention("Visitor", "#fixture", "Lolo, take a screenshot of https://example.com/ and give me a Botbin link. Also send me a printable PDF of that page.")
		if !slices.Contains(calls, toolspec.Files.Name) || !slices.Contains(calls, toolspec.Page.Name) {
			t.Fatal("missing capture/publication", calls, answer)
		}
		var sessions, measured int
		if err := s.g.DB.QueryRow("SELECT count(*),coalesce(sum(status='measured'),0) FROM billing_calls WHERE kind='browserbase.session'").Scan(&sessions, &measured); err != nil {
			t.Fatal(err)
		}
		if sessions != 1 || measured != 1 {
			t.Fatalf("expected both files from one settled session, got %d sessions (%d measured)", sessions, measured)
		}
		rows, err := s.g.DB.Query("SELECT url FROM artifact_receipts WHERE kind=?", toolspec.Files.Name)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		seen := map[string]bool{}
		client := http.Client{Timeout: 10 * time.Second}
		for rows.Next() {
			var viewer string
			if err := rows.Scan(&viewer); err != nil {
				t.Fatal(err)
			}
			if !v1.ViewerURL(viewer) || !strings.Contains(answer, strings.ToLower(viewer)) {
				t.Fatal("missing viewer link in reply", viewer, answer)
			}
			id := strings.TrimPrefix(viewer, "https://botbin.net/paste/")
			for _, ext := range []string{"png", "pdf"} {
				r, err := client.Get("https://files.botbin.net/" + id + "." + ext)
				if err != nil {
					t.Fatal(err)
				}
				data, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
				r.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				if r.StatusCode != 200 {
					continue
				}
				if ext == "png" {
					img, err := png.DecodeConfig(bytes.NewReader(data))
					if err != nil || img.Width < 1 || img.Height < 1 {
						continue
					}
				} else if !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.Contains(data, []byte("%%EOF")) {
					continue
				}
				seen[ext] = true
				t.Logf("verified %s, %d bytes, %s", ext, len(data), viewer)
				break
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if len(seen) != 2 {
			t.Fatal("expected a readable PNG and PDF", seen, answer)
		}
	})
}
