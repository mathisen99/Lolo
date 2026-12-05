package irc

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"lolo.local/irc-gateway/internal/hostops"
)

var hostOutputURL = regexp.MustCompile(`https?://[^\s<>()\[\]{}"',\x60]+`)
var botbinFilePath = regexp.MustCompile(`^([A-Za-z0-9]{12})(\.[a-z0-9]{1,11})?$`)
var pasteInfoClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Host output can contain arbitrary text. Only look up IDs on Botbin's fixed
// metadata endpoint, and only make confirmed links available to this answer.
func hostPasteLinks(ctx context.Context, client *http.Client, action, status string, out hostops.Output) []string {
	if (action != "shell" && action != "job") || status != "ok" || out.Withheld || !strings.Contains(out.Text, "botbin.net/") {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	checked := make(map[string]bool)
	var links []string
	for _, token := range hostOutputURL.FindAllString(out.Text, -1) {
		link := strings.TrimRight(token, ".,!?;")
		path, viewer := strings.CutPrefix(link, "https://botbin.net/paste/")
		if !viewer {
			var raw bool
			path, raw = strings.CutPrefix(link, "https://files.botbin.net/")
			if !raw {
				continue
			}
		}
		match := botbinFilePath.FindStringSubmatch(path)
		if match == nil || (viewer && match[2] != "") {
			continue
		}
		id := match[1]
		if _, seen := checked[id]; !seen && ctx.Err() == nil {
			checked[id] = botbinPasteExists(ctx, client, id)
		}
		if checked[id] {
			for _, url := range []string{link, "https://botbin.net/paste/" + id} {
				if !slices.Contains(links, url) {
					links = append(links, url)
				}
			}
		}
	}
	return links
}

func botbinPasteExists(ctx context.Context, client *http.Client, id string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://botbin.net/"+id+"/info", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Lolo/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var info struct {
		ID      string    `json:"short_id"`
		Expires time.Time `json:"expires_at"`
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&info) == nil &&
		info.ID == id && info.Expires.After(time.Now())
}
