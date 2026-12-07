package agent

// Status is an agent's business state. Residency (whether the state is loaded
// in memory) is not a status.
type Status string

const (
	StatusCreated         Status = "created"
	StatusReady           Status = "ready"
	StatusRunning         Status = "running"
	StatusWaitingModel    Status = "waiting_model"
	StatusWaitingTool     Status = "waiting_tool"
	StatusWaitingChildren Status = "waiting_children"
	StatusWaitingTimer    Status = "waiting_timer"
	StatusWaitingApproval Status = "waiting_approval"
	StatusPaused          Status = "paused"
	StatusCompleted       Status = "completed"
	StatusFailed          Status = "failed"
	StatusCancelled       Status = "cancelled"
)

// AllStatuses lists every status in declaration order.
var AllStatuses = []Status{
	StatusCreated, StatusReady, StatusRunning, StatusWaitingModel, StatusWaitingTool,
	StatusWaitingChildren, StatusWaitingTimer, StatusWaitingApproval, StatusPaused,
	StatusCompleted, StatusFailed, StatusCancelled,
}

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	for _, k := range AllStatuses {
		if s == k {
			return true
		}
	}
	return false
}

// Terminal reports whether no further transition is allowed from s.
func (s Status) Terminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCancelled
}

// Waiting reports whether s is one of the waiting_* states.
func (s Status) Waiting() bool {
	switch s {
	case StatusWaitingModel, StatusWaitingTool, StatusWaitingChildren, StatusWaitingTimer, StatusWaitingApproval:
		return true
	}
	return false
}

// transitions is the full state diagram from the specification (§5.1). Every
// non-terminal state may also move to cancelled; that edge is added in
// CanTransition rather than repeated here.
var transitions = map[Status][]Status{
	StatusCreated:         {StatusReady},
	StatusReady:           {StatusRunning},
	StatusRunning:         {StatusWaitingModel, StatusWaitingTool, StatusWaitingChildren, StatusWaitingTimer, StatusWaitingApproval, StatusReady, StatusCompleted, StatusFailed, StatusPaused},
	StatusWaitingModel:    {StatusReady},
	StatusWaitingTool:     {StatusReady, StatusPaused},
	StatusWaitingChildren: {StatusReady},
	StatusWaitingTimer:    {StatusReady},
	StatusWaitingApproval: {StatusReady},
	StatusPaused:          {StatusReady},
}

// CanTransition reports whether the state machine allows from -> to.
func CanTransition(from, to Status) bool {
	if from.Terminal() || !to.Valid() {
		return false
	}
	if to == StatusCancelled {
		return true
	}
	for _, s := range transitions[from] {
		if s == to {
			return true
		}
	}
	return false
}
