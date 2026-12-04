package suno

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unicode"
)

type attemptsKey struct{}

type songAttempts struct {
	mu        sync.Mutex
	count     int
	first     Song
	canRevise bool
}

// WithSongRequest scopes uploads and the two possible submissions to one IRC request.
func WithSongRequest(ctx context.Context) context.Context {
	return context.WithValue(WithSourceUploads(ctx), attemptsKey{}, new(songAttempts))
}

// GenerationFailure tells the model whether it may submit an original revision.
type GenerationFailure struct {
	Status         string
	RetryAvailable bool
}

func (f *GenerationFailure) Error() string { return f.Status }

func normalizeBrief(text string) string {
	words := strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r)
	})
	return strings.ToLower(strings.Join(words, " "))
}

// Only audio-create consumes an attempt. A retried HTTP request for the same
// generation must keep its key, even if the worker has lost its local state.
func (a *songAttempts) requestKey(request string, s Song) (string, error) {
	if a.count == 0 {
		return request, nil
	}
	if !a.canRevise {
		return "", errors.New("suno_generation_already_attempted")
	}
	sameBrief := normalizeBrief(s.Lyrics) == normalizeBrief(a.first.Lyrics) && normalizeBrief(s.Style) == normalizeBrief(a.first.Style)
	if sameBrief || s.SourceURL != "" || s.Instrumental != a.first.Instrumental || s.MaxMode != a.first.MaxMode {
		return "", &GenerationFailure{Status: "suno_fresh_prompt_required", RetryAvailable: true}
	}
	return request + ":retry", nil
}

func generate(ctx context.Context, session caller, request string, s Song) ([]Track, error) {
	attempts, conversational := ctx.Value(attemptsKey{}).(*songAttempts)
	if !conversational {
		// Standalone soundtrack jobs submit once and have no conversational retry.
		attempts = new(songAttempts)
	}
	if !attempts.mu.TryLock() {
		return nil, errors.New("suno_generation_in_progress")
	}
	defer attempts.mu.Unlock()

	key, err := attempts.requestKey(request, s)
	if err != nil {
		return nil, err
	}
	args, err := creationArgs(ctx, session, key, s)
	if err != nil {
		return nil, err
	}
	if attempts.count == 0 {
		attempts.first = s
	}
	attempts.count++
	attempts.canRevise = false
	tracks, err := submit(ctx, session, args, s.Title)
	if err == nil {
		return tracks, nil
	}
	switch err.Error() {
	case "suno_all_takes_failed", "suno_content_rejected", "suno_copyright_rejected":
		attempts.canRevise = conversational && attempts.count == 1 && s.SourceURL == "" && ctx.Err() == nil
		return tracks, &GenerationFailure{Status: err.Error(), RetryAvailable: attempts.canRevise}
	}
	return tracks, err
}
