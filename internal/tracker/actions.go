package tracker

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// withTx runs fn inside a transaction and commits only on success.
func (s *Store) withTx(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// recompute derives the state from task and approvals, stores it and returns
// the fresh task. Every mutation ends here, so the stored state cannot drift.
func recompute(ctx context.Context, q dbtx, taskID int64) (Task, error) {
	t, err := loadTask(ctx, q, taskID)
	if err != nil {
		return Task{}, err
	}
	state := DeriveState(t, t.Approvals)
	if state != t.State {
		if _, err := q.ExecContext(ctx, `UPDATE tasks SET state = ?, updated_at = ? WHERE id = ?`,
			string(state), now(), taskID); err != nil {
			return Task{}, err
		}
		t.State = state
	}
	return t, nil
}

func addEvent(ctx context.Context, q dbtx, taskID, actorID int64, kind, reason string) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO events (task_id, actor_id, kind, reason, created_at) VALUES (?, ?, ?, ?, ?)`,
		taskID, actorID, kind, reason, now())
	return err
}

func openChildren(ctx context.Context, q dbtx, taskID int64) (int, error) {
	var n int
	err := q.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tasks WHERE parent_id = ? AND state IN ('new','in_progress','done')`,
		taskID).Scan(&n)
	return n, err
}

func setStarted(ctx context.Context, q dbtx, taskID int64) error {
	_, err := q.ExecContext(ctx,
		`UPDATE tasks SET started_at = ?, updated_at = ? WHERE id = ? AND started_at = ''`,
		now(), now(), taskID)
	return err
}

// Start marks the task as being worked on. It is idempotent once started.
func (s *Store) Start(ctx context.Context, taskID, actorID int64) (Task, error) {
	var out Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := loadTask(ctx, tx, taskID)
		if err != nil {
			return err
		}
		switch t.State {
		case StateNew:
			if err := setStarted(ctx, tx, taskID); err != nil {
				return err
			}
			if err := addEvent(ctx, tx, taskID, actorID, "started", ""); err != nil {
				return err
			}
			out, err = recompute(ctx, tx, taskID)
			return err
		case StateInProgress:
			out = t
			return nil
		default:
			return fmt.Errorf("%w: cannot start from %s", ErrBadTransition, t.State)
		}
	})
	return out, err
}

// Finish records that the acting user declares the task done. When the last
// required approval arrives the task becomes accepted - unless an open
// subtask blocks it.
func (s *Store) Finish(ctx context.Context, taskID, userID int64) (Task, error) {
	var out Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := loadTask(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if t.DiscardedAt != "" {
			return fmt.Errorf("%w: task is discarded", ErrBadTransition)
		}
		if t.State == StateAccepted {
			return fmt.Errorf("%w: task is already accepted", ErrBadTransition)
		}
		if len(t.AssigneeIDs) == 0 {
			return ErrNoAssignee
		}
		if !slices.Contains(t.AssigneeIDs, userID) {
			return ErrNotApprover
		}

		already := false
		for _, a := range t.Approvals {
			if a.UserID == userID {
				already = true
			}
		}
		if !already {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO approvals (task_id, user_id, created_at) VALUES (?, ?, ?)`,
				taskID, userID, now()); err != nil {
				return err
			}
			if err := addEvent(ctx, tx, taskID, userID, "finished", ""); err != nil {
				return err
			}
		}

		t, err = recompute(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if t.State == StateAccepted {
			n, err := openChildren(ctx, tx, taskID)
			if err != nil {
				return err
			}
			if n > 0 {
				return ErrOpenSubtasks
			}
			if err := addEvent(ctx, tx, taskID, userID, "accepted", ""); err != nil {
				return err
			}
		}
		out = t
		return nil
	})
	return out, err
}

// Reject withdraws all approvals and sends the task back to work.
func (s *Store) Reject(ctx context.Context, taskID, userID int64, reason string) (Task, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Task{}, ErrReasonRequired
	}
	var out Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := loadTask(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if t.State != StateDone && t.State != StateAccepted {
			return fmt.Errorf("%w: cannot reject from %s", ErrBadTransition, t.State)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM approvals WHERE task_id = ?`, taskID); err != nil {
			return err
		}
		if t.StartedAt == "" {
			if err := setStarted(ctx, tx, taskID); err != nil {
				return err
			}
		}
		if err := addEvent(ctx, tx, taskID, userID, "rejected", reason); err != nil {
			return err
		}
		out, err = recompute(ctx, tx, taskID)
		return err
	})
	return out, err
}

