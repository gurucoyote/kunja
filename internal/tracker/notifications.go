package tracker

import (
	"context"
	"strings"
)

// EmailNotification is one pending opt-in mail for a task trigger. Trigger is
// "overdue" or "reminder".
type EmailNotification struct {
	Task       Task
	Trigger    string
	Recipients []User
}

// PendingNotifications returns open tasks with notify_email set whose overdue
// or reminder trigger is reached and has not been notified yet. Tasks without
// an assignee with an email address are skipped because nobody could receive
// the mail.
func (s *Store) PendingNotifications(ctx context.Context, today string) ([]EmailNotification, error) {
	users, err := s.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]User, len(users))
	for _, u := range users {
		byID[u.ID] = u
	}

	triggers := []struct {
		name string
		cond string
	}{
		{"overdue", `due_date <> '' AND due_date < ?`},
		{"reminder", `remind_at <> '' AND remind_at <= ?`},
	}
	var out []EmailNotification
	for _, tr := range triggers {
		query := `SELECT ` + taskColumns + ` FROM tasks t
			WHERE notify_email = 1
			  AND state IN ('new','in_progress','done')
			  AND ` + tr.cond + `
			  AND NOT EXISTS (
				SELECT 1 FROM task_notifications n
				WHERE n.task_id = t.id AND n.trigger = ?
			  )`
		rows, err := s.db.QueryContext(ctx, query, today, tr.name)
		if err != nil {
			return nil, err
		}
		var tasks []Task
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			tasks = append(tasks, t)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()

		for _, t := range tasks {
			assignees, err := loadAssignees(ctx, s.db, t.ID)
			if err != nil {
				return nil, err
			}
			var recipients []User
			seen := map[int64]bool{}
			for _, id := range assignees {
				u, ok := byID[id]
				if !ok || u.Email == "" || seen[id] {
					continue
				}
				seen[id] = true
				recipients = append(recipients, u)
			}
			if len(recipients) == 0 {
				continue
			}
			t.AssigneeIDs = assignees
			out = append(out, EmailNotification{
				Task: t, Trigger: tr.name, Recipients: recipients,
			})
		}
	}
	return out, nil
}

// MarkNotified records that a task trigger was mailed. It is idempotent.
func (s *Store) MarkNotified(ctx context.Context, taskID int64, trigger string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO task_notifications (task_id, trigger, notified_at)
		 VALUES (?, ?, ?)`, taskID, trigger, now())
	return err
}

// RecipientEmails returns the email addresses of the notification recipients.
func (n EmailNotification) RecipientEmails() []string {
	out := make([]string, 0, len(n.Recipients))
	for _, u := range n.Recipients {
		out = append(out, u.Email)
	}
	return out
}

// TriggerLabel returns the German word used in the mail subject.
func (n EmailNotification) TriggerLabel() string {
	if n.Trigger == "reminder" {
		return "Erinnerung"
	}
	return "überfällig"
}

// Body is the plain-text mail body for this notification.
func (n EmailNotification) Body() string {
	var b strings.Builder
	b.WriteString("Aufgabe: " + n.Task.Title + "\n")
	if n.Trigger == "reminder" {
		b.WriteString("Erinnerung: " + n.Task.RemindAt + "\n")
	} else {
		b.WriteString("Fällig: " + n.Task.DueDate + "\n")
	}
	b.WriteString("\nDiese Nachricht wurde gesendet, weil für die Aufgabe die E-Mail-Erinnerung aktiv ist.")
	return b.String()
}
