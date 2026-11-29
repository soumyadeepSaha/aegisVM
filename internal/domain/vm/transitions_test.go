package vm

import "testing"

func TestCanTransition(t *testing.T) {
	tests := []struct {
		name string
		from State
		to   State
		want bool
	}{
		// Valid transitions
		{"requested to scheduling", StateRequested, StateScheduling, true},
		{"scheduling to provisioning", StateScheduling, StateProvisioning, true},
		{"scheduling to failed", StateScheduling, StateFailed, true},
		{"provisioning to running", StateProvisioning, StateRunning, true},
		{"provisioning to failed", StateProvisioning, StateFailed, true},
		{"running to stopping", StateRunning, StateStopping, true},
		{"running to terminating", StateRunning, StateTerminating, true},
		{"stopping to stopped", StateStopping, StateStopped, true},
		{"stopped to starting", StateStopped, StateStarting, true},
		{"starting to running", StateStarting, StateRunning, true},
		{"failed to scheduling", StateFailed, StateScheduling, true},
		{"failed to terminating", StateFailed, StateTerminating, true},
		{"terminating to terminated", StateTerminating, StateTerminated, true},

		// Invalid transitions
		{"requested directly to running", StateRequested, StateRunning, false},
		{"running directly to terminated", StateRunning, StateTerminated, false},
		{"stopped to provisioning", StateStopped, StateProvisioning, false},
		{"terminated to running", StateTerminated, StateRunning, false},
		{"terminated to stopped", StateTerminated, StateStopped, false},
		{"unknown source state", State("UNKNOWN"), StateRunning, false},
		{"unknown destination state", StateRunning, State("UNKNOWN"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CanTransition(tt.from, tt.to)

			if got != tt.want {
				t.Errorf(
					"CanTransition(%s, %s) = %v, want %v",
					tt.from,
					tt.to,
					got,
					tt.want,
				)
			}
		})
	}
}
