package openai

import (
	"encoding/json"
	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/citations"
	"lolo.local/ai-worker/internal/features/publicweb"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
	"slices"
	"strings"
)

// Merge only after a batch has joined. Every parallel call reads the same request snapshot.
func recordToolContext(q *v1.Request, name string, r outcome, sources citations.Set) {
	links := slices.Clone(r.result.ResourceURLs)
	if name == toolspec.ReadFeed.Name && r.result.Status == "ok" {
		// Earlier gateways carry article URLs only inside the feed result.
		if len(links) == 0 {
			var feed struct{ Items []v1.FeedItem }
			data, err := json.Marshal(r.result.Data)
			if err == nil && json.Unmarshal(data, &feed) == nil {
				for _, item := range feed.Items[:min(len(feed.Items), v1.FeedLimit)] {
					links = append(links, item.URL)
				}
			}
		}
	}
	if name == toolspec.ReadFeed.Name || name == toolspec.NewsArchive.Name {
		links = slices.DeleteFunc(links, func(link string) bool { _, err := publicweb.Parse(link); return err != nil })
	}
	for _, link := range citations.URLs(r.result) {
		sources[link] = true
		links = append(links, link)
	}
	if r.result.Status == "ok" {
		if name == toolspec.History.Name {
			lines := v1.HistoryLines(r.result)
			if !q.ChannelContext {
				// Older gateways can cut the final word of an excerpt, including a URL.
				for i, line := range lines {
					if strings.HasSuffix(line.Text, "…") {
						pos := strings.LastIndexAny(line.Text, " \t")
						lines[i].Text = line.Text[:max(0, pos)]
					}
				}
			}
			q.History = v1.MergeLines(q.History, lines)
		}
		if spec, _ := toolspec.Find(name); spec.Mutation {
			detail, _, _ := strings.Cut(r.detail, " | failures:")
			links = append(links, attachment.Links(detail)...)
		}
	}
	for _, link := range links {
		if !slices.Contains(q.ResourceURLs, link) {
			q.ResourceURLs = append(q.ResourceURLs, link)
		}
	}
}
