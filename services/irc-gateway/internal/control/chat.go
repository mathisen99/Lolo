package control

import (
	"github.com/lrstanley/girc"
	"lolo.local/irc-gateway/internal/addressing"
	"regexp"
	"strings"
	"unicode"
)

var credential = regexp.MustCompile(`(?i)\b(?:sk-(?:proj-)?[a-z0-9_-]{12,}|sk_[a-f0-9]{24,128}\b|AIza[a-z0-9_-]{35}|(?:bbt_|bb_live_)[a-z0-9_-]{10,}|gh[pousr]_[a-z0-9_]{12,}|bearer\s+\S+|(?:password|passphrase|api[_ -]?key|access[_ -]?token|secret)\s*[:=]\s*\S+|(?:nickserv|ns)\s+(?:identify|register)\b|mode\s+[#&]\S+\s+\+k\s+\S+)|^\s*(?:authenticate|pass|identify)\s+\S+|(?:^|\s)!verify\s+\S+`)

// A positional parameter following a JOIN target could be a channel key.
// Hide that parameter regardless of its spelling. If additional parameters
// follow, withhold the ambiguous message instead of dropping its qualifiers.
var joinParameter = regexp.MustCompile(`(?i)(\bjoin\s+(?:the\s+)?(?:channel\s+)?[#&][^\s]+\s+)(\S+)(.*)$`)

const withheldJoin = "[parameters withheld]"

func WithheldJoinParameters(text string) bool {
	return strings.HasSuffix(strings.TrimRight(text, "?.!"), withheldJoin)
}

var hostmask = regexp.MustCompile("[^\\s!@]+![^\\s!@]+@[^\\s!@]+")
var privateField = regexp.MustCompile(`(?i)\b(?:[a-z0-9_]+_)?(?:password|passphrase|secret|api_?key|token|page_key|private_key|client_secret|authorization)["']?\s*[:=]\s*\S+|-----BEGIN [A-Z ]*PRIVATE KEY-----|\bgithub_pat_[a-z0-9_]{20,}|\bverify\s+[a-z2-7]{26}\b`)

func (t *Trace) containsCredential(clean string) bool {
	for _, secret := range t.secrets {
		if secret != "" && strings.Contains(clean, secret) {
			return true
		}
	}
	return credential.MatchString(clean) || privateField.MatchString(clean)
}

// Check the complete reply before writing its first line, including credentials
// split by line wrapping or IRC styling. Never echo the rejected text in logs.
func (t *Trace) SensitiveReply(lines []string) bool {
	plain := make([]string, len(lines))
	for i, line := range lines {
		plain[i] = girc.StripRaw(line)
		if t.containsCredential(plain[i]) || hostmask.MatchString(plain[i]) {
			return true
		}
	}
	return t.containsCredential(strings.Join(plain, " ")) || t.containsCredential(strings.Join(plain, ""))
}

// HostLine accepts paths and preserves column separators in diagnostic output.
func (t *Trace) HostLine(raw string) (string, bool) {
	if strings.ContainsAny(raw, "\x00\r\n\x01\x1b") {
		return "", false
	}
	clean := strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, girc.StripRaw(raw))
	if t.containsCredential(strings.TrimSpace(clean)) {
		return "", false
	}
	return hostmask.ReplaceAllString(clean, "[identity]"), true
}

// ChatText is also used for topic and AI context, independently of trace state.
func (t *Trace) ChatText(raw string) string {
	if strings.ContainsAny(raw, "\x00\r\n\x01") {
		return ""
	}
	clean := strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, girc.StripRaw(raw)))
	if t.containsCredential(clean) || strings.HasPrefix(clean, "!") || strings.HasPrefix(clean, "/") {
		return ""
	}
	if m := joinParameter.FindStringSubmatchIndex(clean); m != nil {
		if strings.TrimSpace(clean[m[6]:m[7]]) != "" {
			// A discussion of a JOIN can still be understood from the visible
			// prefix. Withhold the entire ambiguous suffix, including qualifiers.
			if len(strings.Fields(clean[:m[0]])) < 2 {
				return ""
			}
			ending := clean[len(strings.TrimRight(clean, "?.!")):]
			clean = clean[:m[4]] + withheldJoin + ending
		} else {
			clean = clean[:m[4]] + "[redacted]"
		}
	}
	return hostmask.ReplaceAllString(clean, "[identity]")
}

// Keep exact identities local. The model can name their nick and the gateway can bind it to this request.
func (t *Trace) MentionText(raw, mapping string) (string, map[string]string) {
	clean := t.ChatText(raw)
	if clean == "" || !strings.Contains(clean, "[identity]") {
		return clean, nil
	}
	masks := map[string]string{}
	public := hostmask.ReplaceAllStringFunc(raw, func(value string) string {
		m, ok := addressing.Mask(value, mapping)
		if !ok {
			return "[identity]"
		}
		nick, _, _ := strings.Cut(m, "!")
		if old, seen := masks[nick]; seen && old != m {
			masks[nick] = ""
		} else {
			masks[nick] = m
		}
		return nick
	})
	return t.ChatText(public), masks
}
