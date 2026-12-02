package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"lolo.local/ai-worker/internal/features/publicweb"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

type Cue struct {
	Start float64 `json:"start_seconds"`
	End   float64 `json:"end_seconds,omitempty"`
	Text  string  `json:"text"`
}
type Result struct {
	Source   string `json:"source"`
	Language string `json:"language,omitempty"`
	Cues     []Cue  `json:"cues"`
	Next     string `json:"next_cursor,omitempty"`
}

var unavailable = errors.New("transcript_unavailable")
var tag = regexp.MustCompile("<[^>]+>")

func seconds(s string) (float64, bool) {
	p := strings.Split(strings.ReplaceAll(s, ",", "."), ":")
	if len(p) > 3 {
		return 0, false
	}
	n := 0.0
	for _, v := range p {
		if v == "" || strings.Trim(v, "0123456789.") != "" {
			return 0, false
		}
		x, e := strconv.ParseFloat(v, 64)
		if e != nil || x < 0 || x > 1e8 {
			return 0, false
		}
		n = n*60 + x
	}
	return n, true
}
func Parse(s string) []Cue {
	var out []Cue
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(s, "\ufeff"), "\r", ""), "\n")
	for i := 0; i < len(lines); i++ {
		fields := strings.Fields(lines[i])
		if len(fields) < 1 {
			continue
		}
		start, ok := seconds(strings.Trim(fields[0], "[]"))
		if !ok {
			continue
		}
		if len(fields) >= 3 && fields[1] == "-->" {
			end, ok := seconds(fields[2])
			if !ok || end < start {
				continue
			}
			var body []string
			for i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" {
				i++
				body = append(body, lines[i])
			}
			out = append(out, Cue{start, end, html.UnescapeString(tag.ReplaceAllString(strings.Join(body, " "), ""))})
		} else if len(fields) > 1 && strings.Contains(fields[0], ":") {
			out = append(out, Cue{start, 0, strings.Join(fields[1:], " ")})
		}
	}
	for i := 0; i+1 < len(out); i++ {
		if out[i].End == 0 && out[i+1].Start > out[i].Start {
			out[i].End = out[i+1].Start
		}
	}
	return out
}
func VideoID(raw string) string {
	u, e := publicweb.Parse(raw)
	if e != nil {
		return ""
	}
	id := u.Query().Get("v")
	switch strings.ToLower(u.Hostname()) {
	case "youtu.be":
		id = strings.Trim(u.Path, "/")
	case "www.youtube.com", "m.youtube.com", "youtube.com":
		if strings.HasPrefix(u.Path, "/shorts/") {
			id = strings.TrimPrefix(u.Path, "/shorts/")
		} else if u.Path != "/watch" {
			return ""
		}
	default:
		return ""
	}
	if len(id) != 11 || strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
		return ""
	}
	return id
}
func Read(ctx context.Context, source, language string, quoted bool) (Result, error) {
	result := Result{Source: source}
	if quoted {
		result.Source = "speaker-provided text"
		result.Cues = Parse(source)
	} else {
		u, e := publicweb.Parse(source)
		if e != nil {
			return result, e
		}
		switch strings.ToLower(u.Hostname()) {
		case "youtube.com", "www.youtube.com", "m.youtube.com", "youtu.be":
			id := VideoID(source)
			if id == "" {
				return result, unavailable
			}
			page, e := publicweb.FetchHTTPS(ctx, "https://www.youtube.com/watch?v="+id, 3<<20)
			if e != nil {
				return result, unavailable
			}
			_, tracks, ok := strings.Cut(string(page.Bytes), `"captionTracks":`)
			if !ok {
				return result, unavailable
			}
			var captions []struct{ BaseURL, LanguageCode string }
			if json.NewDecoder(strings.NewReader(tracks)).Decode(&captions) != nil || len(captions) == 0 {
				return result, unavailable
			}
			for _, t := range captions {
				if language != "" && !strings.EqualFold(language, t.LanguageCode) {
					continue
				}
				capURL, e := url.Parse(t.BaseURL)
				if e != nil || capURL.Hostname() != "www.youtube.com" || capURL.Path != "/api/timedtext" {
					continue
				}
				q := capURL.Query()
				q.Set("fmt", "vtt")
				capURL.RawQuery = q.Encode()
				f, e := publicweb.FetchHTTPS(ctx, capURL.String(), 2<<20)
				if e == nil {
					result.Cues = Parse(string(f.Bytes))
					result.Language = t.LanguageCode
				}
				if len(result.Cues) > 0 {
					break
				}
			}
		default:
			f, e := publicweb.Fetch(ctx, source, 2<<20)
			if e != nil {
				return result, e
			}
			result.Cues = Parse(string(f.Bytes))
		}
	}
	if len(result.Cues) == 0 {
		return result, unavailable
	}
	return result, nil
}
func Window(r Result, start, end, find, cursor string) (Result, error) {
	bad := errors.New("invalid_transcript_window")
	lo, hi := 0.0, 1e12
	var ok bool
	if start != "" {
		lo, ok = seconds(start)
		if !ok {
			return Result{}, bad
		}
	}
	if end != "" {
		hi, ok = seconds(end)
		if !ok || hi < lo {
			return Result{}, bad
		}
	}
	i := 0
	var e error
	if cursor != "" {
		i, e = strconv.Atoi(cursor)
		if e != nil || i < 0 || i > len(r.Cues) {
			return Result{}, bad
		}
	}
	cues := r.Cues
	r.Cues = []Cue{}
	size := 0
	for ; i < len(cues); i++ {
		c := cues[i]
		if max(c.End, c.Start) < lo || c.Start > hi || !strings.Contains(strings.ToLower(c.Text), strings.ToLower(find)) {
			continue
		}
		if size >= 4500 || len(r.Cues) >= 50 {
			r.Next = strconv.Itoa(i)
			break
		}
		x := []rune(c.Text)
		c.Text = string(x[:min(len(x), 4500)])
		size += len(c.Text)
		r.Cues = append(r.Cues, c)
	}
	return r, nil
}
