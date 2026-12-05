package v1

import (
	"lolo.local/contracts/modelpolicy"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Allow time for image jobs, including generation, upload and IRC delivery.
const RequestTimeout = modelpolicy.DefaultSeconds * time.Second

// Transport safety ceiling for an explicitly extended owner question.
const OwnerRequestTimeout = modelpolicy.OwnerMaxSeconds * time.Second

func ImageURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host == "files.botbin.net" && u.User == nil && len(u.Path) > 1 && len(s) <= 230 && !strings.ContainsAny(s, " \r\n\t")
}

func PageURL(s string) bool { return botbinIDURL(s, "https://botbin.net/site/") }

func PasteViewerURL(s string) bool { return botbinIDURL(s, "https://botbin.net/paste/") }

func botbinIDURL(s, prefix string) bool {
	id, ok := strings.CutPrefix(s, prefix)
	if !ok || len(id) != 12 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

var sunoListeningPage = regexp.MustCompile(`^https://suno\.com/song/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var botbinMusicFile = regexp.MustCompile(`^https://files\.botbin\.net/[A-Za-z0-9]{12}\.(?i:mid|midi|mp3|wav)$`)

func SongURL(link string) bool { return sunoListeningPage.MatchString(link) }

func BotbinMusicFileURL(link string) bool { return botbinMusicFile.MatchString(link) }
