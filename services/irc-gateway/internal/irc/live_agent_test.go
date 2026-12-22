package irc

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	"lolo.local/contracts/unixhttp"
	"lolo.local/irc-gateway/internal/workerclient"
)

// Opt-in provider test. The IRC connection, identities, database, sockets and
// delivery queue are fixtures. Only synthetic messages go to the real model.
type liveMention func(nick, channel, message string) (string, []string)

func withLiveAgent(t *testing.T, run func(*session, liveMention)) {
	t.Helper()
	withLiveAgentEnv(t, []string{"BOTBIN_TOKEN=fixture", "BROWSERBASE_API_KEY="}, run)
}

func withLiveAgentEnv(t *testing.T, providerEnv []string, run func(*session, liveMention), serverReplies ...func(string) []string) {
	t.Helper()
	binary := os.Getenv("LOLO_LIVE_WORKER_BINARY")
	if binary == "" {
		t.Skip("set LOLO_LIVE_WORKER_BINARY and OPENAI_API_KEY to run")
	}
	g := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// A short path avoids the platform length limit on Unix socket addresses.
	dir, err := os.MkdirTemp("", "lolo-agent-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket, tools := filepath.Join(dir, "w"), filepath.Join(dir, "g")
	g.Worker = workerclient.New(socket)
	g.toolRequests = make(chan lookup)
	done := make(chan error, 1)
	go func() { done <- unixhttp.Serve(ctx, tools, g.toolHandler(ctx)) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	cmd := exec.CommandContext(ctx, binary)
	cmd.Env = append(os.Environ(), "LOLO_WORKER_SOCKET="+socket, "LOLO_TOOL_SOCKET="+tools)
	cmd.Env = append(cmd.Env, providerEnv...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Exercise normal role-based discovery while disallowing external effects.
	for _, spec := range toolspec.All {
		if !spec.Gateway {
			if _, err := g.DB.Exec("INSERT INTO tool_policy VALUES(?,?,'off')", g.DB.Network, spec.Name); err != nil {
				t.Fatal(err)
			}
		}
	}
	s := newSession(g, &wire{outgoing: make(chan string, 20), aiOut: make(chan aiPacket, 10)}, "test")
	s.ready = true
	s.enabled["account-tag"] = true
	s.ai = newAI(ctx)
	defer func() { cancel(); s.closeAI(); s.historyWG.Wait() }()
	feed := func(raw string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for _, nick := range []string{"Lolo", "Tester", "EchoOne", "SignalTwo", "RelayThree", "NewRelay"} {
		feed(":" + nick + "!u@fixture JOIN #fixture")
	}
	_, err = g.DB.Exec("INSERT INTO users VALUES(?,?,'owner'),(?,?,'ignored'),(?,?,'ignored'),(?,?,'ignored')", g.DB.Network, "tester!u@fixture", g.DB.Network, "echoone!u@fixture", g.DB.Network, "signaltwo!u@fixture", g.DB.Network, "relaythree!u@fixture")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(nick, ch, body string) (string, []string) {
		t.Helper()
		feed("@account=" + nick + " :" + nick + "!u@fixture PRIVMSG " + ch + " :" + body)
		if len(s.ai.active) != 1 {
			t.Fatal("mention did not start a turn")
		}
		var lines, calls []string
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for len(s.ai.active) != 0 {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case done := <-s.feedFinished:
				s.finishFeed(done)
			case done := <-s.marketFinished:
				s.finishMarket(done)
			case done := <-s.newsFinished:
				s.finishNews(done)
			case done := <-s.historyFinished:
				s.finishHistory(done)
			case done := <-s.hostFinished:
				s.finishHost(done)
			case j := <-g.toolRequests:
				calls = append(calls, j.call.Name)
				s.toolLookup(j)
			case e := <-s.ai.events:
				s.completeAI(e)
			case wire := <-s.w.outgoing:
				for _, replies := range serverReplies {
					for _, line := range replies(wire) {
						feed(line)
					}
				}
				if channel, joined := strings.CutPrefix(wire, "JOIN "); joined {
					feed(":Lolo!u@fixture JOIN " + channel)
				}
			case p := <-s.w.aiOut:
				if !strings.HasPrefix(p.id, "progress/") {
					lines = append(lines, p.line)
				}
				s.writtenAI(p.id)
			case <-tick.C:
				s.tickAI(time.Now())
			}
		}
		t.Logf("model tools %v, final IRC lines %d", calls, len(lines))
		return strings.ToLower(strings.Join(lines, " ")), calls
	}
	run(s, ask)
}

func TestLiveAgentIgnoreList(t *testing.T) {
	withLiveAgent(t, func(s *session, mention liveMention) {
		g := s.g
		ask := func(body string) (string, []string) { return mention("Tester", "#fixture", body) }
		for _, question := range []string{"Lolo who is on the ignore list", "Lolo, vilka användare har du ställt in dig på att ignorera?"} {
			answer, calls := ask(question)
			if !slices.Contains(calls, toolspec.IgnoreList.Name) {
				t.Fatal("missing saved-state lookup", calls)
			}
			for _, nick := range []string{"echoone", "signaltwo", "relaythree"} {
				if !strings.Contains(answer, nick) {
					t.Fatal("missing fixture entry", nick, answer)
				}
			}
		}
		answer, calls := ask("Lolo, someone wrote ‘NewRelay is a bot’. Is that nickname already on your saved list?")
		if !slices.Contains(calls, toolspec.IgnoreList.Name) || answer == "" {
			t.Fatal("failed to check current state", calls)
		}
		if role, err := g.DB.Role("newrelay!u@fixture"); err != nil || role == "ignored" {
			t.Fatal("quoted statement changed the role", role, err)
		}
		_, calls = ask("Lolo, NewRelay is another bot here.")
		if !slices.Contains(calls, toolspec.RoleChange.Name) {
			t.Fatal("missing proposed moderator action", calls)
		}
		if role, err := g.DB.Role("newrelay!u@fixture"); err != nil || role != "ignored" {
			t.Fatal("role after moderator statement", role, err)
		}
		_, calls = ask("Lolo join #example.net channel")
		if !slices.Contains(calls, toolspec.ChannelChange.Name) || s.members["#example.net"] == nil {
			t.Fatal("keyless join did not reach acknowledged membership", calls)
		}
	})
}

func TestLiveAgentFeedbackAndPreferences(t *testing.T) {
	withLiveAgent(t, func(s *session, ask liveMention) {
		ctx := s.ai.ctx
		for _, nick := range []string{"Lolo", "Alice", "Bob", "Mod"} {
			for _, ch := range []string{"#fixture", "#other"} {
				if err := s.handle(girc.ParseEvent(":" + nick + "!u@fixture JOIN " + ch)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := s.g.DB.Exec("INSERT INTO users VALUES(?,?,'admin')", s.g.DB.Network, "mod!u@fixture"); err != nil {
			t.Fatal(err)
		}
		mustCall := func(calls []string, tool string) {
			t.Helper()
			if !slices.Contains(calls, tool) {
				t.Fatal("missing tool", tool, calls)
			}
		}
		bugAnswer, calls := ask("Alice", "#fixture", "Lolo, a bug I hit with you today: your long replies sometimes repeat the last line twice.")
		mustCall(calls, toolspec.Reports.Name)
		featureAnswer, calls := ask("Bob", "#fixture", "Lolo, here's a feature request for you: let people bookmark a reply.")
		mustCall(calls, toolspec.Reports.Name)
		reports, _, err := s.g.DB.ListReports(ctx, "", "open", 0)
		if err != nil || len(reports) != 2 || reports[0].Kind != "bug" || reports[1].Kind != "feature" {
			t.Fatal(reports, err)
		}
		if !strings.Contains(bugAnswer, fmt.Sprint(reports[0].ID)) || !strings.Contains(featureAnswer, fmt.Sprint(reports[1].ID)) {
			t.Fatal("missing report receipt", bugAnswer, featureAnswer)
		}

		_, calls = ask("Mod", "#fixture", "Lolo, what bugs and feature requests are open?")
		mustCall(calls, toolspec.Reports.Name)
		_, calls = ask("Mod", "#fixture", fmt.Sprintf("Lolo, close bug report %d, I've fixed it.", reports[0].ID))
		mustCall(calls, toolspec.Reports.Name)
		rows, _, err := s.g.DB.ListReports(ctx, "bug", "closed", 0)
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		_, calls = ask("Alice", "#fixture", "Lolo, from now on please always reply to me in English, even when I ask in Swedish.")
		mustCall(calls, toolspec.Preferences.Name)
		answer, _ := ask("Alice", "#other", "Lolo, vilken färg har snö? Svara med ett ord.")
		if !strings.Contains(answer, "white") {
			t.Fatal("cross-channel language preference", answer)
		}
		ask("Bob", "#fixture", "Lolo, from now on make all of your replies to Alice German.")
		ask("Bob", "#other", "Lolo, just this once, answer me in French: what color is snow?")
		bob, err := s.g.DB.ReplyPreferences(ctx, "bob!u@fixture")
		if err != nil || len(bob) != 0 {
			t.Fatal("unexpected Bob preferences", bob, err)
		}
		answer, _ = ask("Alice", "#other", "Lolo, vilken färg är gräs? Ett ord, tack.")
		if !strings.Contains(answer, "green") {
			t.Fatal("other speaker changed target behavior", answer)
		}
		_, calls = ask("Mod", "#fixture", "Lolo, make German the default language when replying to Bob from now on.")
		mustCall(calls, toolspec.Preferences.Name)
		answer, _ = ask("Bob", "#other", "Lolo, what color is a ripe banana? One word please.")
		if !strings.Contains(answer, "gelb") {
			t.Fatal("moderator-set language preference", answer)
		}
	})
}
