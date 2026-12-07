package irc

import (
	"slices"
	"time"

	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"lolo.local/irc-gateway/internal/trading"
)

func (s *session) paperTrade(j toolJob, args map[string]string) {
	if args["action"] == "scoreboard" {
		s.toolDone(j, s.g.tradingBoard(args))
		return
	}
	if j.target.mask != "" {
		if live, ok := s.resolve(j.target.nick); ok && live == j.target.mask {
			s.tradeWhois(j, args)
		} else {
			s.tradeForPlayer(j, args, "", true)
		}
		return
	}
	if !j.q.tradeIdentityKnown {
		s.tradeWhois(j, args)
		return
	}
	s.tradeForPlayer(j, args, j.q.tradeAccount, false)
}

func (s *session) tradeForPlayer(j toolJob, args map[string]string, account string, offlineTarget bool) {
	if !s.current(j.q) || j.ctx.Err() != nil || j.q.ctx.Err() != nil || !s.grants(j.q).Has(toolspec.TradingGame.Name, args["action"]) {
		s.toolDone(j, v1.ToolResult{Status: "not_permitted"})
		return
	}
	canEnroll := j.q.request.ToolAccess.Has(toolspec.TradingGame.Name, "join") && s.grants(j.q).Has(toolspec.TradingGame.Name, "join") && (j.q.models == nil || !j.q.models.plan.ReviewPrevious)
	subject := j.subject()
	player := trading.Player{Mask: subject.mask, Nick: subject.nick, Account: account, OfflineTarget: offlineTarget}
	r, err := s.g.marketService().Trade(j.ctx, j.q.key, player, j.q.request.ID, args, time.Now(), canEnroll)
	if err != nil {
		r = actionError(err)
	}
	if data, ok := r.Data.(map[string]any); ok {
		if j.target.mask != "" {
			data["player"] = subject.nick
		}
		if data["new_player"] == true {
			if j.target.mask == "" {
				j.q.newTrader = true
			} else if !slices.Contains(j.q.newTraderNicks, subject.nick) {
				j.q.newTraderNicks = append(j.q.newTraderNicks, subject.nick)
			}
		}
		if notice, ok := data["risk_notice"].(string); r.Status == "ok" && ok && !slices.Contains(j.q.tradeRiskNotices, notice) {
			j.q.tradeRiskNotices = append(j.q.tradeRiskNotices, notice)
		}
	}
	s.marketToolDone(j, args["action"], r)
}
