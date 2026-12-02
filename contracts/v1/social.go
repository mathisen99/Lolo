package v1

import (
	"regexp"
	"strings"
)

// SocialAccount is a public timeline selector. Saved watches use Pinned
// identities so a renamed or reassigned handle cannot change the author.
type SocialAccount struct {
	Platform, Account string
	Pinned            bool
}

var (
	xHandle     = regexp.MustCompile("^[a-z0-9_]{1,15}$")
	xID         = regexp.MustCompile("^[1-9][0-9]{0,19}$")
	domainLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
	plcDID      = regexp.MustCompile("^did:plc:[a-z2-7]{24}$")
)

func socialDomain(name string) bool {
	labels := strings.Split(name, ".")
	if len(name) > 253 || len(labels) < 2 || labels[len(labels)-1] == "" || labels[len(labels)-1][0] < 'a' {
		return false
	}
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func ParseSocialSource(raw string) (SocialAccount, bool) {
	platform, value, ok := strings.Cut(raw, ":")
	if !ok {
		return SocialAccount{}, false
	}
	value = strings.ToLower(strings.TrimPrefix(value, "@"))
	a := SocialAccount{Platform: platform, Account: value}
	switch platform {
	case "x":
		a.Pinned = strings.HasPrefix(value, "id:")
		if a.Pinned {
			return a, xID.MatchString(strings.TrimPrefix(value, "id:"))
		}
		return a, xHandle.MatchString(value)
	case "bluesky":
		a.Pinned = strings.HasPrefix(value, "did:")
		if a.Pinned {
			return a, plcDID.MatchString(value) || strings.HasPrefix(value, "did:web:") && socialDomain(strings.TrimPrefix(value, "did:web:"))
		}
		return a, socialDomain(value)
	}
	return SocialAccount{}, false
}

func (a SocialAccount) Source() string { return a.Platform + ":" + a.Account }

// FeedFailure exposes only bounded, public classifications across processes.
func FeedFailure(code string) string {
	switch code {
	case "invalid_feed", "social_account_unavailable", "x_api_not_configured", "social_rate_limited", "x_api_access_denied":
		return code
	default:
		return "feed_unavailable"
	}
}
