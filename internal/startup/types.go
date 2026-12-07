package startup

// State represents the macOS Login Item registration state for the application.
type State string

const (
	StateEnabled          State = "enabled"
	StateRequiresApproval State = "requires_approval"
	StateNotRegistered    State = "not_registered"
	StateNotFound         State = "not_found"
	StateUnsupported      State = "unsupported"
)

// IsEnabled reports whether the login item is currently registered and active.
func (s State) IsEnabled() bool {
	return s == StateEnabled
}

// NeedsApproval reports whether the user must approve the login item in System Settings.
func (s State) NeedsApproval() bool {
	return s == StateRequiresApproval
}
