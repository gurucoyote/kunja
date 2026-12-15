package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrackerClientTaskFlow(t *testing.T) {
	var lastMethod, lastPath, lastBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastMethod = r.Method
		lastPath = r.URL.RequestURI()
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth header = %q", r.Header.Get("Authorization"))
		}
		if r.Body != nil {
			var raw json.RawMessage
			_ = json.NewDecoder(r.Body).Decode(&raw)
			lastBody = string(raw)
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/login":
			_, _ = w.Write([]byte(`{"user":{"id":1,"name":"Martin","email":"m@example.org"},"token":"tok"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/projects":
			_, _ = w.Write([]byte(`[{"id":1,"title":"Haushalt"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/users":
			_, _ = w.Write([]byte(`[{"id":1,"name":"Martin","email":"m@example.org"},{"id":2,"name":"Pe","email":"pe@example.org"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks":
			_, _ = w.Write([]byte(`[{"id":5,"project_id":1,"title":"Milch kaufen","state":"new","priority":2,"assignee_ids":[2],"approvals_needed":[2],"approved_by":[]}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":6,"project_id":1,"title":"Neu","state":"new"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/tasks/5":
			_, _ = w.Write([]byte(`{"id":5,"project_id":1,"title":"Neu","state":"new"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/5/reject":
			_, _ = w.Write([]byte(`{"id":5,"project_id":1,"title":"Neu","state":"in_progress"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/tasks/5/comments":
			_, _ = w.Write([]byte(`{"status":"comment added"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/tasks/5/events":
			_, _ = w.Write([]byte(`[{"id":1,"task_id":5,"actor_id":1,"kind":"comment","reason":"siehe Mail","created_at":"2026-12-15T10:00:00Z"}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newTrackerClient(srv.URL, "tok")
	ctx := t.Context()

	token, err := c.login(ctx, "m@example.org", "secret")
	if err != nil || token != "tok" {
		t.Fatalf("login = %q, %v", token, err)
	}
	if !strings.Contains(lastBody, `"email":"m@example.org"`) {
		t.Fatalf("login body = %s", lastBody)
	}

	projects, err := c.projects(ctx, false)
	if err != nil || len(projects) != 1 || projects[0].Title != "Haushalt" {
		t.Fatalf("projects = %+v, %v", projects, err)
	}

	users, err := c.users(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("users = %+v, %v", users, err)
	}

	tasks, err := c.tasks(ctx, map[string]string{"view": "open"})
	if err != nil || len(tasks) != 1 || tasks[0].Title != "Milch kaufen" {
		t.Fatalf("tasks = %+v, %v", tasks, err)
	}
	if !strings.Contains(lastPath, "view=open") {
		t.Fatalf("tasks path = %q", lastPath)
	}

	created, err := c.createTask(ctx, map[string]any{"project_id": 1, "title": "Neu"})
	if err != nil || created.ID != 6 {
		t.Fatalf("created = %+v, %v", created, err)
	}

	updated, err := c.patchTask(ctx, 5, map[string]any{"title": "Neu"})
	if err != nil || updated.Title != "Neu" || lastMethod != http.MethodPatch {
		t.Fatalf("updated = %+v method=%s err=%v", updated, lastMethod, err)
	}

	rejected, err := c.action(ctx, 5, "reject", "nicht erledigt")
	if err != nil || rejected.State != "in_progress" {
		t.Fatalf("rejected = %+v, %v", rejected, err)
	}
	if !strings.Contains(lastBody, `"reason":"nicht erledigt"`) {
		t.Fatalf("reject body = %s", lastBody)
	}

	if err := c.addComment(ctx, 5, "siehe Mail"); err != nil {
		t.Fatal(err)
	}
	events, err := c.taskEvents(ctx, 5)
	if err != nil || len(events) != 1 || events[0].Kind != "comment" {
		t.Fatalf("events = %+v, %v", events, err)
	}
}

func TestTrackerClientErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid: title must not be empty"}`))
	}))
	defer srv.Close()
	c := newTrackerClient(srv.URL, "tok")
	if _, err := c.tasks(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "title must not be empty") {
		t.Fatalf("err = %v", err)
	}
}
