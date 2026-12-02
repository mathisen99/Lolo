package openai

import (
	"lolo.local/ai-worker/internal/features/feeds"
	"lolo.local/ai-worker/internal/features/newsembed"
)

// Feed classification shares the provider transport but runs outside the conversational tool loop.
func (g *Generator) FeedClassifier() *feeds.Classifier { return feeds.NewClassifier(g.client) }

func (g *Generator) NewsEmbedder() newsembed.Client { return newsembed.Client{API: g.client} }
