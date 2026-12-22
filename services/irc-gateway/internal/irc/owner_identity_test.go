package irc

import (
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func ownerSession(t *testing.T) (*session, *testWorker, func(string)) {
	t.Helper()
	g := fixture(t)
	w := &testWorker{calls: make(chan modelCall, 4)}
	g.Worker, g.toolRequests = w, make(chan lookup)
	s := newSession(g, &wire{outgoing: make(chan string, 24), aiOut: make(chan aiPacket, 4)}, "auth")
	s.ready, s.ai = true, newAI(t.Context())
	t.Cleanup(s.closeAI)
	if _, err := g.DB.Exec("INSERT INTO users VALUES(?,?,'owner')", g.DB.Network, "boss!i@home"); err != nil {
		t.Fatal(err)
	}
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!b@local JOIN #room")
	feed(":Boss!i@home JOIN #room")
	for len(s.w.outgoing) > 0 {
		<-s.w.outgoing
	}
	return s, w, feed
}

func TestOwnerTagRequiresExactMaskAndAccount(t *testing.T) {
	s, w, feed := ownerSession(t)
	const message = ":Boss!i@home PRIVMSG #room :Lolo check the host"
	s.enabled["account-tag"] = true
	s.g.Config.OwnerAccount = "Operator"
	for _, prefix := range []string{"", "@account=* ", "@account=Boss ", "@+account=Operator ", "@account=Other ", "@account=Operator;batch=history ", "@account=Operator;time=invalid ", "@account=Operator;time=2000-01-01T00:00:00Z "} {
		feed(prefix + message)
	}
	if len(s.ai.active)+len(s.ai.queue)+len(s.whois) != 0 {
		t.Fatal("started unverified owner request")
	}
	feed("@account=Operator :Boss!other@home PRIVMSG #room :Lolo hello")
	guest := w.nextCall(t)
	if guest.q.OwnerBudget || guest.q.ToolAccess.Has(toolspec.HostBash.Name, "") || guest.q.ToolAccess.Has(toolspec.HostImage.Name, "") {
		t.Fatal("account alone gave host access")
	}
	s.finish(s.ai.active[guest.q.ID])
	feed("@account=operator " + message)
	call := w.nextCall(t)
	q := s.ai.active[call.q.ID]
	if !q.ownerVerified || !call.q.HostShell || !call.q.ToolAccess.Has(toolspec.HostImage.Name, "") {
		t.Fatal("verified owner lost host access")
	}
	feed(":Boss!i@home ACCOUNT *")
	if q.ctx.Err() == nil || len(s.ai.active) > 0 {
		t.Fatal("logout did not revoke in-flight work")
	}
	buffer := make(chan v1.ToolResult, 1)
	s.toolLookup(lookup{t.Context(), v1.ToolCall{RequestID: call.q.ID, Name: toolspec.HostImage.Name, Agent: "main", CallID: "late", Round: 1, Phase: "authorize"}, buffer})
	if result := <-buffer; result.Status != "request_unavailable" {
		t.Fatal(result)
	}
	s.g.Config.MentionWait = time.Second
	feed("@account=Operator " + message)
	if len(s.ai.queue) != 1 {
		t.Fatal("owner not queued")
	}
	feed("@account=Guest :Boss!i@home PRIVMSG #room :another line")
	if len(s.ai.queue) != 0 {
		t.Fatal("account change did not invalidate queued mention")
	}
}

func TestOwnerFollowupWaitsForProof(t *testing.T) {
	s, w, feed := ownerSession(t)
	s.g.Config.Bouncer = &Bouncer{}
	s.g.Config.MentionWait = time.Second
	s.enabled["account-tag"] = true
	feed("@account=Boss :Boss!i@home PRIVMSG #room :Lolo check the host")
	q := s.ai.queue[0]
	feed(":Boss!i@home PRIVMSG #room :only report disk space")
	q.collectUntil = s.whois["boss"].owner.messages[0].arrived.Add(time.Nanosecond)
	s.startQuestions()
	if len(s.ai.active) != 0 {
		t.Fatal("sent a partial instruction")
	}
	feed(":net 311 Lolo Boss i home * :User")
	feed(":net 330 Lolo Boss Boss :logged in")
	feed(":net 318 Lolo Boss :complete")
	q.collectUntil = time.Time{}
	s.startQuestions()
	if got := w.nextCall(t).q.Ask.Text; got != "Lolo check the host\nonly report disk space" {
		t.Fatal(got)
	}
}

func TestOwnerBouncerLookup(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		ok          bool
	}{
		{"verified", ":net 330 Lolo Boss Boss :logged in", true},
		{"wrong account", ":net 330 Lolo Boss Other :logged in", false},
		{"missing account", ":net 671 Lolo Boss :secure", false},
		{"untrusted sender", ":User!i@home 330 Lolo Boss Boss :logged in", false},
		{"other numeric", ":net 307 Lolo Boss :registered", false},
		{"rizon", ":net 307 Lolo Boss :registered", true},
		{"logout", ":Boss!i@home ACCOUNT *", false},
		{"left", ":Boss!i@home PART #room", false},
		{"changed mask", ":net 330 Lolo Boss Boss :logged in", false},
		{"timeout", ":net 330 Lolo Boss Boss :logged in", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, w, feed := ownerSession(t)
			s.g.Config.Bouncer = &Bouncer{}
			s.enabled["account-tag"] = true
			if tc.name == "rizon" {
				s.g.DB.Network = "irc.rizon.net"
				if _, err := s.g.DB.Exec("INSERT INTO networks VALUES(?); UPDATE users SET network='irc.rizon.net' WHERE role='owner'", s.g.DB.Network); err != nil {
					t.Fatal(err)
				}
			}
			feed(":Boss!i@home PRIVMSG #room :Lolo check the host")
			if len(s.ai.active) != 0 || len(s.w.outgoing) != 1 || <-s.w.outgoing != "WHOIS Boss" {
				t.Fatal("missing account check")
			}
			host := "home"
			if tc.name == "changed mask" {
				host = "other"
			}
			feed(":net 311 Lolo Boss i " + host + " * :User")
			if tc.name == "timeout" {
				s.expireWhois(time.Now().Add(time.Minute))
			}
			if tc.name == "logout" || tc.name == "left" {
				feed(":net 330 Lolo Boss Boss :logged in")
			}
			feed(tc.reply)
			if tc.name == "left" {
				feed(":Boss!i@home JOIN #room")
			}
			feed(":net 318 Lolo Boss :complete")
			if (len(s.ai.active) == 1) != tc.ok {
				t.Fatalf("started %d owner requests", len(s.ai.active))
			}
			if tc.ok {
				call := w.nextCall(t)
				if !call.q.HostShell || !call.q.OwnerBudget {
					t.Fatal("verified owner lost host tools")
				}
				s.finish(s.ai.active[call.q.ID])
				feed(":Boss!i@home PRIVMSG #room :Lolo check again")
				if len(s.ai.active) != 0 || len(s.whois) != 1 {
					t.Fatal("owner proof persisted across mentions")
				}
			}
		})
	}
}

func TestExternalAuthorizationCannotGrowWithRole(t *testing.T) {
	s, w, feed := ownerSession(t)
	feed(":Reader!i@host PRIVMSG #room :Lolo help")
	q := s.ai.active[w.nextCall(t).q.ID]
	if err := s.g.DB.SetRole(state.Actor{Mask: "boss!i@home"}, q.mask, "admin"); err != nil {
		t.Fatal(err)
	}
	if !s.grants(q).Has(toolspec.PublishPage.Name, "") {
		t.Fatal("missing new admin grant")
	}
	call := v1.ToolCall{RequestID: q.request.ID, Name: toolspec.PublishPage.Name, Agent: "main", CallID: "late", Round: 1, Phase: "authorize"}
	if r := s.externalCall(q, call); r.Status != "not_permitted" {
		t.Fatal(r)
	}
	if q.pasteAttempted || len(q.executions) > 0 {
		t.Fatal("denied operation changed request state")
	}
}
