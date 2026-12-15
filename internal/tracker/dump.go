package tracker

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// ExportFormatVersion is the schema version of Dump. Import rejects any other
// version instead of guessing at fields.
const ExportFormatVersion = 1

// Dump is a complete, portable snapshot of one tracker database. It contains
// password and token hashes because it is meant to restore or move an
// instance; treat the file as secret. IDs and timestamps are preserved so all
// references (parents, assignees, approvals, history) survive the transfer.
type Dump struct {
	FormatVersion     int                    `json:"format_version"`
	ExportedAt        string                 `json:"exported_at"`
	Users             []DumpUser             `json:"users"`
	Sessions          []DumpSession          `json:"sessions"`
	Projects          []DumpProject          `json:"projects"`
	Tasks             []DumpTask             `json:"tasks"`
	TaskAssignees     []DumpTaskAssignee     `json:"task_assignees"`
	Approvals         []DumpApproval         `json:"approvals"`
	Events            []DumpEvent            `json:"events"`
	TaskNotifications []DumpTaskNotification `json:"task_notifications"`
}

type DumpUser struct {
	ID           int64  `json:"id"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	PasswordHash string `json:"password_hash"`
	TokenHash    string `json:"token_hash"`
	IsAdmin      bool   `json:"is_admin"`
	CreatedAt    string `json:"created_at"`
}

type DumpSession struct {
	TokenHash string `json:"token_hash"`
	UserID    int64  `json:"user_id"`
	CreatedAt string `json:"created_at"`
	ExpiresAt string `json:"expires_at"`
}

type DumpProject struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Archived    bool   `json:"archived"`
	CreatedAt   string `json:"created_at"`
}

type DumpTask struct {
	ID          int64  `json:"id"`
	ProjectID   int64  `json:"project_id"`
	ParentID    *int64 `json:"parent_id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Priority    int    `json:"priority"`
	OwnerID     int64  `json:"owner_id"`
	State       string `json:"state"`
	DueDate     string `json:"due_date"`
	RemindAt    string `json:"remind_at"`
	NotifyEmail bool   `json:"notify_email"`
	StartedAt   string `json:"started_at"`
	DiscardedAt string `json:"discarded_at"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type DumpTaskAssignee struct {
	TaskID int64 `json:"task_id"`
	UserID int64 `json:"user_id"`
}

type DumpApproval struct {
	TaskID    int64  `json:"task_id"`
	UserID    int64  `json:"user_id"`
	CreatedAt string `json:"created_at"`
}

type DumpEvent struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id"`
	ActorID   int64  `json:"actor_id"`
	Kind      string `json:"kind"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
}

type DumpTaskNotification struct {
	TaskID     int64  `json:"task_id"`
	Trigger    string `json:"trigger"`
	NotifiedAt string `json:"notified_at"`
}

// DumpCounts is the summary returned after an import or export.
type DumpCounts struct {
	Users             int `json:"users"`
	Sessions          int `json:"sessions"`
	Projects          int `json:"projects"`
	Tasks             int `json:"tasks"`
	TaskAssignees     int `json:"task_assignees"`
	Approvals         int `json:"approvals"`
	Events            int `json:"events"`
	TaskNotifications int `json:"task_notifications"`
}

// Counts summarizes how many rows the dump carries.
func (d Dump) Counts() DumpCounts {
	return DumpCounts{
		Users: len(d.Users), Sessions: len(d.Sessions), Projects: len(d.Projects),
		Tasks: len(d.Tasks), TaskAssignees: len(d.TaskAssignees),
		Approvals: len(d.Approvals), Events: len(d.Events),
		TaskNotifications: len(d.TaskNotifications),
	}
}

// ExportDump reads every table into a portable snapshot.
func (s *Store) ExportDump(ctx context.Context) (Dump, error) {
	d := Dump{
		FormatVersion:     ExportFormatVersion,
		ExportedAt:        now(),
		Users:             []DumpUser{},
		Sessions:          []DumpSession{},
		Projects:          []DumpProject{},
		Tasks:             []DumpTask{},
		TaskAssignees:     []DumpTaskAssignee{},
		Approvals:         []DumpApproval{},
		Events:            []DumpEvent{},
		TaskNotifications: []DumpTaskNotification{},
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, email, name, password_hash, token_hash, is_admin, created_at FROM users ORDER BY id`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var u DumpUser
		var admin int
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &u.TokenHash, &admin, &u.CreatedAt); err != nil {
			rows.Close()
			return Dump{}, err
		}
		u.IsAdmin = admin != 0
		d.Users = append(d.Users, u)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT token_hash, user_id, created_at, expires_at FROM sessions ORDER BY user_id, token_hash`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var r DumpSession
		if err := rows.Scan(&r.TokenHash, &r.UserID, &r.CreatedAt, &r.ExpiresAt); err != nil {
			rows.Close()
			return Dump{}, err
		}
		d.Sessions = append(d.Sessions, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT id, title, description, archived, created_at FROM projects ORDER BY id`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var p DumpProject
		var archived int
		if err := rows.Scan(&p.ID, &p.Title, &p.Description, &archived, &p.CreatedAt); err != nil {
			rows.Close()
			return Dump{}, err
		}
		p.Archived = archived != 0
		d.Projects = append(d.Projects, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT id, project_id, parent_id, title, description, priority, owner_id, state,
		        due_date, remind_at, notify_email, started_at, discarded_at, created_at, updated_at
		 FROM tasks ORDER BY id`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var t DumpTask
		var parent sql.NullInt64
		var notify int
		if err := rows.Scan(&t.ID, &t.ProjectID, &parent, &t.Title, &t.Description,
			&t.Priority, &t.OwnerID, &t.State, &t.DueDate, &t.RemindAt, &notify,
			&t.StartedAt, &t.DiscardedAt, &t.CreatedAt, &t.UpdatedAt); err != nil {
			rows.Close()
			return Dump{}, err
		}
		if parent.Valid {
			id := parent.Int64
			t.ParentID = &id
		}
		t.NotifyEmail = notify != 0
		d.Tasks = append(d.Tasks, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT task_id, user_id FROM task_assignees ORDER BY task_id, user_id`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var a DumpTaskAssignee
		if err := rows.Scan(&a.TaskID, &a.UserID); err != nil {
			rows.Close()
			return Dump{}, err
		}
		d.TaskAssignees = append(d.TaskAssignees, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT task_id, user_id, created_at FROM approvals ORDER BY task_id, created_at, user_id`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var a DumpApproval
		if err := rows.Scan(&a.TaskID, &a.UserID, &a.CreatedAt); err != nil {
			rows.Close()
			return Dump{}, err
		}
		d.Approvals = append(d.Approvals, a)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT id, task_id, actor_id, kind, reason, created_at FROM events ORDER BY id`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var e DumpEvent
		if err := rows.Scan(&e.ID, &e.TaskID, &e.ActorID, &e.Kind, &e.Reason, &e.CreatedAt); err != nil {
			rows.Close()
			return Dump{}, err
		}
		d.Events = append(d.Events, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx,
		`SELECT task_id, trigger, notified_at FROM task_notifications ORDER BY task_id, trigger`)
	if err != nil {
		return Dump{}, err
	}
	for rows.Next() {
		var n DumpTaskNotification
		if err := rows.Scan(&n.TaskID, &n.Trigger, &n.NotifiedAt); err != nil {
			rows.Close()
			return Dump{}, err
		}
		d.TaskNotifications = append(d.TaskNotifications, n)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Dump{}, err
	}
	rows.Close()

	return d, nil
}

func invalidDump(format string, args ...any) error {
	return fmt.Errorf("%w: export: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func validTimestamp(v string) bool {
	if v == "" {
		return false
	}
	_, err := time.Parse(time.RFC3339, v)
	return err == nil
}

// validateDump checks the whole snapshot before anything is deleted. Every
// foreign key, uniqueness rule, date format and derived task state must be
// consistent, otherwise an Import leaves the existing database untouched.
func validateDump(d Dump) error {
	if d.FormatVersion != ExportFormatVersion {
		return invalidDump("unsupported format_version %d (want %d)", d.FormatVersion, ExportFormatVersion)
	}
	if !validTimestamp(d.ExportedAt) {
		return invalidDump("exported_at must be RFC3339")
	}

	users := make(map[int64]bool, len(d.Users))
	emails := make(map[string]bool, len(d.Users))
	tokenHashes := make(map[string]bool, len(d.Users))
	for i, u := range d.Users {
		if u.ID <= 0 {
			return invalidDump("users[%d]: id must be positive", i)
		}
		if users[u.ID] {
			return invalidDump("users[%d]: duplicate id %d", i, u.ID)
		}
		users[u.ID] = true
		email := strings.ToLower(strings.TrimSpace(u.Email))
		if email == "" {
			return invalidDump("users[%d]: email is required", i)
		}
		if emails[email] {
			return invalidDump("users[%d]: duplicate email %q", i, u.Email)
		}
		emails[email] = true
		if strings.TrimSpace(u.Name) == "" {
			return invalidDump("users[%d]: name is required", i)
		}
		if u.TokenHash != "" {
			if tokenHashes[u.TokenHash] {
				return invalidDump("users[%d]: duplicate token_hash", i)
			}
			tokenHashes[u.TokenHash] = true
		}
		if !validTimestamp(u.CreatedAt) {
			return invalidDump("users[%d]: created_at must be RFC3339", i)
		}
	}

	sessionTokens := make(map[string]bool, len(d.Sessions))
	for i, sn := range d.Sessions {
		if sn.TokenHash == "" {
			return invalidDump("sessions[%d]: token_hash is required", i)
		}
		if sessionTokens[sn.TokenHash] {
			return invalidDump("sessions[%d]: duplicate token_hash", i)
		}
		sessionTokens[sn.TokenHash] = true
		if !users[sn.UserID] {
			return invalidDump("sessions[%d]: unknown user_id %d", i, sn.UserID)
		}
		if !validTimestamp(sn.CreatedAt) || !validTimestamp(sn.ExpiresAt) {
			return invalidDump("sessions[%d]: created_at and expires_at must be RFC3339", i)
		}
	}

	projects := make(map[int64]bool, len(d.Projects))
	for i, p := range d.Projects {
		if p.ID <= 0 {
			return invalidDump("projects[%d]: id must be positive", i)
		}
		if projects[p.ID] {
			return invalidDump("projects[%d]: duplicate id %d", i, p.ID)
		}
		projects[p.ID] = true
		if strings.TrimSpace(p.Title) == "" {
			return invalidDump("projects[%d]: title is required", i)
		}
		if !validTimestamp(p.CreatedAt) {
			return invalidDump("projects[%d]: created_at must be RFC3339", i)
		}
	}

	taskByID := make(map[int64]DumpTask, len(d.Tasks))
	parents := make(map[int64]int64, len(d.Tasks))
	for i, t := range d.Tasks {
		if t.ID <= 0 {
			return invalidDump("tasks[%d]: id must be positive", i)
		}
		if _, dup := taskByID[t.ID]; dup {
			return invalidDump("tasks[%d]: duplicate id %d", i, t.ID)
		}
		taskByID[t.ID] = t
		if !projects[t.ProjectID] {
			return invalidDump("tasks[%d]: unknown project_id %d", i, t.ProjectID)
		}
		if !users[t.OwnerID] {
			return invalidDump("tasks[%d]: unknown owner_id %d", i, t.OwnerID)
		}
		if strings.TrimSpace(t.Title) == "" {
			return invalidDump("tasks[%d]: title is required", i)
		}
		if t.Priority < PriorityHigh || t.Priority > PriorityLow {
			return invalidDump("tasks[%d]: priority must be 1, 2 or 3", i)
		}
		switch State(t.State) {
		case StateNew, StateInProgress, StateDone, StateAccepted, StateDiscarded:
		default:
			return invalidDump("tasks[%d]: unknown state %q", i, t.State)
		}
		if _, err := ParseDueDate(t.DueDate); err != nil {
			return invalidDump("tasks[%d]: due_date must be YYYY-MM-DD", i)
		}
		if _, err := ParseDueDate(t.RemindAt); err != nil {
			return invalidDump("tasks[%d]: remind_at must be YYYY-MM-DD", i)
		}
		if !validTimestamp(t.CreatedAt) || !validTimestamp(t.UpdatedAt) {
			return invalidDump("tasks[%d]: created_at and updated_at must be RFC3339", i)
		}
		if t.StartedAt != "" && !validTimestamp(t.StartedAt) {
			return invalidDump("tasks[%d]: started_at must be RFC3339", i)
		}
		if t.DiscardedAt != "" && !validTimestamp(t.DiscardedAt) {
			return invalidDump("tasks[%d]: discarded_at must be RFC3339", i)
		}
	}
	// Every task ID is known now, so parent references and cycles can be
	// checked regardless of the order of tasks in the file.
	for i, t := range d.Tasks {
		if t.ParentID == nil {
			continue
		}
		parent, ok := taskByID[*t.ParentID]
		if !ok {
			return invalidDump("tasks[%d]: unknown parent_id %d", i, *t.ParentID)
		}
		if *t.ParentID == t.ID {
			return invalidDump("tasks[%d]: task is its own parent", i)
		}
		if parent.ProjectID != t.ProjectID {
			return invalidDump("tasks[%d]: parent is in another project", i)
		}
		parents[t.ID] = *t.ParentID
	}
	for id := range parents {
		seen := map[int64]bool{id: true}
		for cur, ok := parents[id]; ok; cur, ok = parents[cur] {
			if seen[cur] {
				return invalidDump("tasks[%d]: parent chain has a cycle", id)
			}
			seen[cur] = true
		}
	}

	assigneesByTask := make(map[int64][]int64, len(d.Tasks))
	assigneePairs := make(map[[2]int64]bool, len(d.TaskAssignees))
	for i, a := range d.TaskAssignees {
		if _, ok := taskByID[a.TaskID]; !ok {
			return invalidDump("task_assignees[%d]: unknown task_id %d", i, a.TaskID)
		}
		if !users[a.UserID] {
			return invalidDump("task_assignees[%d]: unknown user_id %d", i, a.UserID)
		}
		key := [2]int64{a.TaskID, a.UserID}
		if assigneePairs[key] {
			return invalidDump("task_assignees[%d]: duplicate task %d user %d", i, a.TaskID, a.UserID)
		}
		assigneePairs[key] = true
		assigneesByTask[a.TaskID] = append(assigneesByTask[a.TaskID], a.UserID)
	}

	approvalsByTask := make(map[int64][]Approval, len(d.Tasks))
	approvalPairs := make(map[[2]int64]bool, len(d.Approvals))
	for i, a := range d.Approvals {
		if _, ok := taskByID[a.TaskID]; !ok {
			return invalidDump("approvals[%d]: unknown task_id %d", i, a.TaskID)
		}
		if !users[a.UserID] {
			return invalidDump("approvals[%d]: unknown user_id %d", i, a.UserID)
		}
		if !validTimestamp(a.CreatedAt) {
			return invalidDump("approvals[%d]: created_at must be RFC3339", i)
		}
		key := [2]int64{a.TaskID, a.UserID}
		if approvalPairs[key] {
			return invalidDump("approvals[%d]: duplicate task %d user %d", i, a.TaskID, a.UserID)
		}
		approvalPairs[key] = true
		approvalsByTask[a.TaskID] = append(approvalsByTask[a.TaskID], Approval(a))
	}

	eventIDs := make(map[int64]bool, len(d.Events))
	for i, e := range d.Events {
		if e.ID <= 0 {
			return invalidDump("events[%d]: id must be positive", i)
		}
		if eventIDs[e.ID] {
			return invalidDump("events[%d]: duplicate id %d", i, e.ID)
		}
		eventIDs[e.ID] = true
		if _, ok := taskByID[e.TaskID]; !ok {
			return invalidDump("events[%d]: unknown task_id %d", i, e.TaskID)
		}
		if !users[e.ActorID] {
			return invalidDump("events[%d]: unknown actor_id %d", i, e.ActorID)
		}
		if strings.TrimSpace(e.Kind) == "" {
			return invalidDump("events[%d]: kind is required", i)
		}
		if !validTimestamp(e.CreatedAt) {
			return invalidDump("events[%d]: created_at must be RFC3339", i)
		}
	}

	notificationPairs := make(map[[2]string]bool, len(d.TaskNotifications))
	for i, n := range d.TaskNotifications {
		if _, ok := taskByID[n.TaskID]; !ok {
			return invalidDump("task_notifications[%d]: unknown task_id %d", i, n.TaskID)
		}
		if n.Trigger != "overdue" && n.Trigger != "reminder" {
			return invalidDump("task_notifications[%d]: unknown trigger %q", i, n.Trigger)
		}
		key := [2]string{fmt.Sprint(n.TaskID), n.Trigger}
		if notificationPairs[key] {
			return invalidDump("task_notifications[%d]: duplicate task %d trigger %s", i, n.TaskID, n.Trigger)
		}
		notificationPairs[key] = true
		if !validTimestamp(n.NotifiedAt) {
			return invalidDump("task_notifications[%d]: notified_at must be RFC3339", i)
		}
	}

	// State is always derived from the stored facts; a dump whose state does
	// not match would silently break the lifecycle rules after import.
	openChildren := make(map[int64]int)
	for _, t := range d.Tasks {
		if t.ParentID != nil && State(t.State).IsOpen() {
			openChildren[*t.ParentID]++
		}
	}
	for _, t := range d.Tasks {
		derived := DeriveState(Task{
			StartedAt: t.StartedAt, DiscardedAt: t.DiscardedAt,
			AssigneeIDs: assigneesByTask[t.ID],
		}, approvalsByTask[t.ID])
		if derived != State(t.State) {
			return invalidDump("tasks[%d] (id %d): state %q does not match derived state %q",
				t.ID, t.ID, t.State, derived)
		}
		if State(t.State) == StateAccepted && openChildren[t.ID] > 0 {
			return invalidDump("tasks[%d] (id %d): accepted parent has open children", t.ID, t.ID)
		}
	}
	return nil
}

// ImportDump replaces the whole database with the snapshot in one transaction.
// Validation happens first; any error rolls back to the previous content.
func (s *Store) ImportDump(ctx context.Context, d Dump) error {
	if err := validateDump(d); err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for _, table := range []string{
			"task_notifications", "events", "approvals", "task_assignees",
			"sessions", "tasks", "projects", "users",
		} {
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table); err != nil {
				return err
			}
		}
		for _, u := range d.Users {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO users (id, email, name, password_hash, token_hash, is_admin, created_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?)`,
				u.ID, u.Email, u.Name, u.PasswordHash, u.TokenHash, boolInt(u.IsAdmin), u.CreatedAt); err != nil {
				return err
			}
		}
		for _, sn := range d.Sessions {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
				sn.TokenHash, sn.UserID, sn.CreatedAt, sn.ExpiresAt); err != nil {
				return err
			}
		}
		for _, p := range d.Projects {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO projects (id, title, description, archived, created_at) VALUES (?, ?, ?, ?, ?)`,
				p.ID, p.Title, p.Description, boolInt(p.Archived), p.CreatedAt); err != nil {
				return err
			}
		}
		// Insert tasks with a null parent first so a child may appear before
		// its parent in the dump; link the parent in a second pass.
		for _, t := range d.Tasks {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO tasks (id, project_id, parent_id, title, description, priority,
					owner_id, state, due_date, remind_at, notify_email, started_at, discarded_at,
					created_at, updated_at)
				 VALUES (?, ?, NULL, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				t.ID, t.ProjectID, t.Title, t.Description, t.Priority,
				t.OwnerID, t.State, t.DueDate, t.RemindAt, boolInt(t.NotifyEmail),
				t.StartedAt, t.DiscardedAt, t.CreatedAt, t.UpdatedAt); err != nil {
				return err
			}
		}
		for _, t := range d.Tasks {
			if t.ParentID != nil {
				if _, err := tx.ExecContext(ctx,
					`UPDATE tasks SET parent_id = ? WHERE id = ?`, *t.ParentID, t.ID); err != nil {
					return err
				}
			}
		}
		for _, a := range d.TaskAssignees {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO task_assignees (task_id, user_id) VALUES (?, ?)`,
				a.TaskID, a.UserID); err != nil {
				return err
			}
		}
		for _, a := range d.Approvals {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO approvals (task_id, user_id, created_at) VALUES (?, ?, ?)`,
				a.TaskID, a.UserID, a.CreatedAt); err != nil {
				return err
			}
		}
		for _, e := range d.Events {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO events (id, task_id, actor_id, kind, reason, created_at)
				 VALUES (?, ?, ?, ?, ?, ?)`,
				e.ID, e.TaskID, e.ActorID, e.Kind, e.Reason, e.CreatedAt); err != nil {
				return err
			}
		}
		for _, n := range d.TaskNotifications {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO task_notifications (task_id, trigger, notified_at) VALUES (?, ?, ?)`,
				n.TaskID, n.Trigger, n.NotifiedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
