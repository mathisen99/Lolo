package v1

// MeterEvent is sent over the private gateway socket. Only the gateway binds a request to an IRC identity.
type MeterEvent struct {
	Agent, Model, Effort string
	RequestID            string
	ID                   string
	Kind                 string
	Phase                string // begin or finish; both are idempotent
	Status               string // measured, rejected, unknown
	DurationMS           int64
	Units                int64 // confirmed service operations or uploaded bytes (Botbin)
	Tokens               []TokenMeter
	Searches             int64 // provider's billable count, distinct from search actions
	Incomplete           bool  // a required provider measurement was unavailable
}

type TokenMeter struct {
	Model, Tier                                          string
	Input, Output, Cached, Write30m, Write12h, Reasoning int64
	Image                                                bool
	TextInput, ImageInput                                int64
	Partial                                              bool
}
