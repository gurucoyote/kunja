// Package tracker stores tasks, projects and the acceptance rules in SQLite.
package tracker

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store owns the database handle. One store is meant to be shared by the
// whole server process.
type Store struct {
	db *sql.DB
}

// Open creates or opens the database file and applies the schema.
func Open(path string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// A single connection keeps writers serialized; the workload is tiny.
	db.SetMaxOpenConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close releases the database handle.
func (s *Store) Close() error {
	return s.db.Close()
}

// DB exposes the handle for tests and migrations.
func (s *Store) DB() *sql.DB { return s.db }

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY,
	email         TEXT NOT NULL UNIQUE,
	name          TEXT NOT NULL,
	password_hash TEXT NOT NULL DEFAULT '',
	token_hash    TEXT NOT NULL DEFAULT '',
	is_admin      INTEGER NOT NULL DEFAULT 0,
	created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS projects (
	id          INTEGER PRIMARY KEY,
	title       TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	archived    INTEGER NOT NULL DEFAULT 0,
	created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tasks (
	id           INTEGER PRIMARY KEY,
	project_id   INTEGER NOT NULL REFERENCES projects(id),
	parent_id    INTEGER REFERENCES tasks(id),
	title        TEXT NOT NULL,
	description  TEXT NOT NULL DEFAULT '',
	priority     INTEGER NOT NULL DEFAULT 2 CHECK (priority IN (1,2,3)),
	owner_id     INTEGER NOT NULL REFERENCES users(id),
	state        TEXT NOT NULL DEFAULT 'new'
	             CHECK (state IN ('new','in_progress','done','accepted','discarded')),
	due_date     TEXT NOT NULL DEFAULT '',
	remind_at    TEXT NOT NULL DEFAULT '',
	started_at   TEXT NOT NULL DEFAULT '',
	discarded_at TEXT NOT NULL DEFAULT '',
	created_at   TEXT NOT NULL,
	updated_at   TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS tasks_state_idx  ON tasks(state);
CREATE INDEX IF NOT EXISTS tasks_parent_idx ON tasks(parent_id);
CREATE INDEX IF NOT EXISTS tasks_project_idx ON tasks(project_id);

CREATE TABLE IF NOT EXISTS task_assignees (
	task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	user_id INTEGER NOT NULL REFERENCES users(id),
	PRIMARY KEY (task_id, user_id)
);

CREATE INDEX IF NOT EXISTS task_assignees_user_idx ON task_assignees(user_id);

CREATE TABLE IF NOT EXISTS approvals (
	task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	user_id    INTEGER NOT NULL REFERENCES users(id),
	created_at TEXT NOT NULL,
	PRIMARY KEY (task_id, user_id)
);

CREATE TABLE IF NOT EXISTS events (
	id         INTEGER PRIMARY KEY,
	task_id    INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	actor_id   INTEGER NOT NULL REFERENCES users(id),
	kind       TEXT NOT NULL,
	reason     TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS events_task_idx ON events(task_id);

CREATE TABLE IF NOT EXISTS task_notifications (
	task_id     INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	trigger     TEXT NOT NULL,
	notified_at TEXT NOT NULL,
	PRIMARY KEY (task_id, trigger)
);
`

func migrate(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return err
	}
	// Older databases stored a single assignee_id on tasks. Move it into
	// task_assignees and drop the column.
	rows, err := db.Query(`PRAGMA table_info(tasks)`)
	if err != nil {
		return err
	}
	hasAssigneeColumn := false
	hasNotifyColumn := false
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "assignee_id" {
			hasAssigneeColumn = true
		}
		if name == "notify_email" {
			hasNotifyColumn = true
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if !hasNotifyColumn {
		if _, err := db.Exec(`ALTER TABLE tasks ADD COLUMN notify_email INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if !hasAssigneeColumn {
		return nil
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT OR IGNORE INTO task_assignees (task_id, user_id)
		SELECT id, assignee_id FROM tasks WHERE assignee_id IS NOT NULL`); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE tasks DROP COLUMN assignee_id`); err != nil {
		return err
	}
	return tx.Commit()
}

// dbtx is the subset of *sql.DB and *sql.Tx used by the helpers.
type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func now() string { return time.Now().Format(time.RFC3339) }

// ---------------------------------------------------------------- users ---

// CreateUser inserts a user and returns its id.
func (s *Store) CreateUser(ctx context.Context, name, email, passwordHash string) (int64, error) {
	name = strings.TrimSpace(name)
	email = strings.ToLower(strings.TrimSpace(email))
	if name == "" || email == "" {
		return 0, fmt.Errorf("%w: name and email are required", ErrInvalid)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (email, name, password_hash, created_at) VALUES (?, ?, ?, ?)`,
		email, name, passwordHash, now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetUser loads one user by id.
func (s *Store) GetUser(ctx context.Context, id int64) (User, error) {
	return getUser(ctx, s.db, id)
}

// CountUsers returns the number of accounts. Used to allow the first setup.
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// SetUserAdmin grants or removes the admin role.
func (s *Store) SetUserAdmin(ctx context.Context, id int64, admin bool) error {
	value := 0
	if admin {
		value = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE users SET is_admin = ? WHERE id = ?`, value, id)
	if err != nil {
		return err
	}
	return mustAffectOne(res)
}

// UpdateUser applies a partial user update in one transaction. It rejects
// empty fields, duplicate email addresses and removing the last admin.
func (s *Store) UpdateUser(ctx context.Context, id int64, patch UserPatch) (User, error) {
	var out User
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		u, err := getUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if patch.Name != nil {
			name := strings.TrimSpace(*patch.Name)
			if name == "" {
				return fmt.Errorf("%w: name is required", ErrInvalid)
			}
			u.Name = name
		}
		if patch.Email != nil {
			email := strings.ToLower(strings.TrimSpace(*patch.Email))
			if email == "" {
				return fmt.Errorf("%w: email is required", ErrInvalid)
			}
			var existing int64
			err := tx.QueryRowContext(ctx,
				`SELECT id FROM users WHERE email = ? AND id <> ?`, email, id).Scan(&existing)
			switch {
			case err == nil:
				return fmt.Errorf("%w: email already in use", ErrInvalid)
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
			u.Email = email
		}
		if patch.IsAdmin != nil {
			if !*patch.IsAdmin && u.IsAdmin {
				var others int
				if err := tx.QueryRowContext(ctx,
					`SELECT COUNT(*) FROM users WHERE is_admin = 1 AND id <> ?`, id).Scan(&others); err != nil {
					return err
				}
				if others == 0 {
					return fmt.Errorf("%w: cannot remove the last admin", ErrInvalid)
				}
			}
			u.IsAdmin = *patch.IsAdmin
		}
		admin := 0
		if u.IsAdmin {
			admin = 1
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET name = ?, email = ?, is_admin = ? WHERE id = ?`,
			u.Name, u.Email, admin, id); err != nil {
			return err
		}
		u.PasswordHash = ""
		out = u
		return nil
	})
	return out, err
}

// SetUserPassword stores a new password hash.
func (s *Store) SetUserPassword(ctx context.Context, id int64, passwordHash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, id)
	if err != nil {
		return err
	}
	return mustAffectOne(res)
}

// UserByEmail loads one user by email address.
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, email, name, password_hash, is_admin FROM users WHERE email = ?`,
		strings.ToLower(strings.TrimSpace(email)))
	var u User
	var admin int
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &admin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	u.IsAdmin = admin != 0
	return u, nil
}

// ListUsers returns all users ordered by name.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, email, name, is_admin FROM users ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		var admin int
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &admin); err != nil {
			return nil, err
		}
		u.IsAdmin = admin != 0
		out = append(out, u)
	}
	return out, rows.Err()
}

func getUser(ctx context.Context, q dbtx, id int64) (User, error) {
	row := q.QueryRowContext(ctx, `SELECT id, email, name, password_hash, is_admin FROM users WHERE id = ?`, id)
	var u User
	var admin int
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.PasswordHash, &admin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	u.IsAdmin = admin != 0
	return u, nil
}

// ------------------------------------------------------------- projects ---

// CreateProject inserts a project.
func (s *Store) CreateProject(ctx context.Context, title, description string) (Project, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Project{}, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO projects (title, description, created_at) VALUES (?, ?, ?)`,
		title, description, now())
	if err != nil {
		return Project{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Project{}, err
	}
	return Project{ID: id, Title: title, Description: description}, nil
}

// ListProjects returns all projects, archived ones only when asked for.
func (s *Store) ListProjects(ctx context.Context, includeArchived bool) ([]Project, error) {
	query := `SELECT id, title, description, archived FROM projects`
	if !includeArchived {
		query += ` WHERE archived = 0`
	}
	query += ` ORDER BY title`
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		var archived int
		if err := rows.Scan(&p.ID, &p.Title, &p.Description, &archived); err != nil {
			return nil, err
		}
		p.Archived = archived != 0
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetProjectArchived flips the archive flag.
func (s *Store) SetProjectArchived(ctx context.Context, id int64, archived bool) error {
	value := 0
	if archived {
		value = 1
	}
	res, err := s.db.ExecContext(ctx, `UPDATE projects SET archived = ? WHERE id = ?`, value, id)
	if err != nil {
		return err
	}
	return mustAffectOne(res)
}

func projectExists(ctx context.Context, q dbtx, id int64) (bool, error) {
	var one int
	err := q.QueryRowContext(ctx, `SELECT 1 FROM projects WHERE id = ?`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// ---------------------------------------------------------------- tasks ---

const taskColumns = `id, project_id, parent_id, title, description, priority,
	owner_id, state, due_date, remind_at, notify_email, started_at, discarded_at,
	created_at, updated_at`

// TaskPatch carries the fields a client may change. A nil pointer means "leave
// alone"; an empty string clears a date; zero clears parent; an empty
// AssigneeIDs slice clears all assignees.
type TaskPatch struct {
	Title       *string
	Description *string
	Priority    *int
	DueDate     *string
	RemindAt    *string
	NotifyEmail *bool
	ProjectID   *int64
	ParentID    *int64
	OwnerID     *int64
	AssigneeIDs *[]int64
}

// CreateTask validates and inserts a task. State starts as new.
func (s *Store) CreateTask(ctx context.Context, t Task) (Task, error) {
	t.Title = strings.TrimSpace(t.Title)
	if t.Title == "" {
		return Task{}, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	if t.Priority == 0 {
		t.Priority = PriorityNormal
	}
	if t.Priority < PriorityHigh || t.Priority > PriorityLow {
		return Task{}, fmt.Errorf("%w: priority must be 1, 2 or 3", ErrInvalid)
	}
	due, err := ParseDueDate(t.DueDate)
	if err != nil {
		return Task{}, fmt.Errorf("%w: due date must be YYYY-MM-DD", ErrInvalid)
	}
	remind, err := ParseDueDate(t.RemindAt)
	if err != nil {
		return Task{}, fmt.Errorf("%w: reminder date must be YYYY-MM-DD", ErrInvalid)
	}
	if ok, err := projectExists(ctx, s.db, t.ProjectID); err != nil {
		return Task{}, err
	} else if !ok {
		return Task{}, fmt.Errorf("%w: project", ErrNotFound)
	}
	if _, err := getUser(ctx, s.db, t.OwnerID); err != nil {
		return Task{}, err
	}
	t.AssigneeIDs = RequiredApprovers(t.AssigneeIDs)
	for _, id := range t.AssigneeIDs {
		if _, err := getUser(ctx, s.db, id); err != nil {
			return Task{}, err
		}
	}
	if t.ParentID != nil {
		parent, err := s.GetTask(ctx, *t.ParentID)
		if err != nil {
			return Task{}, err
		}
		if parent.ProjectID != t.ProjectID {
			return Task{}, fmt.Errorf("%w: parent is in another project", ErrInvalid)
		}
	}

	stamp := now()
	var out Task
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx,
			`INSERT INTO tasks (project_id, parent_id, title, description, priority,
				owner_id, state, due_date, remind_at, notify_email, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, 'new', ?, ?, ?, ?, ?)`,
			t.ProjectID, t.ParentID, t.Title, t.Description, t.Priority,
			t.OwnerID, due, remind, t.NotifyEmail, stamp, stamp)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if err := saveAssignees(ctx, tx, id, t.AssigneeIDs); err != nil {
			return err
		}
		if err := addEvent(ctx, tx, id, t.OwnerID, "created", ""); err != nil {
			return err
		}
		out, err = loadTask(ctx, tx, id)
		return err
	})
	return out, err
}

// saveAssignees replaces the assignee set of a task.
func saveAssignees(ctx context.Context, q dbtx, taskID int64, ids []int64) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM task_assignees WHERE task_id = ?`, taskID); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := q.ExecContext(ctx,
			`INSERT OR IGNORE INTO task_assignees (task_id, user_id) VALUES (?, ?)`,
			taskID, id); err != nil {
			return err
		}
	}
	return nil
}

