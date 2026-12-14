package tracker

import "errors"

var (
	// ErrNotFound is returned when a task, project or user does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid marks input that fails validation.
	ErrInvalid = errors.New("invalid input")
	// ErrNoAssignee is returned when a task without assignee is finished.
	ErrNoAssignee = errors.New("task has no assignee")
	// ErrNotApprover is returned when a user outside the owner/assignee pair
	// tries to finish or reject a task.
	ErrNotApprover = errors.New("only owner and assignee may finish a task")
	// ErrReasonRequired is returned for reject and discard without a reason.
	ErrReasonRequired = errors.New("a reason is required")
	// ErrOpenSubtasks is returned when a parent would be accepted while a
	// child is still open.
	ErrOpenSubtasks = errors.New("open subtasks block acceptance")
	// ErrBadTransition is returned for an action in a state that does not
	// allow it.
	ErrBadTransition = errors.New("action not allowed in current state")
	// ErrUnauthorized is returned for missing or invalid credentials.
	ErrUnauthorized = errors.New("not authenticated")
	// ErrForbidden is returned when a user may not perform an action.
	ErrForbidden = errors.New("not allowed")
)
