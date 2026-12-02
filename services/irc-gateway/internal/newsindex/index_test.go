package newsindex

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

type fixtureEmbed struct {
	calls atomic.Int32
	fail  bool
}

func axis(i int) []byte {
	v := make([]float64, v1.NewsDimensions)
	v[i] = 1
	return v1.PackNewsVector(v)
}
func (f *fixtureEmbed) EmbedNews(_ context.Context, q v1.NewsEmbedRequest) (v1.NewsEmbeddings, error) {
	f.calls.Add(1)
	r := v1.NewsEmbeddings{Space: v1.NewsSpace, Status: "ok", Input: int64(len(q.Texts) * 7)}
	if f.fail {
		r.Status = "invalid_response"
		return r, nil
	}
	for _, str := range q.Texts {
		i := 1
		if str == "Consumer GPUs speed up on-device generation" || str == "local model inference" {
			i = 0
		}
		r.Vectors = append(r.Vectors, axis(i))
	}
	return r, nil
}
func dbFixture(t testing.TB) *state.Store {
	t.Helper()
	s, e := state.Open(t.TempDir(), "test", "run", "#test-room")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func item(id, title string) v1.FeedItem {
	return v1.FeedItem{ID: id, Title: title, URL: "https://news.example/" + id, Position: 1}
}
func insert(t testing.TB, db *state.Store, room, source string, at time.Time, items ...v1.FeedItem) {
	t.Helper()
	if e := db.QueueNews(t.Context(), room, source, 50, items, at); e != nil {
		t.Fatal(e)
	}
	for {
		more, e := db.ImportNews(t.Context())
		if e != nil {
			t.Fatal(e)
		}
		if !more {
			break
		}
	}
}
func hits(t testing.TB, r v1.ToolResult) ([]state.NewsHit, string) {
	t.Helper()
	if r.Status != "ok" {
		t.Fatal(r)
	}
	d := r.Data.(map[string]any)
	return d["items"].([]state.NewsHit), d["retrieval"].(string)
}
func TestArchiveHybridScopeUsageChangesAndFallback(t *testing.T) {
	db := dbFixture(t)
	worker := &fixtureEmbed{}
	svc := Service{db, worker, 16000}
	ctx := t.Context()
	now := time.Now().Truncate(time.Second)
	q := state.NewsQuery{Room: "#local", Text: "local model inference", Since: now.Add(-7 * 24 * time.Hour), Until: now.Add(time.Hour), Limit: 5}
	const gpu = "Consumer GPUs speed up on-device generation"
	hit := item("1", gpu)
	exact := item("2", "llama.cpp releases a small update")
	expired := item("3", gpu)
	expired.Published = now.Add(-12 * 24 * time.Hour).Unix()
	insert(t, db, "#local", v1.HackerNewsTop, now, hit, exact, expired)
	insert(t, db, "#other", v1.HackerNewsTop, now, item("hidden", gpu))
	insert(t, db, "#local", "https://publisher.example/rss?token=private", now, item("private", gpu))
	q.Text = "llama.cpp"
	got, mode := hits(t, svc.Search(ctx, q, ""))
	if mode != "lexical" || len(got) != 1 || got[0].SourceID != "2" {
		t.Fatal(got, mode)
	}
	if e := svc.Index(ctx, now); e != nil {
		t.Fatal(e)
	}
	insert(t, db, "#local", v1.HackerNewsTop, now, hit, exact)
	if e := svc.Index(ctx, now); e != nil || worker.calls.Load() != 1 {
		t.Fatal(e, worker.calls.Load())
	}
	if e := db.BillRequest("req", "reader!u@host", "#local", now); e != nil {
		t.Fatal(e)
	}
	q.Text = "local model inference"
	r := svc.Search(ctx, q, "req")
	got, mode = hits(t, r)
	if mode != "hybrid" || len(got) != 1 || got[0].SourceID != "1" || got[0].Summary != "" || len(r.ResourceURLs) != 1 || len(r.SourceURLs) != 0 {
		t.Fatal(r)
	}
	var tokens, cost, calls int
	if e := db.QueryRow("SELECT input,nano_usd FROM billing_calls WHERE request='req' AND kind='openai.news_embedding_query'").Scan(&tokens, &cost); e != nil || tokens != 7 || cost != 140 {
		t.Fatal(tokens, cost, e)
	}
	if e := db.QueryRow("SELECT count(*) FROM news_vectors WHERE vector IS NOT NULL").Scan(&calls); e != nil || calls != 2 {
		t.Fatal(calls, e)
	}
	q.Source = "https://other.example/feed"
	got, _ = hits(t, svc.Search(ctx, q, "req"))
	if len(got) != 0 || worker.calls.Load() != 2 {
		t.Fatal(got, worker.calls.Load())
	}
	hit.Summary = "A publisher-supplied correction"
	insert(t, db, "#local", v1.HackerNewsTop, now.Add(time.Second), hit)
	if e := svc.Index(ctx, now.Add(time.Second)); e != nil || worker.calls.Load() != 3 {
		t.Fatal(e)
	}
	q.Source = ""
	q.Text = "llama.cpp"
	svc.Daily = 0
	got, mode = hits(t, svc.Search(ctx, q, "req"))
	if len(got) != 1 || mode != "lexical" || worker.calls.Load() != 3 {
		t.Fatal(got, mode)
	}
	svc.Daily = 16000
	worker.fail = true
	got, mode = hits(t, svc.Search(ctx, q, "req"))
	if len(got) == 0 || got[0].SourceID != "2" || mode != "lexical" {
		t.Fatal(got, mode)
	}
	if e := db.Prune(now.AddDate(0, 0, 31)); e != nil {
		t.Fatal(e)
	}
	if e := db.QueryRow("SELECT count(*) FROM news_items").Scan(&calls); e != nil || calls != 0 {
		t.Fatal(e, calls)
	}
}
func TestBudgetAndLeaseSurviveConcurrentUsersAndRestart(t *testing.T) {
	db := dbFixture(t)
	ctx := t.Context()
	now := time.Now()
	results := make(chan string, 12)
	for range 12 {
		go func() {
			id, e := db.ReserveNews(ctx, "query", 80, 100, now)
			if e != nil {
				t.Error(e)
			}
			results <- id
		}()
	}
	n := 0
	for range 12 {
		if <-results != "" {
			n++
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
	id, e := db.ReserveNews(ctx, "index", 80, 100, now.UTC().AddDate(0, 0, 1))
	if e != nil || id == "" {
		t.Fatal(id, e)
	}
	insert(t, db, "#one", v1.HackerNewsTop, now, item("x", "News"))
	c, w, e := db.ClaimNews(ctx, now)
	if e != nil || len(w) != 1 {
		t.Fatal(w, e)
	}
	_, other, e := db.ClaimNews(ctx, now)
	if e != nil || len(other) > 0 {
		t.Fatal(other, e)
	}
	next, w2, e := db.ClaimNews(ctx, now.Add(6*time.Minute))
	if e != nil || len(w2) != 1 || next == c {
		t.Fatal(w2, e)
	}
	if e = db.FinishNews(ctx, c, w, [][]byte{axis(0)}, now); e != nil {
		t.Fatal(e)
	}
	var actual string
	if e = db.QueryRow("SELECT claim FROM news_vectors").Scan(&actual); e != nil || actual != next {
		t.Fatal(actual, e)
	}
	if e = db.FinishNews(ctx, next, w2, [][]byte{{1}}, now.Add(time.Hour)); e != nil {
		t.Fatal(e)
	}
	_, w, e = db.ClaimNews(ctx, now.Add(time.Minute*10))
	if e != nil || len(w) != 0 {
		t.Fatal(w, e)
	}
	_, w, e = db.ClaimNews(ctx, now.Add(2*time.Hour))
	if e != nil || len(w) != 1 {
		t.Fatal(w, e)
	}
}

func BenchmarkNewsSearch(b *testing.B) {
	db := dbFixture(b)
	now := time.Now().Truncate(time.Second)
	ctx := b.Context()
	topics := []string{"Observatory publishes new orbital survey", "An illustrated history of portable keyboards", "Database developers describe journal recovery", "Ocean researchers release tide measurements", "New audio codec for low bandwidth broadcasts", "Rail operator revises overnight timetable", "A guide to compiling a small systems language", "Museum digitizes handwritten maps"}
	related := map[int]string{97: "Consumer GPUs speed up on-device generation", 321: "Measuring quantized decoder throughput on desktops", 638: "Running a compact transformer without a cloud connection", 1109: "Benchmarking laptop accelerators for text generation", 1723: "How to fit language model weights in graphics memory"}
	relevant := map[string]bool{}
	for _, title := range related {
		relevant[title] = true
	}
	for i := 0; i < 2000; i += 50 {
		var items []v1.FeedItem
		for j := i; j < i+50; j++ {
			title := fmt.Sprintf("%s, edition %d", topics[j%len(topics)], j)
			if j == 148 {
				title = "llama.cpp kernel update"
			}
			if v, ok := related[j]; ok {
				title = v
			}
			items = append(items, item(fmt.Sprint(j), title))
		}
		insert(b, db, "#news", v1.HackerNewsTop, now, items...)
	}
	for {
		claim, work, e := db.ClaimNews(ctx, now)
		if e != nil {
			b.Fatal(e)
		}
		if len(work) == 0 {
			break
		}
		var vs [][]byte
		for _, w := range work {
			i := 1
			if relevant[w.Text] {
				i = 0
			}
			vs = append(vs, axis(i))
		}
		if e = db.FinishNews(ctx, claim, work, vs, now); e != nil {
			b.Fatal(e)
		}
	}
	q := state.NewsQuery{Room: "#news", Since: now.AddDate(0, 0, -7), Until: now.Add(time.Minute), Limit: 5}
	for _, kind := range []string{"lexical", "vector", "hybrid"} {
		b.Run(kind, func(b *testing.B) {
			q.Text = "llama.cpp"
			var v []byte
			if kind != "lexical" {
				v = axis(0)
			}
			if kind == "vector" {
				q.Text = ""
			}
			b.ResetTimer()
			for b.Loop() {
				h, _, e := db.SearchNews(ctx, q, v)
				if e != nil || len(h) == 0 {
					b.Fatal(h, e)
				}
				if kind == "vector" && h[0].SourceID != "97" || kind != "vector" && h[0].SourceID != "148" {
					b.Fatal(h)
				}
				if kind != "lexical" && len(h) != 5 {
					b.Fatal(h)
				}
				if kind == "hybrid" && (h[1].SourceID != "97" || h[4].SourceID != "1109") {
					b.Fatal(h)
				}
			}
		})
	}
}

type oldWorker struct{}

func (oldWorker) EmbedNews(context.Context, v1.NewsEmbedRequest) (v1.NewsEmbeddings, error) {
	return v1.NewsEmbeddings{}, unixhttp.ErrEndpointMissing
}

func TestSmallAllowanceAndOldWorker(t *testing.T) {
	db := dbFixture(t)
	ctx := t.Context()
	now := time.Now()
	insert(t, db, "#room", v1.HackerNewsTop, now, item("1", "Short"), item("2", "An article too long for this particular limit"))
	worker := &fixtureEmbed{}
	svc := Service{db, worker, 12}
	if e := svc.Index(ctx, now); e != nil || worker.calls.Load() != 1 {
		t.Fatal(e, worker.calls.Load())
	}
	svc.Worker = oldWorker{}
	svc.Daily = 1000
	if e := db.BillRequest("req", "reader!u@host", "#room", now); e != nil {
		t.Fatal(e)
	}
	got, mode := hits(t, svc.Search(ctx, state.NewsQuery{Room: "#room", Text: "Short", Limit: 5, Since: now.Add(-time.Hour), Until: now.Add(time.Hour)}, "req"))
	if mode != "lexical" || len(got) != 1 {
		t.Fatal(mode, got)
	}
	var receipts, skips int
	if e := db.QueryRow("SELECT (SELECT count(*) FROM billing_calls WHERE request='req'),(SELECT count(*) FROM news_embed_usage WHERE kind='query' AND status='not_submitted' AND tokens=0)").Scan(&receipts, &skips); e != nil || receipts != 0 || skips != 1 {
		t.Fatal(receipts, skips, e)
	}
}

func TestSeedRetainedSnapshotsAndScopedOneOff(t *testing.T) {
	db := dbFixture(t)
	ctx := t.Context()
	now := time.Now()
	const source = "https://publisher.example/rss"
	const owner = "editor!u@host"
	if _, e := db.Exec("INSERT INTO users VALUES(?,?,'admin')", db.Network, owner); e != nil {
		t.Fatal(e)
	}
	snap := v1.FeedSnapshot{Items: []v1.FeedItem{item("1", "First"), item("2", "Second")}}
	snap.Items[1].Position = 2
	for _, room := range []string{"#news", "#paused"} {
		id, e := db.SaveFeedWatch(ctx, state.FeedWatch{Room: room, Owner: owner, Source: source, Cutoff: 1}, snap, false, now)
		if e != nil {
			t.Fatal(e)
		}
		if room == "#paused" {
			if e = db.SetFeedState(id, "pause"); e != nil {
				t.Fatal(e)
			}
		}
	}
	// A database written by the preceding release has only its latest shared snapshot.
	if _, e := db.Exec("DELETE FROM news_inbox"); e != nil {
		t.Fatal(e)
	}
	if e := db.SeedNews(ctx); e != nil {
		t.Fatal(e)
	}
	for _, scope := range [][2]string{{"#news", source}, {"#paused", source}, {"#other", source}, {"#other", "https://publisher.example/private/capability"}} {
		if e := db.QueueReadNews(ctx, scope[0], scope[1], 2, snap.Items, now); e != nil {
			t.Fatal(e)
		}
	}
	for {
		ok, e := db.ImportNews(ctx)
		if e != nil {
			t.Fatal(e)
		}
		if !ok {
			break
		}
	}
	var total, allowed int
	if e := db.QueryRow("SELECT count(*),sum(room='#news') FROM news_items").Scan(&total, &allowed); e != nil || total != 2 || allowed != 2 {
		t.Fatal(total, allowed, e)
	}
}

func TestUnsafeLinksKeepDistinctObservedHeadlines(t *testing.T) {
	db := dbFixture(t)
	ctx := t.Context()
	now := time.Now()
	a, b := item("a", "Publisher bulletin one"), item("b", "Publisher bulletin two")
	a.URL = "https://publisher.example/a?token=private"
	b.URL = "http://127.0.0.1/secret"
	insert(t, db, "#news", v1.HackerNewsTop, now, a, b)
	svc := Service{DB: db}
	r := svc.Search(ctx, state.NewsQuery{Room: "#news", Text: "bulletin", Since: now.Add(-time.Hour), Until: now.Add(time.Hour), Limit: 5}, "")
	got, _ := hits(t, r)
	if len(got) != 2 || got[0].URL != "" || got[1].URL != "" || len(r.ResourceURLs) != 0 {
		t.Fatal(r)
	}
}

func TestConcurrentIndexClaimsOnlyOneProviderBatch(t *testing.T) {
	db := dbFixture(t)
	ctx := t.Context()
	now := time.Now()
	insert(t, db, "#news", v1.HackerNewsTop, now, item("1", "One observed headline"))
	worker := &fixtureEmbed{}
	svc := Service{db, worker, 1000}
	ready := make(chan struct{})
	done := make(chan error, 8)
	for range 8 {
		go func() { <-ready; done <- svc.Index(ctx, now) }()
	}
	close(ready)
	for range 8 {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	if worker.calls.Load() != 1 {
		t.Fatal(worker.calls.Load())
	}
}
