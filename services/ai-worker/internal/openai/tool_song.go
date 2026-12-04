package openai

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"lolo.local/ai-worker/internal/features/attachment"
	"lolo.local/ai-worker/internal/features/suno"
	"lolo.local/contracts/toolspec"
	v1 "lolo.local/contracts/v1"
)

type hostSongSourcesKey struct{}

func rememberHostSongSources(ctx context.Context, result v1.ToolResult) {
	sources, _ := ctx.Value(hostSongSourcesKey{}).(map[string]bool)
	data, _ := result.Data.(map[string]any)
	output, _ := data["output"].(string)
	withheld, _ := data["output_withheld"].(bool)
	if sources == nil || result.Status != "ok" || withheld {
		return
	}
	for _, line := range strings.Split(output, "\n") {
		if line == "[stderr]" {
			break
		}
		link := strings.TrimSpace(line)
		if v1.BotbinMusicFileURL(link) {
			sources[link] = true
		}
	}
}

func (g *Generator) createSong(ctx context.Context, q v1.Request, args map[string]*string, authorize func(string, string) error) (outcome, error) {
	vocals := *args["vocals"]
	s := suno.Song{
		Title: *args["title"], Style: *args["style"], Lyrics: *args["lyrics"],
		Instrumental: vocals == "instrumental", SourceURL: *args["source_url"],
		Description: *args["description"], Exclude: *args["exclude"], VocalGender: *args["vocal_gender"],
		MaxMode: *args["max_mode"] == "yes",
	}
	if s.SourceURL != "" {
		shared := slices.Contains(attachment.Links(q.Ask.Text), s.SourceURL)
		for _, line := range q.History {
			if q.Ask.Person != "" && line.Person == q.Ask.Person && slices.Contains(attachment.Links(line.Text), s.SourceURL) {
				shared = true
				break
			}
		}
		if v1.SongURL(s.SourceURL) {
			shared = attachment.Shared(q, s.SourceURL)
		}
		if q.HostShell && q.ToolAccess != nil && q.ToolAccess.Has(toolspec.HostBash.Name, "") {
			sources, _ := ctx.Value(hostSongSourcesKey{}).(map[string]bool)
			shared = shared || sources[s.SourceURL]
		}
		if !shared || g.run != nil && g.run.depth > 0 && !g.run.attachments[s.SourceURL] {
			return outcome{}, errors.New("song_source_not_shared")
		}
	}
	if raw := *args["seconds"]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n == 0 {
			return outcome{}, errors.New("invalid_song_duration")
		}
		s.Seconds = n
	}
	controls, err := songControls(args)
	if err != nil {
		return outcome{}, err
	}
	s.Controls = controls
	if !s.Valid() || s.SourceURL != "" && vocals != "" ||
		s.SourceURL == "" && vocals != "instrumental" && vocals != "sung" ||
		*args["max_mode"] != "" && !s.MaxMode {
		return outcome{}, errors.New("invalid_song_request")
	}
	if err := authorize("", s.Title); err != nil {
		return outcome{}, err
	}
	tracks, err := suno.Create(ctx, q.ID, s)
	if failure, ok := err.(*suno.GenerationFailure); ok {
		return outcome{result: v1.ToolResult{Data: map[string]any{"retry_available": failure.RetryAvailable, "takes": tracks}}}, err
	}
	if err != nil {
		return outcome{}, err
	}

	var links, failed []string
	for i := range tracks {
		take := &tracks[i]
		if take.Status == "complete" {
			hosted, err := suno.DownloadAndUpload(ctx, take.URL)
			if err != nil {
				failed = append(failed, fmt.Sprintf("%s: %v", take.URL, err))
			} else {
				take.URL = hosted
			}
		}
		if take.URL != "" {
			links = append(links, take.URL)
		}
	}

	out := outcome{result: v1.ToolResult{Status: "ok", Count: len(tracks), Data: tracks}, detail: strings.Join(links, " ")}
	if len(failed) > 0 {
		out.detail += " | failures: " + strings.Join(failed, "; ")
	}

	return out, nil
}

func songControls(args map[string]*string) (map[string]any, error) {
	controls := map[string]any{}
	for _, field := range []string{"weirdness", "style_influence"} {
		if raw := *args[field]; raw != "" {
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(value) || value < 0 || value > 100 {
				return nil, errors.New("invalid_song_controls")
			}
			controls[field] = value / 100
		}
	}
	if raw := *args["variety"]; raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || value > 4 {
			return nil, errors.New("invalid_song_controls")
		}
		controls["variety"] = value
	}
	return controls, nil
}
