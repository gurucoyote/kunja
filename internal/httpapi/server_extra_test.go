package httpapi

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
)

func TestBearerHeaderMustHavePrefixAndToken(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()

	tokenOut := c.do(http.MethodPost, "/api/token", nil, http.StatusOK)
	token := tokenOut["token"].(string)

	for _, header := range []string{"Bearer", "Bearer ", "Bearer" + token, "BearerX" + token, "Token " + token} {
		req, err := http.NewRequest(http.MethodGet, c.base+"/api/me", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", header)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("Authorization %q = %d, want 401", header, resp.StatusCode)
		}
	}

	req, err := http.NewRequest(http.MethodGet, c.base+"/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("valid bearer = %d, want 200", resp.StatusCode)
	}
}

func TestProjectArchiveAndViews(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()

	project := c.do(http.MethodPost, "/api/projects", map[string]any{"title": "Archiv"}, http.StatusCreated)
	projectID := id(project["id"])

	task := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Alt", "due": "2020-01-01",
	}, http.StatusCreated)
	if task["state"] != "new" {
		t.Fatalf("state = %v", task["state"])
	}

	today := c.do(http.MethodGet, "/api/tasks?view=today", nil, http.StatusOK)
	if got := len(today["list"].([]any)); got != 1 {
		t.Fatalf("today view has %d tasks, want 1", got)
	}
	all := c.do(http.MethodGet, "/api/tasks?view=all", nil, http.StatusOK)
	if got := len(all["list"].([]any)); got != 1 {
		t.Fatalf("all view has %d tasks, want 1", got)
	}
	mine := c.do(http.MethodGet, "/api/tasks?view=mine", nil, http.StatusOK)
	if got := len(mine["list"].([]any)); got != 1 {
		t.Fatalf("mine view has %d tasks, want 1", got)
	}

	c.do(http.MethodPatch, "/api/projects/"+itoa(projectID), map[string]any{"archived": true}, http.StatusOK)
	visible := c.do(http.MethodGet, "/api/projects", nil, http.StatusOK)
	if got := len(visible["list"].([]any)); got != 0 {
		t.Fatalf("projects after archive = %d, want 0", got)
	}
	archived := c.do(http.MethodGet, "/api/projects?archived=1", nil, http.StatusOK)
	if got := len(archived["list"].([]any)); got != 1 {
		t.Fatalf("archived projects = %d, want 1", got)
	}
}

func TestCommentDeleteAndBadJSON(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()

	project := c.do(http.MethodPost, "/api/projects", map[string]any{"title": "P"}, http.StatusCreated)
	task := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": id(project["id"]), "title": "T",
	}, http.StatusCreated)
	taskID := id(task["id"])

	c.do(http.MethodPost, "/api/tasks/"+itoa(taskID)+"/comments", map[string]any{"body": "hallo"}, http.StatusCreated)
	events := c.do(http.MethodGet, "/api/tasks/"+itoa(taskID)+"/events", nil, http.StatusOK)
	list := events["list"].([]any)
	last := list[len(list)-1].(map[string]any)
	if last["kind"] != "comment" || last["reason"] != "hallo" {
		t.Fatalf("last event = %v, want comment", last)
	}

	req, err := http.NewRequest(http.MethodPost, c.base+"/api/tasks", bytes.NewBufferString("{kaputt"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("broken JSON = %d, want 400", resp.StatusCode)
	}

	c.do(http.MethodDelete, "/api/tasks/"+itoa(taskID), nil, http.StatusNoContent)
	c.do(http.MethodGet, "/api/tasks/"+itoa(taskID), nil, http.StatusNotFound)

	req, err = http.NewRequest(http.MethodGet, c.base+"/api/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.Repeat("x", 10))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unknown bearer token = %d, want 401", resp.StatusCode)
	}
}

