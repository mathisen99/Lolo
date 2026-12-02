package suno

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	v1 "lolo.local/contracts/v1"
)

const (
	defaultFlagship = "v6"
	midiModel       = "v6-wild" // Suno requires this model for a MIDI score.
)

type modelAccess struct {
	Allowed []string `json:"allowed_models"`
}

func newestFlagship(allowed []string) string {
	var best string
	var major, minor int
	for _, name := range allowed {
		number, ok := strings.CutPrefix(name, "v")
		if !ok {
			continue
		}
		series, revision, hasRevision := strings.Cut(number, ".")
		nextMajor, err := strconv.Atoi(series)
		if err != nil || nextMajor <= 0 || strconv.Itoa(nextMajor) != series {
			continue
		}
		var nextMinor int
		if hasRevision {
			nextMinor, err = strconv.Atoi(revision)
			if err != nil || nextMinor < 0 || strconv.Itoa(nextMinor) != revision {
				continue
			}
		}
		if nextMajor > major || nextMajor == major && nextMinor > minor {
			best, major, minor = name, nextMajor, nextMinor
		}
	}
	if best == "" {
		return defaultFlagship
	}
	return best
}

func creationArgs(ctx context.Context, session caller, request string, song Song) (map[string]any, error) {
	args := map[string]any{"idempotency_key": "lolo:" + request}
	if song.Title != "" {
		args["title"] = song.Title
	}
	if len(song.Controls) != 0 {
		args["controls"] = song.Controls
	}
	if song.SourceURL == "" {
		args["style"] = song.Style
		args["instrumental"] = song.Instrumental
		if song.Lyrics != "" {
			args["lyrics"] = song.Lyrics
		}
		if song.Seconds != 0 {
			args["duration"] = song.Seconds
		}
		if song.Exclude != "" {
			args["negative_style"] = song.Exclude
		}
		if song.VocalGender != "" {
			args["vocal_gender"] = song.VocalGender
		}
		if song.MaxMode {
			args["max_mode"] = true
		}
	} else {
		args["description"] = song.Description
		if v1.SongURL(song.SourceURL) {
			id := strings.TrimPrefix(song.SourceURL, "https://suno.com/song/")
			args["reference_audio_ids"] = []string{id}
		} else {
			source, err := prepareSource(ctx, session, song.SourceURL)
			if err != nil {
				return nil, err
			}
			if source.midi {
				args["model"] = midiModel
				args["midi_upload_id"] = source.id
				return args, nil
			}
			if !v1.SongURL("https://suno.com/song/" + source.id) {
				return nil, errors.New("suno_invalid_audio_upload")
			}
			args["reference_audio_ids"] = []string{source.id}
		}
	}
	lookup, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	access, _ := invoke(lookup, session, "account-usage", nil, func(a modelAccess) bool { return len(a.Allowed) > 0 })
	args["model"] = newestFlagship(access.Allowed)
	return args, nil
}
