package main

import (
	"context"
	"log/slog"
	"lolo.local/ai-worker/internal/features/botbin"
	"lolo.local/ai-worker/internal/features/browserbase"
	"lolo.local/ai-worker/internal/features/elevenlabs"

	"lolo.local/ai-worker/internal/features/games"
	"lolo.local/ai-worker/internal/features/youtube"
	"lolo.local/ai-worker/internal/openai"
	"lolo.local/ai-worker/internal/transport"
	"lolo.local/contracts/unixhttp"
	v1 "lolo.local/contracts/v1"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	key, token, model := os.Getenv("OPENAI_API_KEY"), os.Getenv("BOTBIN_TOKEN"), os.Getenv("OPENAI_MODEL")
	if key == "" || token == "" {
		slog.Error("Configure the OpenAI and Botbin worker credentials")
		os.Exit(1)
	}
	if model == "" {
		model = "gpt-6.2-sol"
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	uploads := botbin.New(token)
	paste := botbin.NewOnce(uploads)
	publisher := botbin.NewPages(token, os.Getenv("BOTBIN_PAGE_KEY"))
	generator := openai.New(key, model, os.Getenv("OPENAI_IMAGE_MODEL"), os.Getenv("LOLO_PYTHON_VENV"), browserbase.New(os.Getenv("BROWSERBASE_API_KEY")), paste, uploads, publisher, youtube.New(os.Getenv("YOUTUBE_API_KEY")))
	h := transport.Handler(generator, paste)
	h = transport.WithTradingBoard(h, publisher)
	h = transport.WithFeeds(h, generator.FeedClassifier())
	h = transport.WithNews(h, generator.NewsEmbedder())
	h = transport.WithGames(h, &games.Runner{
		Codex: os.Getenv("LOLO_GAME_CODEX"), Chrome: os.Getenv("LOLO_GAME_CHROME"), Node: os.Getenv("LOLO_GAME_NODE"),
		Publisher: publisher.Games(), Effects: elevenlabs.New(os.Getenv("ELEVENLABS_API_KEY")),
	})
	if err := unixhttp.Serve(ctx, v1.Socket(), h); err != nil {
		slog.Error("Worker stopped", "error", err)
		os.Exit(1)
	}
}
