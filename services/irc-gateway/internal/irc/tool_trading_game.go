package irc

import (
	"slices"
	"time"

	"lolo.local/contracts/toolspec"
)

func (s *session) paperTrade(j toolJob, args map[string]string) {
	if args["action"] == "scoreboard" {
		s.toolDone(j, s.g.tradingBoard(args))
		return
	}
	canEnroll := j.q.request.ToolAccess.Has(toolspec.TradingGame.Name, "join") && s.grants(j.q).Has(toolspec.TradingGame.Name, "join") && (j.q.models == nil || !j.q.models.plan.ReviewPrevious)
	r, err := s.g.marketService().Trade(j.ctx, j.q.key, j.q.mask, j.q.nick, j.q.request.ID, args, time.Now(), canEnroll)
	if err != nil {
		r = actionError(err)
	}
	if data, ok := r.Data.(map[string]any); ok {
		if data["new_player"] == true {
			j.q.newTrader = true
		}
		if notice, ok := data["risk_notice"].(string); r.Status == "ok" && ok && !slices.Contains(j.q.tradeRiskNotices, notice) {
			j.q.tradeRiskNotices = append(j.q.tradeRiskNotices, notice)
		}
	}
	s.marketToolDone(j, args["action"], r)
}
