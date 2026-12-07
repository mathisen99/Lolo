package irc

import (
	v1 "lolo.local/contracts/v1"
	"strconv"
	"time"
)

func (s *session) pageStatus(j toolJob, a map[string]string) v1.ToolResult {
	id := int64(0)
	if a["id"] != "" {
		var e error
		id, e = strconv.ParseInt(a["id"], 10, 64)
		if e != nil || id <= 0 {
			return v1.ToolResult{Status: "invalid_id"}
		}
	}
	rows, e := s.g.DB.QueryContext(j.ctx, `SELECT p.id,p.nick,p.brief,CASE WHEN p.status IN ('pending','approved') AND p.expires<=? THEN 'expired' ELSE p.status END,coalesce(r.url,(SELECT url FROM revision_receipts WHERE build=p.build),''),EXISTS(SELECT 1 FROM delivered_answers WHERE request=p.build) FROM page_requests p LEFT JOIN page_receipts r ON r.network=p.network AND r.room=p.room AND r.build=p.build WHERE p.network=? AND p.room=? AND (?=0 OR p.id=?) AND ((?='own' AND p.requester=?) OR (?='pending' AND p.status='pending' AND p.expires>?)) ORDER BY p.id DESC LIMIT 30`, time.Now().UnixMilli(), s.g.DB.Network, j.q.key, id, id, a["action"], j.subject().mask, a["action"], time.Now().UnixMilli())
	if e != nil {
		return actionError(e)
	}
	defer rows.Close()
	list := []map[string]any{}
	for rows.Next() {
		var id int64
		var nick, brief, status, url string
		var sent bool
		if e = rows.Scan(&id, &nick, &brief, &status, &url, &sent); e != nil {
			return actionError(e)
		}
		if v1.PageURL(url) {
			j.q.knownLinks = append(j.q.knownLinks, url)
		}
		list = append(list, map[string]any{"id": id, "requester": nick, "brief": brief, "status": status, "viewer_url": url, "reply_written": sent})
	}
	if e = rows.Err(); e != nil {
		return actionError(e)
	}
	return v1.ToolResult{Status: "ok", Count: len(list), Data: list}
}