// Reopen returns a finished or discarded task to work.
func (s *Store) Reopen(ctx context.Context, taskID, userID int64) (Task, error) {
	var out Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := loadTask(ctx, tx, taskID)
		if err != nil {
			return err
		}
		switch t.State {
		case StateDone, StateAccepted, StateDiscarded:
		default:
			return fmt.Errorf("%w: cannot reopen from %s", ErrBadTransition, t.State)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM approvals WHERE task_id = ?`, taskID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET discarded_at = '', updated_at = ? WHERE id = ?`, now(), taskID); err != nil {
			return err
		}
		if t.StartedAt == "" {
			if err := setStarted(ctx, tx, taskID); err != nil {
				return err
			}
		}
		if err := addEvent(ctx, tx, taskID, userID, "reopened", ""); err != nil {
			return err
		}
		out, err = recompute(ctx, tx, taskID)
		return err
	})
	return out, err
}

// Discard cancels a task with a reason. Accepted tasks cannot be discarded.
func (s *Store) Discard(ctx context.Context, taskID, userID int64, reason string) (Task, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Task{}, ErrReasonRequired
	}
	var out Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := loadTask(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if t.State == StateAccepted || t.State == StateDiscarded {
			return fmt.Errorf("%w: cannot discard from %s", ErrBadTransition, t.State)
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET discarded_at = ?, updated_at = ? WHERE id = ?`, now(), now(), taskID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM approvals WHERE task_id = ?`, taskID); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, taskID, userID, "discarded", reason); err != nil {
			return err
		}
		out, err = recompute(ctx, tx, taskID)
		return err
	})
	return out, err
}

