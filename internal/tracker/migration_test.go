package tracker

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrationFromAssigneeColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	oldSchema := `
CREATE TABLE users (
	id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE, name TEXT NOT NULL,
	password_hash TEXT NOT NULL DEFAULT '', token_hash TEXT NOT NULL DEFAULT '',
	is_admin INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
CREATE TABLE projects (
	id INTEGER PRIMARY KEY, title TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
	archived INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
CREATE TABLE tasks (
	id INTEGER PRIMARY KEY, project_id INTEGER NOT NULL, parent_id INTEGER,
	title TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
	priority INTEGER NOT NULL DEFAULT 2, owner_id INTEGER NOT NULL,
	assignee_id INTEGER, state TEXT NOT NULL DEFAULT 'new',
	due_date TEXT NOT NULL DEFAULT '', remind_at TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL DEFAULT '', discarded_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE approvals (
	task_id INTEGER NOT NULL, user_id INTEGER NOT NULL, created_at TEXT NOT NULL,
	PRIMARY KEY (task_id, user_id));
CREATE TABLE events (
	id INTEGER PRIMARY KEY, task_id INTEGER NOT NULL, actor_id INTEGER NOT NULL,
	kind TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
`
	if _, err := db.Exec(oldSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO users (id,email,name,created_at) VALUES
		(1,'martin@example.org','Martin','2026-12-14T00:00:00Z'),
		(2,'pe@example.org','Pe','2026-12-14T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO projects (id,title,created_at) VALUES (1,'Haushalt','2026-12-14T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO tasks (id,project_id,title,owner_id,assignee_id,created_at,updated_at)
		VALUES (1,1,'Alt',1,2,'2026-12-14T00:00:00Z','2026-12-14T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open old db: %v", err)
	}
	defer store.Close()

	task, err := store.GetTask(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(task.AssigneeIDs) != 1 || task.AssigneeIDs[0] != 2 {
		t.Fatalf("migrated assignees = %v, want [2]", task.AssigneeIDs)
	}
	if task.NotifyEmail {
		t.Fatal("notify_email should default to false after migration")
	}

	rows, err := store.DB().Query(`PRAGMA table_info(tasks)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, pk int
		var name, typ string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if name == "assignee_id" {
			t.Fatal("assignee_id column still exists after migration")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