// GetTask loads one task with its approvals.
func (s *Store) GetTask(ctx context.Context, id int64) (Task, error) {
	return loadTask(ctx, s.db, id)
}

func loadTask(ctx context.Context, q dbtx, id int64) (Task, error) {
	row := q.QueryRowContext(ctx, `SELECT `+taskColumns+` FROM tasks WHERE id = ?`, id)
	t, err := scanTask(row)
	if err != nil {
		return Task{}, err
	}
	t.Approvals, err = loadApprovals(ctx, q, id)
	if err != nil {
		return Task{}, err
	}
	t.AssigneeIDs, err = loadAssignees(ctx, q, id)
	if err != nil {
		return Task{}, err
	}
	return t, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanTask(row scanner) (Task, error) {
	var t Task
	var parent sql.NullInt64
	var notify int
	err := row.Scan(&t.ID, &t.ProjectID, &parent, &t.Title, &t.Description,
		&t.Priority, &t.OwnerID, &t.State, &t.DueDate, &t.RemindAt,
		&notify, &t.StartedAt, &t.DiscardedAt, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	if parent.Valid {
		t.ParentID = &parent.Int64
	}
	t.NotifyEmail = notify != 0
	return t, nil
}

func loadAssignees(ctx context.Context, q dbtx, taskID int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT user_id FROM task_assignees WHERE task_id = ? ORDER BY user_id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func loadApprovals(ctx context.Context, q dbtx, taskID int64) ([]Approval, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT task_id, user_id, created_at FROM approvals WHERE task_id = ? ORDER BY created_at`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Approval
	for rows.Next() {
		var a Approval
		if err := rows.Scan(&a.TaskID, &a.UserID, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Filter selects the rows for a list view.
type Filter struct {
	// View is one of open, all, mine, today, recent. Empty means open.
	View      string
	ProjectID *int64
	ParentID  *int64
	UserID    int64
	Today     string    // YYYY-MM-DD, defaults to today
	Now       time.Time // reference time for recent view; defaults to Today or now
}

// ListTasks returns tasks in display order: overdue, reminder reached,
// priority, due date, age.
func (s *Store) ListTasks(ctx context.Context, f Filter) ([]Task, error) {
	if f.Today == "" {
		f.Today = time.Now().Format(DateLayout)
	}
	if f.View == "recent" {
		return s.listRecent(ctx, f)
	}
	var where []string
	var args []any

	switch f.View {
	case "", "open":
		where = append(where, `state IN ('new','in_progress','done')`)
	case "all":
	case "mine":
		where = append(where, `state IN ('new','in_progress','done')`)
		where = append(where, `(owner_id = ? OR id IN (SELECT task_id FROM task_assignees WHERE user_id = ?))`)
		args = append(args, f.UserID, f.UserID)
	case "today":
		where = append(where, `state IN ('new','in_progress','done')`)
		where = append(where, `((due_date <> '' AND due_date <= ?) OR (remind_at <> '' AND remind_at <= ?))`)
		args = append(args, f.Today, f.Today)
	default:
		return nil, fmt.Errorf("%w: unknown view %q", ErrInvalid, f.View)
	}
	if f.ProjectID != nil {
		where = append(where, `project_id = ?`)
		args = append(args, *f.ProjectID)
	}
	if f.ParentID != nil {
		where = append(where, `parent_id = ?`)
		args = append(args, *f.ParentID)
	}

	query := `SELECT ` + taskColumns + ` FROM tasks`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, " AND ")
	}
	query += `
		ORDER BY
			CASE WHEN due_date <> '' AND due_date < ? THEN 0 ELSE 1 END,
			CASE WHEN remind_at <> '' AND remind_at <= ? AND (due_date = '' OR due_date >= ?) THEN 0 ELSE 1 END,
			priority ASC,
			CASE WHEN due_date = '' THEN 1 ELSE 0 END,
			due_date ASC,
			created_at ASC`
	args = append(args, f.Today, f.Today, f.Today)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Approvals, err = loadApprovals(ctx, s.db, out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].AssigneeIDs, err = loadAssignees(ctx, s.db, out[i].ID)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// DeleteTask removes a task and its children, approvals and events.
func (s *Store) DeleteTask(ctx context.Context, id int64) error {
	var children []int64
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM tasks WHERE parent_id = ?`, id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var child int64
		if err := rows.Scan(&child); err != nil {
			rows.Close()
			return err
		}
		children = append(children, child)
	}
	rows.Close()
	for _, child := range children {
		if err := s.DeleteTask(ctx, child); err != nil {
			return err
		}
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM events WHERE task_id = ?`, id)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM approvals WHERE task_id = ?`, id)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM task_assignees WHERE task_id = ?`, id)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return mustAffectOne(res)
}

func mustAffectOne(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// listRecent returns the jour fix view: first all tasks waiting for sign-off
// (state done, newest approval first), then tasks closed (accepted or
// discarded) within the last seven days, newest closing first.
func (s *Store) listRecent(ctx context.Context, f Filter) ([]Task, error) {
	now := f.Now
	if now.IsZero() && f.Today != "" {
		if parsed, err := time.Parse(DateLayout, f.Today); err == nil {
			now = parsed
		}
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.AddDate(0, 0, -7)

	where := []string{`state IN ('done','accepted','discarded')`}
	var args []any
	if f.ProjectID != nil {
		where = append(where, `project_id = ?`)
		args = append(args, *f.ProjectID)
	}
	if f.ParentID != nil {
		where = append(where, `parent_id = ?`)
		args = append(args, *f.ParentID)
	}
	query := `SELECT ` + taskColumns + ` FROM tasks WHERE ` + strings.Join(where, " AND ")
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		all = append(all, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range all {
		all[i].Approvals, err = loadApprovals(ctx, s.db, all[i].ID)
		if err != nil {
			return nil, err
		}
		all[i].AssigneeIDs, err = loadAssignees(ctx, s.db, all[i].ID)
		if err != nil {
			return nil, err
		}
	}

	var waiting, closed []Task
	for _, t := range all {
		switch t.State {
		case StateDone:
			waiting = append(waiting, t)
		case StateAccepted, StateDiscarded:
			stamp := closingTime(t)
			if !stamp.IsZero() && !stamp.Before(cutoff) {
				closed = append(closed, t)
			}
		}
	}
	slices.SortStableFunc(waiting, func(a, b Task) int {
		ta, tb := latestApproval(a), latestApproval(b)
		if !ta.Equal(tb) {
			if ta.After(tb) {
				return -1
			}
			return 1
		}
		if a.ID > b.ID {
			return -1
		}
		if a.ID < b.ID {
			return 1
		}
		return 0
	})
	slices.SortStableFunc(closed, func(a, b Task) int {
		ta, tb := closingTime(a), closingTime(b)
		if !ta.Equal(tb) {
			if ta.After(tb) {
				return -1
			}
			return 1
		}
		if a.ID > b.ID {
			return -1
		}
		if a.ID < b.ID {
			return 1
		}
		return 0
	})
	return append(waiting, closed...), nil
}

// latestApproval returns the newest approval timestamp among the counted
// assignees of a task.
func latestApproval(t Task) time.Time {
	counted := CountedApprovers(t, t.Approvals)
	var latest time.Time
	for _, a := range t.Approvals {
		if !slices.Contains(counted, a.UserID) {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339, a.CreatedAt); err == nil && parsed.After(latest) {
			latest = parsed
		}
	}
	return latest
}

// closingTime returns when a task left the open states: the newest approval
// for accepted tasks, discarded_at for discarded ones.
func closingTime(t Task) time.Time {
	switch t.State {
	case StateAccepted:
		return latestApproval(t)
	case StateDiscarded:
		if parsed, err := time.Parse(time.RFC3339, t.DiscardedAt); err == nil {
			return parsed
		}
	}
	return time.Time{}
}