func TestSingleAndMultipleAssignees(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()

	pe := c.createUser("Pe", "pe@example.org", "pe-passwort-123", false)
	peID := id(pe["id"])
	martinID := id(c.user["id"])
	project := c.do(http.MethodPost, "/api/projects", map[string]any{"title": "Todo"}, http.StatusCreated)
	projectID := id(project["id"])

	// Only Martin assigned: Martin alone closes it.
	own := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Eigene Todo", "assignee_ids": []any{martinID},
	}, http.StatusCreated)
	if own["state"] != "new" {
		t.Fatalf("state = %v", own["state"])
	}
	if got := own["approvals_needed"].([]any); len(got) != 1 || id(got[0]) != martinID {
		t.Fatalf("approvals_needed = %v, want [%d]", got, martinID)
	}
	closed := c.do(http.MethodPost, "/api/tasks/"+itoa(id(own["id"]))+"/finish", nil, http.StatusOK)
	if closed["state"] != "accepted" {
		t.Fatalf("single assignee after finish = %v, want accepted", closed["state"])
	}

	// Both assigned: one finish is done, the second is accepted.
	shared := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Gemeinsam", "assignee_ids": []any{martinID, peID},
	}, http.StatusCreated)
	sharedID := id(shared["id"])
	first := c.do(http.MethodPost, "/api/tasks/"+itoa(sharedID)+"/finish", nil, http.StatusOK)
	if first["state"] != "done" {
		t.Fatalf("after first finish = %v, want done", first["state"])
	}
	peClient := &apiClient{t: t, base: c.base, client: &http.Client{Jar: mustJar(t)}}
	peClient.do(http.MethodPost, "/api/login", map[string]any{
		"email": "pe@example.org", "password": "pe-passwort-123",
	}, http.StatusOK)
	second := peClient.do(http.MethodPost, "/api/tasks/"+itoa(sharedID)+"/finish", nil, http.StatusOK)
	if second["state"] != "accepted" {
		t.Fatalf("after both finishes = %v, want accepted", second["state"])
	}

	// No assignees: finishing is rejected.
	none := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Niemand", "assignee_ids": []any{},
	}, http.StatusCreated)
	if got := none["assignee_ids"].([]any); len(got) != 0 {
		t.Fatalf("assignee_ids = %v, want []", got)
	}
	c.do(http.MethodPost, "/api/tasks/"+itoa(id(none["id"]))+"/finish", nil, http.StatusConflict)

	// Omitted assignee_ids defaults to the creator.
	def := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Default",
	}, http.StatusCreated)
	if got := def["assignee_ids"].([]any); len(got) != 1 || id(got[0]) != martinID {
		t.Fatalf("default assignee_ids = %v, want [%d]", got, martinID)
	}
}

func TestRecentViewAPI(t *testing.T) {
	c, store := newAPI(t)
	c.setup()
	pe := c.createUser("Pe", "pe@example.org", "pe-passwort-123", false)

	project := c.do(http.MethodPost, "/api/projects", map[string]any{"title": "Haushalt"}, http.StatusCreated)
	projectID := id(project["id"])
	waiting := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Wartet", "assignee_ids": []int64{1, id(pe["id"])},
	}, http.StatusCreated)
	c.do(http.MethodPost, "/api/tasks/"+itoa(id(waiting["id"]))+"/finish", nil, http.StatusOK)

	closed := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Fertig", "assignee_ids": []int{1},
	}, http.StatusCreated)
	closedID := id(closed["id"])
	c.do(http.MethodPost, "/api/tasks/"+itoa(closedID)+"/finish", nil, http.StatusOK)

	old := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Alt", "assignee_ids": []int{1},
	}, http.StatusCreated)
	oldID := id(old["id"])
	c.do(http.MethodPost, "/api/tasks/"+itoa(oldID)+"/finish", nil, http.StatusOK)
	if _, err := store.DB().Exec(`UPDATE approvals SET created_at = ? WHERE task_id = ?`,
		"2020-01-01T00:00:00Z", oldID); err != nil {
		t.Fatal(err)
	}

	recent := c.do(http.MethodGet, "/api/tasks?view=recent", nil, http.StatusOK)
	list := recent["list"].([]any)
	if len(list) != 2 {
		t.Fatalf("recent = %v, want 2 tasks", list)
	}
	first := list[0].(map[string]any)
	second := list[1].(map[string]any)
	if first["title"] != "Wartet" || first["state"] != "done" {
		t.Fatalf("first = %v, want waiting done task", first)
	}
	if second["title"] != "Fertig" || second["state"] != "accepted" {
		t.Fatalf("second = %v, want accepted task", second)
	}

	other := c.do(http.MethodPost, "/api/projects", map[string]any{"title": "Garten"}, http.StatusCreated)
	filtered := c.do(http.MethodGet, "/api/tasks?view=recent&project="+itoa(id(other["id"])), nil, http.StatusOK)
	if got := len(filtered["list"].([]any)); got != 0 {
		t.Fatalf("recent project filter = %d tasks, want 0", got)
	}
}
