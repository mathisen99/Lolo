package irc

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/control"
	"lolo.local/irc-gateway/internal/state"
)

func TestPublicLimitsInOriginatingChannel(t *testing.T) {
	s, w, feed := ownerSession(t)
	s.g.Config.PublicRequestsDaily = 5
	s.enabled["account-tag"] = true
	feed(":Lolo!b@local JOIN #other")
	for _, ch := range []string{"#room", "#other"} {
		feed(":Viewer!v@local JOIN " + ch)
	}
	for i := range 5 {
		feed(fmt.Sprintf("@msgid=test%d :Reader%d!i%d@shared PRIVMSG #room :Lolo hello", i, i, i))
	}
	if len(s.ai.active) != 2 || len(s.ai.queue) != 2 {
		t.Fatal("host filled waiting list")
	}
	feed("@msgid=fifth :New!u@new PRIVMSG #other :Lolo hi")
	feed("@msgid=sixth :Last!u@other PRIVMSG #room :Lolo hello")
	if len(s.ai.queue) != 3 {
		t.Fatal("daily cap")
	}
	feed("@account=Boss :Boss!i@home PRIVMSG #room :Lolo check status")
	if len(s.ai.queue) != 4 || !s.ai.queue[3].ownerVerified {
		t.Fatal("owner blocked by public limit")
	}
	var count int
	if err := s.g.DB.QueryRow("SELECT count(*) FROM billing_requests").Scan(&count); err != nil || count != 6 {
		t.Fatal(count, err)
	}
	lookupActivity := func(room, ref string) v1.ToolResult {
		return modelChoice(t, s, room, "viewer!v@local", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "channel", "reference": ref, "query": "", "offset": ""})
	}
	for ref, want := range map[string]string{"test4": "host_queue_limit", "sixth": "daily_request_limit"} {
		res := lookupActivity("#room", ref)
		log, ok := res.Data.(state.TaskActivity)
		if !ok || len(log.Events) != 2 || log.Events[1].Status != want || log.ProviderCalls != 0 {
			t.Fatal(ref, res)
		}
		if lookupActivity("#other", ref).Status != "task_not_found" {
			t.Fatal("other channel saw activity")
		}
	}
	call := w.nextCall(t)
	for i := range 3 {
		id := fmt.Sprint(i)
		if status, err := s.g.DB.ReserveSong("a!b@shared", id, time.Now()); err != nil || status != "ok" {
			t.Fatal(status, err)
		}
		if status, err := s.g.DB.ReserveImage("a!b@shared", id, "img", time.Now()); err != nil || status != "ok" {
			t.Fatal(status, err)
		}
	}
	for _, tc := range []struct{ name, op, want string }{
		{toolspec.Song.Name, "", "song_limit_3_per_12h"}, {toolspec.Image.Name, "create", "image_limit_3_per_12h"},
	} {
		reply := make(chan v1.ToolResult, 1)
		s.toolLookup(lookup{t.Context(), v1.ToolCall{RequestID: call.q.ID, Name: tc.name, Operation: tc.op, CallID: tc.name, Phase: "authorize", Round: 1}, reply})
		if got := <-reply; got.Status != tc.want {
			t.Fatal(got)
		}
		log := lookupActivity("#room", call.q.ID).Data.(state.TaskActivity)
		event := log.Events[len(log.Events)-1]
		if event.Status != tc.want || event.Tool != tc.name || log.ToolStarts != 0 {
			t.Fatal(log)
		}
	}
}

func TestSensitiveReplyNeverStartsDelivery(t *testing.T) {
	s, w, feed := ownerSession(t)
	s.g.Trace = control.New("fixture-private-value")
	feed(":Viewer!v@local JOIN #room")
	for i, answer := range []string{"Safe first line\nfixture-private-value", "BOTBIN_TOKEN=fake-credential", "person!id@cloak.example", "-----BEGIN OPENSSH PRIVATE KEY-----"} {
		id := fmt.Sprintf("private%d", i)
		feed("@msgid=" + id + " :Reader!u@host PRIVMSG #room :Lolo status")
		call := w.nextCall(t)
		call.answer <- v1.Reply{Answer: answer}
		s.completeAI(<-s.ai.events)
		s.tickAI(time.Now())
		if len(s.w.aiOut) > 0 || len(s.ai.active) > 0 {
			t.Fatal("sensitive answer reached IRC")
		}
		res := modelChoice(t, s, "#room", "viewer!v@local", toolspec.TaskActivity.Name, map[string]string{"view": "inspect", "scope": "channel", "reference": id, "query": "", "offset": ""})
		raw, _ := json.Marshal(res)
		if !strings.Contains(string(raw), "sensitive_reply") || strings.Contains(string(raw), "fixture-private") || strings.Contains(string(raw), "fake-credential") {
			t.Fatal("incorrect public failure receipt")
		}
	}
}
