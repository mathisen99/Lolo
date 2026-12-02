package v1

const (
	HostScopeResult         = "host_scope_result"
	ActionScopeResult       = "action_scope_result"
	ActionCheckOutputLimit  = "authorization_check_output_limit"
	ActionCheckUnavailable  = "authorization_check_unavailable"
	ExplicitRequestRequired = "explicit_request_required"
)

// ActionScopeReasons are bounded diagnostic labels. Reports carry no tool arguments.
func ValidActionScopeReason(reason string) bool {
	switch reason {
	case "", "within_scope", "no_action_requested", "different_deliverable", "extra_side_effect",
		"provider_unavailable", "invalid_decision", "output_limit":
		return true
	}
	return false
}
