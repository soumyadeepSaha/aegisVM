package vm

// State represents the lifecycle state of a virtual machine.
type State string

const (
	StateRequested    State = "REQUESTED"
	StateScheduling   State = "SCHEDULING"
	StateProvisioning State = "PROVISIONING"
	StateRunning      State = "RUNNING"
	StateStopping     State = "STOPPING"
	StateStopped      State = "STOPPED"
	StateStarting     State = "STARTING"
	StateTerminating  State = "TERMINATING"
	StateTerminated   State = "TERMINATED"
	StateFailed       State = "FAILED"
)
