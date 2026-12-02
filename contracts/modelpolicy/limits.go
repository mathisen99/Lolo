package modelpolicy

const (
	DefaultSeconds  = 360
	OwnerMaxSeconds = 1200
	DefaultOutput   = 16384
	OwnerMaxOutput  = 65536
	DefaultTools    = 24
	DefaultRounds   = 12
	MaxTools        = 96
	MaxRounds       = 24
)

func OrdinaryLimits() Limits {
	return Limits{Children: 2, Depth: 1, Seconds: DefaultSeconds, Output: DefaultOutput, Tools: DefaultTools, Rounds: DefaultRounds}
}
func requested(value, initial, ceiling int) int {
	if value <= 0 {
		return initial
	}
	return min(value, ceiling)
}

// The same per-question limits travel to the scheduler and the private tool gateway.
func QuestionLimits(owner bool, r Limits) Limits {
	l := OrdinaryLimits()
	if !owner {
		return l
	}
	l.Children = requested(r.Children, l.Children, 16)
	l.Depth = requested(r.Depth, l.Depth, 4)
	l.Seconds = requested(r.Seconds, l.Seconds, OwnerMaxSeconds)
	l.Output = max(1024, requested(r.Output, l.Output, OwnerMaxOutput))
	extra := max(0, l.Children-2)
	l.Tools = requested(r.Tools, min(MaxTools, DefaultTools+4*extra), MaxTools)
	l.Rounds = requested(r.Rounds, min(MaxRounds, DefaultRounds+extra), MaxRounds)
	return l
}
