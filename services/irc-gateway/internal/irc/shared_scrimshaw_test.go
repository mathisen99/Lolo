package irc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	"lolo.local/irc-gateway/internal/state"
)

// Only the model is live. Both Botbin publishers and the raw score are fixtures.
func TestLiveModelChoosesPlayerForSharedScore(t *testing.T) {
	source := os.Getenv("LOLO_LIVE_SHARED_SCORE_WORKER_SOURCE")
	if source == "" {
		t.Skip("set LOLO_LIVE_SHARED_SCORE_WORKER_SOURCE and OPENAI_API_KEY for the model replay")
	}
	const raw = "https://scores.example/final"
	const score = "title Evening Bells\r\ncomposer Melody\r\ntempo 100\r\nbeats 4\r\nsteps 1\r\nvoice lead flute\r\npattern A\r\nlead | C4 D4 E4 G4 |\r\nloop A\r\n"
	const link = "https://botbin.net/site/aB0012cD3456"
	var published atomic.Int32
	publisher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Score string }
		if r.Method != "POST" || r.URL.Path != "/scrimshaw" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Score != score {
			t.Errorf("unexpected publication, endpoint %s, original score preserved %t", r.URL.Path, body.Score == score)
			http.Error(w, "unexpected publication", 400)
			return
		}
		published.Add(1)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"viewer_url":%q,"expires_at":"2099-12-03T00:00:00Z"}`, link)
	}))
	defer publisher.Close()
	init := fmt.Sprintf(`g.fetchFile = func(_ context.Context, url string, _ int64) (publicweb.File,error) {
		if url != %q { return publicweb.File{},context.Canceled }; return publicweb.File{Bytes:[]byte(%q), Type:"text/plain"},nil }
	g.inspectSource = func(_ context.Context, url string, _ bool, _ string) (publicweb.Sample,error) {
		if url != %q { return publicweb.Sample{},context.Canceled }; return publicweb.Sample{URL:url,Text:%q,Type:"text/plain"},nil }`, raw, score, raw, score)
	buildFixtureWorker(t, source, "https://api.openai.com/v1", init,
		fixtureReplacement{"internal/features/botbin/scrimshaw.go", "https://botbin.net/api/lolo/scrimshaw", publisher.URL + "/scrimshaw"},
		fixtureReplacement{"internal/features/botbin/page.go", "https://botbin.net/api/lolo/pages", publisher.URL + "/pages"})
	withLiveAgentEnv(t, []string{"BOTBIN_TOKEN=fixture", "BOTBIN_PAGE_KEY=" + strings.Repeat("x", 64), "BROWSERBASE_API_KEY="}, func(s *session, ask liveMention) {
		for _, name := range []string{toolspec.Scrimshaw.Name, toolspec.PublishPage.Name, toolspec.Page.Name} {
			if _, err := s.g.DB.Exec("DELETE FROM tool_policy WHERE network=? AND rule=?", s.g.DB.Network, name); err != nil {
				t.Fatal(err)
			}
		}
		for _, line := range []string{
			":Melody!u@fixture PRIVMSG #fixture :Here is my Scrimshaw score Evening Bells: https://scores.example/draft",
			":Melody!u@fixture PRIVMSG #fixture :Fixed the last bar: " + raw,
		} {
			if err := s.handle(girc.ParseEvent(line)); err != nil {
				t.Fatal(err)
			}
		}
		reply, calls := ask("Tester", "#fixture", "Lolo can you play the song they were making? the Scrimshaw one")
		if published.Load() != 1 || !slices.Contains(calls, toolspec.Scrimshaw.Name) || slices.Contains(calls, toolspec.PublishPage.Name) || !strings.Contains(reply, strings.ToLower(link)) {
			t.Fatalf("published=%d reply=%q calls=%v", published.Load(), reply, calls)
		}
		result := modelChoice(t, s, "#fixture", "tester!u@fixture", toolspec.TaskActivity.Name,
			map[string]string{"view": "inspect", "scope": "channel", "reference": "", "query": "", "offset": ""})
		log, ok := result.Data.(state.TaskActivity)
		if !ok || log.Tools[toolspec.Scrimshaw.Name] != 1 || log.Tools[toolspec.PublishPage.Name] != 0 {
			t.Fatalf("incorrect player activity: %+v", result)
		}
	})
}
