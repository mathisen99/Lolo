package irc

import (
	"testing"
	"time"

	"github.com/lrstanley/girc"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/state"
)

func TestSameChannelOrderRunsDuringActiveAnswer(t *testing.T) {
	g := fixture(t)
	worker := &testWorker{calls: make(chan modelCall, 2)}
	g.Worker = worker
	g.toolRequests = make(chan lookup)
	s := newSession(g, &wire{outgoing: make(chan string, 10), aiOut: make(chan aiPacket, 4)}, "test")
	s.ai = newAI(t.Context())
	s.ready = true
	s.enabled["account-tag"] = true
	defer s.closeAI()
	feed := func(line string) {
		t.Helper()
		if err := s.handle(girc.ParseEvent(line)); err != nil {
			t.Fatal(err)
		}
	}
	feed(":Lolo!b@local JOIN #room")
	feed(":Reader!i@host PRIVMSG #room :Lolo research this")
	slow := worker.nextCall(t)
	feed("@msgid=order :Reader!i@host PRIVMSG #room :Lolo put 100 play dollars on BTC going up")
	order := worker.nextCall(t)
	feed("@msgid=third :Guest!u@host PRIVMSG #room :Lolo can you check this?")
	if len(s.ai.queue) != 1 {
		t.Fatalf("waiting requests = %d, want 1", len(s.ai.queue))
	}
	thirdID := s.ai.queue[0].request.ID
	checkActivity := func(messageID, requestID string, kinds ...string) state.TaskActivity {
		t.Helper()
		args := map[string]string{"view": "inspect", "scope": "channel", "reference": messageID, "query": "", "offset": ""}
		result := executeChoice(t, s, s.ai.active[slow.q.ID], toolspec.TaskActivity.Name, args)
		log, ok := result.Data.(state.TaskActivity)
		if !ok || log.ID != requestID || len(log.Events) != len(kinds) {
			t.Fatalf("activity for %s: %+v", messageID, result)
		}
		for i, kind := range kinds {
			if log.Events[i].Kind != kind {
				t.Fatalf("activity for %s: %+v", messageID, log.Events)
			}
		}
		return log
	}
	checkActivity("order", order.q.ID, "question", "generating")
	checkActivity("third", thirdID, "question", "queued")
	args := tradeFields(toolspec.TradingGame, map[string]string{"action": "bet", "asset": "BTC", "stake": "100", "side": "up"})
	result := executeChoice(t, s, s.ai.active[order.q.ID], toolspec.TradingGame.Name, args)
	if result.Status != "ok" {
		t.Fatalf("concurrent BTC paper order: %+v", result)
	}
	order.answer <- v1.Reply{Answer: "Order accepted."}
	s.completeAI(<-s.ai.events)
	s.tickAI(time.Now())
	select {
	case packet := <-s.w.aiOut:
		if packet.id != order.q.ID {
			t.Fatalf("wrong delivery: %+v", packet)
		}
		s.writtenAI(packet.id)
	default:
		t.Fatal("BTC order did not answer while research was running")
	}
	s.tickAI(time.Now())
	if next := worker.nextCall(t); next.q.ID != thirdID {
		t.Fatalf("started %s, want queued request %s", next.q.ID, thirdID)
	}
	log := checkActivity("order", order.q.ID, "question", "generating", "tool_start", "tool_result", "usage", "reply")
	if log.Tools[toolspec.TradingGame.Name] != 1 || log.Events[2].Operation != "bet" {
		t.Fatalf("missing paper order: %+v", log)
	}
	checkActivity("third", thirdID, "question", "queued", "generating")
}
