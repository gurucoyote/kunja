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
