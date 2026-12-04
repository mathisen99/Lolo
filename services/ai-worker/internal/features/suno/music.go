package suno

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
	"lolo.local/ai-worker/internal/release"
	v1 "lolo.local/contracts/v1"
)

type Song struct {
	Title, Style, Lyrics string
	Instrumental         bool
	Seconds              int
	SourceURL            string
	Description          string
	Exclude, VocalGender string
	MaxMode              bool
	Controls             map[string]any
}

func (s Song) Valid() bool {
	if utf8.RuneCountInString(s.Title) > 256 {
		return false
	}
	if s.SourceURL != "" {
		return strings.TrimSpace(s.Description) != "" && utf8.RuneCountInString(s.Description) <= 3000 &&
			s.Style == "" && s.Lyrics == "" && s.Seconds == 0 && !s.Instrumental &&
			s.Exclude == "" && s.VocalGender == "" && !s.MaxMode
	}
	validLength := s.Seconds == 0 || (s.Seconds >= 15 && s.Seconds <= 360)
	hasLyrics := strings.TrimSpace(s.Lyrics) != ""
	validGender := s.VocalGender == "" || !s.Instrumental && (s.VocalGender == "male" || s.VocalGender == "female")
	return validLength && validGender && s.Description == "" && hasLyrics != s.Instrumental &&
		strings.TrimSpace(s.Style) != "" && utf8.RuneCountInString(s.Style) <= 1000 &&
		utf8.RuneCountInString(s.Exclude) <= 1000 && utf8.RuneCountInString(s.Lyrics) <= 5000
}

type Track struct {
	Status string `json:"status"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
}

type clip struct {
	ID     string   `json:"id"`
	IDs    []string `json:"clip_ids"`
	Status string   `json:"status"`
	Title  string   `json:"title"`
	Clips  []clip   `json:"clips"`
}

var providerCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,50}$`)

const takeCompletionTimeout = 3 * time.Minute

type caller interface {
	CallTool(context.Context, *mcp.CallToolParams) (*mcp.CallToolResult, error)
}

func invoke[T any](ctx context.Context, session caller, name string, args map[string]any, valid func(T) bool) (T, error) {
	var item T
	if args == nil {
		args = map[string]any{}
	}
	r, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || r == nil {
		return item, errors.New("suno_connection_interrupted")
	}
	read := func(data []byte) (bool, error) {
		var responseError struct {
			Code  string `json:"code"`
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &responseError) != nil {
			return false, nil
		}
		var candidate T
		accepted := !r.IsError && json.Unmarshal(data, &candidate) == nil && valid(candidate)
		if accepted {
			item = candidate
			return true, nil
		}
		if name == "audio-create" {
			code := responseError.Code
			if code == "" {
				code = responseError.Error
			}
			switch strings.ToLower(code) {
			case "copyright_rejected", "copyright_violation", "copyright_infringement":
				return true, errors.New("suno_copyright_rejected")
			case "content_rejected", "content_moderated", "content_policy_violation", "moderation_blocked":
				return true, errors.New("suno_content_rejected")
			}
		}
		if providerCode.MatchString(responseError.Code) {
			return true, errors.New("suno_" + responseError.Code)
		}
		if responseError.Error != "" {
			return true, errors.New("suno_request_rejected")
		}
		return false, nil
	}
	data, _ := json.Marshal(r.StructuredContent)
	if found, err := read(data); found {
		return item, err
	}
	for _, block := range r.Content {
		if text, ok := block.(*mcp.TextContent); ok {
			if found, err := read([]byte(text.Text)); found {
				return item, err
			}
		}
	}
	if r.IsError {
		return item, errors.New("suno_request_rejected")
	}
	return item, errors.New("suno_invalid_response")
}

func call(ctx context.Context, session caller, name string, args map[string]any) (clip, error) {
	return invoke(ctx, session, name, args, func(c clip) bool {
		return c.ID != "" || len(c.IDs) > 0 || len(c.Clips) > 0
	})
}

func Create(ctx context.Context, request string, s Song) ([]Track, error) {
	if request == "" || !s.Valid() {
		return nil, errors.New("invalid_song_request")
	}
	token, err := accessToken(ctx)
	if err != nil {
		return nil, err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "Lolo", Version: release.Version}, &mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}})
	httpClient := &http.Client{
		Timeout:       takeCompletionTimeout,
		Transport:     &oauth2.Transport{Source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	transport := &mcp.StreamableClientTransport{Endpoint: Endpoint, HTTPClient: httpClient, MaxRetries: -1, DisableStandaloneSSE: true}
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, errors.New("suno_connection_failed")
	}
	defer session.Close()
	return generate(ctx, session, request, s)
}

func submit(ctx context.Context, session caller, args map[string]any, title string) ([]Track, error) {
	create, cancelCreate := context.WithTimeout(ctx, 75*time.Second)
	submitted, err := call(create, session, "audio-create", args)
	cancelCreate()
	if err != nil {
		return nil, err
	}
	ids := submitted.IDs
	if len(ids) == 0 {
		ids = []string{submitted.ID}
	}
	if len(ids) > 4 {
		return nil, errors.New("suno_invalid_creation_receipt")
	}
	tracks := make([]Track, len(ids))
	for i, id := range ids {
		link := "https://suno.com/song/" + id
		if !v1.SongURL(link) {
			return nil, errors.New("suno_invalid_creation_receipt")
		}
		tracks[i] = Track{Title: title, Status: "submitted", URL: link}
	}
	// Retain the Suno links if the wait expires before the MP3s are ready.
	wait, cancel := context.WithTimeout(ctx, takeCompletionTimeout)
	defer cancel()
	for {
		result, err := call(wait, session, "audio-wait", map[string]any{"ids": ids, "until": "complete"})
		if err != nil {
			return tracks, nil
		}
		for _, c := range append(result.Clips, result) {
			i := slices.Index(ids, c.ID)
			if i < 0 || tracks[i].Status == "complete" || tracks[i].Status == "failed" {
				continue
			}
			switch c.Status {
			case "streaming", "complete":
				tracks[i].Status = c.Status
				if c.Title != "" {
					tracks[i].Title = c.Title
				}
			case "error", "failed":
				tracks[i] = Track{Title: c.Title, Status: "failed"}
			}
		}
		if !slices.ContainsFunc(tracks, func(t Track) bool { return t.Status == "submitted" || t.Status == "streaming" }) {
			if !slices.ContainsFunc(tracks, func(t Track) bool { return t.Status == "complete" }) {
				return tracks, errors.New("suno_all_takes_failed")
			}
			return tracks, nil
		}
		select {
		case <-wait.Done():
			return tracks, nil
		case <-time.After(2 * time.Second):
		}
	}
}
