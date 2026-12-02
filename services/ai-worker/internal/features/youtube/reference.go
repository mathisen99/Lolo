package youtube

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,160}$`)
var commentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)?$`)
var videoPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
var channelPattern = regexp.MustCompile(`^UC[A-Za-z0-9_-]{22}$`)

func reference(kind, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if !validText(raw, 2048) {
		return "", errArgs
	}
	if strings.HasPrefix(raw, "www.youtube.com/") || strings.HasPrefix(raw, "youtube.com/") || strings.HasPrefix(raw, "youtu.be/") || strings.HasPrefix(raw, "m.youtube.com/") {
		raw = "https://" + raw
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" {
			return "", errArgs
		}
		path := strings.Split(strings.Trim(u.Path, "/"), "/")
		host := strings.ToLower(u.Hostname())
		switch host {
		case "youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com", "youtu.be":
		default:
			return "", errArgs
		}
		switch kind {
		case "video":
			switch {
			case host == "youtu.be" && len(path) == 1:
				raw = path[0]
			case path[0] == "watch":
				raw = u.Query().Get("v")
			case len(path) == 2 && (path[0] == "shorts" || path[0] == "live" || path[0] == "embed"):
				raw = path[1]
			default:
				return "", errArgs
			}
		case "channel":
			switch {
			case path[0] == "channel" && len(path) >= 2:
				raw = path[1]
			case strings.HasPrefix(path[0], "@"):
				raw = path[0]
			default:
				return "", errArgs
			}
		case "playlist":
			raw = u.Query().Get("list")
		case "comment":
			raw = u.Query().Get("lc")
		default:
			return "", errArgs
		}
	}
	switch kind {
	case "channel":
		if channelPattern.MatchString(raw) || (strings.HasPrefix(raw, "@") && len(raw) > 1 && validText(raw, 160) && !strings.ContainsAny(raw[1:], "/@?#&\\") && strings.IndexFunc(raw, unicode.IsSpace) < 0) {
			return raw, nil
		}
	case "video":
		if videoPattern.MatchString(raw) {
			return raw, nil
		}
	case "comment":
		if len(raw) <= 160 && commentPattern.MatchString(raw) {
			return raw, nil
		}
	case "playlist":
		if idPattern.MatchString(raw) {
			return raw, nil
		}
	}
	return "", errArgs
}