// UpdateTask applies content changes. Changing a finished or accepted task
// withdraws all approvals; state is recomputed and never taken from input.
func (s *Store) UpdateTask(ctx context.Context, taskID int64, p TaskPatch, actorID int64) (Task, error) {
	var out Task
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		before, err := loadTask(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if before.State == StateDiscarded {
			return fmt.Errorf("%w: task is discarded, reopen it first", ErrBadTransition)
		}
		t := before

		if p.Title != nil {
			title := strings.TrimSpace(*p.Title)
			if title == "" {
				return fmt.Errorf("%w: title must not be empty", ErrInvalid)
			}
			t.Title = title
		}
		if p.Description != nil {
			t.Description = *p.Description
		}
		if p.Priority != nil {
			if *p.Priority < PriorityHigh || *p.Priority > PriorityLow {
				return fmt.Errorf("%w: priority must be 1, 2 or 3", ErrInvalid)
			}
			t.Priority = *p.Priority
		}
		if p.DueDate != nil {
			due, err := ParseDueDate(*p.DueDate)
			if err != nil {
				return fmt.Errorf("%w: due date must be YYYY-MM-DD", ErrInvalid)
			}
			t.DueDate = due
		}
		if p.RemindAt != nil {
			remind, err := ParseDueDate(*p.RemindAt)
			if err != nil {
				return fmt.Errorf("%w: reminder date must be YYYY-MM-DD", ErrInvalid)
			}
			t.RemindAt = remind
		}
		if p.NotifyEmail != nil {
			t.NotifyEmail = *p.NotifyEmail
		}
		if p.ProjectID != nil && *p.ProjectID != t.ProjectID {
			if ok, err := projectExists(ctx, tx, *p.ProjectID); err != nil {
				return err
			} else if !ok {
				return fmt.Errorf("%w: project", ErrNotFound)
			}
			t.ProjectID = *p.ProjectID
		}
		if p.ParentID != nil {
			if *p.ParentID == 0 {
				t.ParentID = nil
			} else {
				if *p.ParentID == taskID {
					return fmt.Errorf("%w: task cannot be its own parent", ErrInvalid)
				}
				parent, err := loadTask(ctx, tx, *p.ParentID)
				if err != nil {
					return err
				}
				if parent.ProjectID != t.ProjectID {
					return fmt.Errorf("%w: parent is in another project", ErrInvalid)
				}
				cycle, err := isDescendant(ctx, tx, taskID, *p.ParentID)
				if err != nil {
					return err
				}
				if cycle {
					return fmt.Errorf("%w: parent would create a cycle", ErrInvalid)
				}
				t.ParentID = p.ParentID
			}
		}
		if p.OwnerID != nil {
			if _, err := getUser(ctx, tx, *p.OwnerID); err != nil {
				return err
			}
			t.OwnerID = *p.OwnerID
		}
		if p.AssigneeIDs != nil {
			ids := RequiredApprovers(*p.AssigneeIDs)
			for _, id := range ids {
				if _, err := getUser(ctx, tx, id); err != nil {
					return err
				}
			}
			t.AssigneeIDs = ids
		}

		assigneesChanged := !sameIDs(before.AssigneeIDs, t.AssigneeIDs)
		otherChanged := contentChanged(before, t)
		ownerChanged := before.OwnerID != t.OwnerID
		flagChanged := before.NotifyEmail != t.NotifyEmail
		if !assigneesChanged && !otherChanged && !ownerChanged && !flagChanged {
			out = before
			return nil
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE tasks SET title = ?, description = ?, priority = ?, project_id = ?,
				parent_id = ?, owner_id = ?, due_date = ?, remind_at = ?,
				notify_email = ?, updated_at = ? WHERE id = ?`,
			t.Title, t.Description, t.Priority, t.ProjectID, t.ParentID, t.OwnerID,
			t.DueDate, t.RemindAt, t.NotifyEmail, now(), taskID); err != nil {
			return err
		}
		if assigneesChanged {
			if err := saveAssignees(ctx, tx, taskID, t.AssigneeIDs); err != nil {
				return err
			}
		}

		if before.State == StateDone || before.State == StateAccepted {
			withdrawn := otherChanged
			if otherChanged {
				// Content changed after approval: all sign-offs are withdrawn.
				if _, err := tx.ExecContext(ctx, `DELETE FROM approvals WHERE task_id = ?`, taskID); err != nil {
					return err
				}
			} else {
				// Only assignees or owner changed: sign-offs of remaining
				// assignees stay valid, removed assignees stop counting.
				for _, a := range before.Approvals {
					if slices.Contains(t.AssigneeIDs, a.UserID) {
						continue
					}
					if _, err := tx.ExecContext(ctx,
						`DELETE FROM approvals WHERE task_id = ? AND user_id = ?`,
						taskID, a.UserID); err != nil {
						return err
					}
					withdrawn = true
				}
			}
			// Withdrawn approval means work continues, even if the task was
			// never started explicitly.
			if withdrawn && before.StartedAt == "" {
				if err := setStarted(ctx, tx, taskID); err != nil {
					return err
				}
			}
		}
		if err := addEvent(ctx, tx, taskID, actorID, "edited", ""); err != nil {
			return err
		}
		out, err = recompute(ctx, tx, taskID)
		return err
	})
	return out, err
}

func contentChanged(a, b Task) bool {
	return a.Title != b.Title || a.Description != b.Description ||
		a.Priority != b.Priority || a.ProjectID != b.ProjectID ||
		a.DueDate != b.DueDate || a.RemindAt != b.RemindAt ||
		!sameID(a.ParentID, b.ParentID)
}

func sameIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// isDescendant reports whether candidate is below taskID in the tree.
func isDescendant(ctx context.Context, q dbtx, taskID, candidate int64) (bool, error) {
	current := candidate
	for range 100 {
		var parent sql.NullInt64
		err := q.QueryRowContext(ctx, `SELECT parent_id FROM tasks WHERE id = ?`, current).Scan(&parent)
		if err != nil {
			if err == sql.ErrNoRows {
				return false, ErrNotFound
			}
			return false, err
		}
		if !parent.Valid {
			return false, nil
		}
		if parent.Int64 == taskID {
			return true, nil
		}
		current = parent.Int64
	}
	return false, fmt.Errorf("%w: task tree is too deep or cyclic", ErrInvalid)
}

// Event is one entry of the task history.
type Event struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id"`
	ActorID   int64  `json:"actor_id"`
	Kind      string `json:"kind"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
}

// AddComment appends a free-text note to the task history.
func (s *Store) AddComment(ctx context.Context, taskID, userID int64, body string) error {
	body = strings.TrimSpace(body)
	if body == "" {
		return fmt.Errorf("%w: comment must not be empty", ErrInvalid)
	}
	if _, err := s.GetTask(ctx, taskID); err != nil {
		return err
	}
	return addEvent(ctx, s.db, taskID, userID, "comment", body)
}

// Events returns the history of a task, oldest first.
func (s *Store) Events(ctx context.Context, taskID int64) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, task_id, actor_id, kind, reason, created_at FROM events
		 WHERE task_id = ? ORDER BY id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.TaskID, &e.ActorID, &e.Kind, &e.Reason, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
