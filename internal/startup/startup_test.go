package startup

import (
	"slices"
	"testing"
)

func TestStateHelpers(t *testing.T) {
	if !StateEnabled.IsEnabled() {
		t.Fatal("StateEnabled.IsEnabled() should be true")
	}
	if StateEnabled.NeedsApproval() {
		t.Fatal("StateEnabled.NeedsApproval() should be false")
	}

	if StateRequiresApproval.IsEnabled() {
		t.Fatal("StateRequiresApproval.IsEnabled() should be false")
	}
	if !StateRequiresApproval.NeedsApproval() {
		t.Fatal("StateRequiresApproval.NeedsApproval() should be true")
	}

	for _, st := range []State{StateNotRegistered, StateNotFound, StateUnsupported} {
		if st.IsEnabled() {
			t.Errorf("%q.IsEnabled() should be false", st)
		}
		if st.NeedsApproval() {
			t.Errorf("%q.NeedsApproval() should be false", st)
		}
	}
}

func TestStatusReadOnly(t *testing.T) {
	valid := []State{
		StateEnabled,
		StateRequiresApproval,
		StateNotRegistered,
		StateNotFound,
		StateUnsupported,
	}

	got := Status()
	if !slices.Contains(valid, got) {
		t.Fatalf("Status() returned unexpected state %q", got)
	}
}
