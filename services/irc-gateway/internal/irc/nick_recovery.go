package irc

import "time"

const (
	firstNickRetry    = 15 * time.Second
	nickRetryInterval = time.Minute
	nickRetryCooldown = 10 * time.Second
)

// Registration and self-NICK events are authoritative about our current nick.
// A rejected or unanswered NICK leaves the existing session and timer intact.
func (s *session) scheduleNickRecovery() {
	if s.fold(s.nick) == s.fold(s.g.Config.Nick) {
		if s.nickRetry != nil {
			s.g.log(s.id, "INFO", "irc.nick_recovered", "Recovered nickname "+s.nick)
		}
		s.nickRetry = nil
		s.lastNickTry = time.Time{}
		return
	}
	if s.nickRetry == nil {
		s.g.log(s.id, "INFO", "irc.nick_wait", "Using "+s.nick+" while waiting for "+s.g.Config.Nick)
		s.nickRetry = time.After(firstNickRetry)
	}
}

func (s *session) tryPreferredNick(now time.Time) {
	if s.nickRetry == nil {
		return
	}
	// A visible QUIT or rename can bring the next attempt forward. Bound
	// these early attempts even if the nick keeps changing hands.
	if remaining := s.lastNickTry.Add(nickRetryCooldown).Sub(now); remaining > 0 {
		s.nickRetry = time.After(remaining)
		return
	}
	s.w.send("NICK " + s.g.Config.Nick)
	s.lastNickTry = now
	s.nickRetry = time.After(nickRetryInterval)
}
