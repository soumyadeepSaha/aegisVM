package vm

// allowedTransitions defines the valid next states for each VM state.
var allowedTransitions = map[State][]State{
	StateRequested: {
		StateScheduling,
	},

	StateScheduling: {
		StateProvisioning,
		StateFailed,
	},

	StateProvisioning: {
		StateRunning,
		StateFailed,
	},

	StateRunning: {
		StateStopping,
		StateTerminating,
	},

	StateStopping: {
		StateStopped,
		StateFailed,
	},

	StateStopped: {
		StateStarting,
		StateTerminating,
	},

	StateStarting: {
		StateRunning,
		StateFailed,
	},

	StateFailed: {
		StateScheduling,
		StateTerminating,
	},

	StateTerminating: {
		StateTerminated,
	},
}

// CanTransition determines whether a VM can move
// from its current state to the requested next state.
func CanTransition(from State, to State) bool {
	nextStates, exists := allowedTransitions[from]

	if !exists {
		return false
	}

	for _, nextState := range nextStates {
		if nextState == to {
			return true
		}
	}

	return false
}
