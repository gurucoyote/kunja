package tracker

import "time"

// State is the lifecycle state of a task. It is never set by a client
// directly; every mutation recomputes it from the task and its approvals.
type State string

const (
	StateNew        State = "new"
	StateInProgress State = "in_progress"
	StateDone       State = "done"
	StateAccepted   State = "accepted"
	StateDiscarded  State = "discarded"
)

// Priority levels. 1 is the highest level, the opposite of bd where 0 is
// highest. Clients display the words, never the bare numbers.
const (
	PriorityHigh   = 1
	PriorityNormal = 2
	PriorityLow    = 3
)

// DateLayout is the format used for due and reminder dates.
const DateLayout = "2006-01-02"

// Approval records that one user declared the task done.
type Approval struct {
	TaskID    int64
	UserID    int64
	CreatedAt string
}

// Task is a single item in a project.
type Task struct {
	ID          int64
	ProjectID   int64
	ParentID    *int64
	Title       string
	Description string
	Priority    int
	OwnerID     int64
	AssigneeID  *int64
	State       State
	DueDate     string
	RemindAt    string
	StartedAt   string
	DiscardedAt string
	CreatedAt   string
	UpdatedAt   string
	Approvals   []Approval
}

// RequiredApprovers returns the distinct users that must declare done before
// a task is accepted: owner and assignee. A task without an assignee has only
// the owner, but finishing is rejected in that case anyway.
func RequiredApprovers(ownerID int64, assigneeID *int64) []int64 {
	if assigneeID == nil || *assigneeID == ownerID {
		return []int64{ownerID}
	}
	return []int64{ownerID, *assigneeID}
}

// DeriveState computes the state from the stored facts. It is the single
// source of truth for the lifecycle and is re-run after every mutation.
func DeriveState(t Task, approvals []Approval) State {
	if t.DiscardedAt != "" {
		return StateDiscarded
	}
	if t.AssigneeID == nil {
		// Nothing can be accepted without someone to accept it with.
		if t.StartedAt != "" {
			return StateInProgress
		}
		return StateNew
	}

	required := RequiredApprovers(t.OwnerID, t.AssigneeID)
	approved := make(map[int64]bool, len(approvals))
	for _, a := range approvals {
		approved[a.UserID] = true
	}
	count := 0
	for _, id := range required {
		if approved[id] {
			count++
		}
	}

	switch {
	case count >= len(required):
		return StateAccepted
	case count > 0:
		return StateDone
	case t.StartedAt != "":
		return StateInProgress
	default:
		return StateNew
	}
}

// CountedApprovers returns the approvals that belong to the current
// owner/assignee pair. Approvals of former members do not count.
func CountedApprovers(t Task, approvals []Approval) []int64 {
	required := RequiredApprovers(t.OwnerID, t.AssigneeID)
	present := make(map[int64]bool, len(approvals))
	for _, a := range approvals {
		present[a.UserID] = true
	}
	out := make([]int64, 0, len(required))
	for _, id := range required {
		if present[id] {
			out = append(out, id)
		}
	}
	return out
}

// IsOpen reports whether the task still counts as work in progress for the
// parent-child rule.
func (s State) IsOpen() bool {
	return s == StateNew || s == StateInProgress || s == StateDone
}

// ParseDueDate validates and normalizes a date string. Empty means unset.
func ParseDueDate(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	parsed, err := time.Parse(DateLayout, value)
	if err != nil {
		return "", err
	}
	return parsed.Format(DateLayout), nil
}
