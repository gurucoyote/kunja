package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gurucoyote/kronach/internal/tracker"
)

type apiClient struct {
	t      *testing.T
	base   string
	client *http.Client
	user   map[string]any
}

func newAPI(t *testing.T) (*apiClient, *tracker.Store) {
	t.Helper()
	store, err := tracker.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(store).Handler())
	t.Cleanup(srv.Close)
	return &apiClient{t: t, base: srv.URL, client: &http.Client{Jar: jar}}, store
}

func (c *apiClient) do(method, path string, body any, wantStatus int) map[string]any {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			c.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		c.t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("%s %s = %d, want %d (body %s)", method, path, resp.StatusCode, wantStatus, raw)
	}
	out := map[string]any{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			// Arrays are not objects; wrap them for the caller.
			var list []any
			if err2 := json.Unmarshal(raw, &list); err2 == nil {
				return map[string]any{"list": list}
			}
			c.t.Fatalf("%s %s: response is not JSON: %s", method, path, raw)
		}
	}
	return out
}

func (c *apiClient) setup() {
	c.t.Helper()
	out := c.do(http.MethodPost, "/api/setup", map[string]any{
		"name": "Martin", "email": "martin@example.org", "password": "start-passwort-1",
	}, http.StatusCreated)
	c.user = out["user"].(map[string]any)
	if c.user["is_admin"] != true {
		c.t.Fatalf("first user is not admin: %v", c.user)
	}
}

func (c *apiClient) createUser(name, email, password string, admin bool) map[string]any {
	c.t.Helper()
	return c.do(http.MethodPost, "/api/users", map[string]any{
		"name": name, "email": email, "password": password, "is_admin": admin,
	}, http.StatusCreated)
}

func id(v any) int64 { return int64(v.(float64)) }

func TestSetupAndLogin(t *testing.T) {
	c, _ := newAPI(t)

	c.do(http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
	c.do(http.MethodPost, "/api/login", map[string]any{
		"email": "martin@example.org", "password": "start-passwort-1",
	}, http.StatusUnauthorized)

	c.setup()

	me := c.do(http.MethodGet, "/api/me", nil, http.StatusOK)
	if me["email"] != "martin@example.org" {
		t.Fatalf("me = %v", me)
	}

	// Setup must not run twice.
	c.do(http.MethodPost, "/api/setup", map[string]any{
		"name": "X", "email": "x@example.org", "password": "noch-ein-passwort",
	}, http.StatusConflict)

	// Wrong password.
	c.do(http.MethodPost, "/api/login", map[string]any{
		"email": "martin@example.org", "password": "falsch-falsch",
	}, http.StatusUnauthorized)

	// Logout ends the session.
	c.do(http.MethodPost, "/api/logout", nil, http.StatusOK)
	c.do(http.MethodGet, "/api/me", nil, http.StatusUnauthorized)

	// Login again.
	c.do(http.MethodPost, "/api/login", map[string]any{
		"email": "martin@example.org", "password": "start-passwort-1",
	}, http.StatusOK)
	c.do(http.MethodGet, "/api/me", nil, http.StatusOK)
}

func TestUserManagement(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()

	pe := c.createUser("Pe", "pe@example.org", "pe-passwort-123", false)
	users := c.do(http.MethodGet, "/api/users", nil, http.StatusOK)
	if len(users["list"].([]any)) != 2 {
		t.Fatalf("users = %v", users)
	}

	// A non-admin may not create users. Use a second client with Pe's cookie.
	peClient := &apiClient{t: t, base: c.base, client: &http.Client{Jar: mustJar(t)}}
	peClient.do(http.MethodPost, "/api/login", map[string]any{
		"email": "pe@example.org", "password": "pe-passwort-123",
	}, http.StatusOK)
	peClient.do(http.MethodPost, "/api/users", map[string]any{
		"name": "Fremd", "email": "fremd@example.org", "password": "fremd-passwort-1",
	}, http.StatusForbidden)

	// Pe may change her own password, not someone else's.
	peID := id(pe["id"])
	peClient.do(http.MethodPost, "/api/password", map[string]any{"password": "neues-passwort-1"}, http.StatusOK)
	peClient.do(http.MethodPost, "/api/users/"+itoa(id(c.user["id"]))+"/password",
		map[string]any{"password": "uebernahme-123"}, http.StatusForbidden)

	// Admin may reset a password.
	c.do(http.MethodPost, "/api/users/"+itoa(peID)+"/password",
		map[string]any{"password": "admin-reset-999"}, http.StatusOK)

	// The API token works without a cookie.
	tokenOut := c.do(http.MethodPost, "/api/token", nil, http.StatusOK)
	token := tokenOut["token"].(string)
	req, _ := http.NewRequest(http.MethodGet, c.base+"/api/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bearer request = %d", resp.StatusCode)
	}
}

func TestUserEdit(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()
	pe := c.createUser("Pe", "pe@example.org", "pe-passwort-123", false)
	peID := id(pe["id"])
	martinID := id(c.user["id"])

	// A non-admin may not edit users, even their own record.
	peClient := &apiClient{t: t, base: c.base, client: &http.Client{Jar: mustJar(t)}}
	peClient.do(http.MethodPost, "/api/login", map[string]any{
		"email": "pe@example.org", "password": "pe-passwort-123",
	}, http.StatusOK)
	peClient.do(http.MethodPatch, "/api/users/"+itoa(peID),
		map[string]any{"name": "Pe Neu"}, http.StatusForbidden)

	// A partial update changes only the supplied fields.
	updated := c.do(http.MethodPatch, "/api/users/"+itoa(peID),
		map[string]any{"name": "Pe Neu"}, http.StatusOK)
	if updated["name"] != "Pe Neu" || updated["email"] != "pe@example.org" || updated["is_admin"] != false {
		t.Fatalf("partial update = %v", updated)
	}

	// Email is normalized; promoting to admin works and the name is kept.
	updated = c.do(http.MethodPatch, "/api/users/"+itoa(peID),
		map[string]any{"email": " Pe.Neu@Example.ORG ", "is_admin": true}, http.StatusOK)
	if updated["email"] != "pe.neu@example.org" || updated["name"] != "Pe Neu" || updated["is_admin"] != true {
		t.Fatalf("email/admin update = %v", updated)
	}
	newClient := &apiClient{t: t, base: c.base, client: &http.Client{Jar: mustJar(t)}}
	newClient.do(http.MethodPost, "/api/login", map[string]any{
		"email": "pe.neu@example.org", "password": "pe-passwort-123",
	}, http.StatusOK)

	// Duplicate email is rejected and leaves the address unchanged.
	dup := c.do(http.MethodPatch, "/api/users/"+itoa(peID),
		map[string]any{"email": "martin@example.org"}, http.StatusBadRequest)
	if msg, _ := dup["error"].(string); !strings.Contains(msg, "email already in use") {
		t.Fatalf("duplicate email error = %v", dup)
	}
	users := c.do(http.MethodGet, "/api/users", nil, http.StatusOK)
	list := users["list"].([]any)
	for _, raw := range list {
		u := raw.(map[string]any)
		if id(u["id"]) == peID && u["email"] != "pe.neu@example.org" {
			t.Fatalf("email changed after rejected update: %v", u)
		}
	}

	// Empty update and unknown user are rejected.
	c.do(http.MethodPatch, "/api/users/"+itoa(peID), map[string]any{}, http.StatusBadRequest)
	c.do(http.MethodPatch, "/api/users/99999", map[string]any{"name": "Niemand"}, http.StatusNotFound)

	// An admin may demote another admin, but the last admin cannot be demoted.
	c.do(http.MethodPatch, "/api/users/"+itoa(peID), map[string]any{"is_admin": false}, http.StatusOK)
	last := c.do(http.MethodPatch, "/api/users/"+itoa(martinID), map[string]any{"is_admin": false}, http.StatusBadRequest)
	if msg, _ := last["error"].(string); !strings.Contains(msg, "last admin") {
		t.Fatalf("last admin error = %v", last)
	}
	me := c.do(http.MethodGet, "/api/me", nil, http.StatusOK)
	if me["is_admin"] != true {
		t.Fatalf("last admin lost role: %v", me)
	}

	// Editing requires authentication.
	req, _ := http.NewRequest(http.MethodPatch, c.base+"/api/users/"+itoa(peID), bytes.NewReader([]byte(`{"name":"X"}`)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated edit = %d", resp.StatusCode)
	}
}

func mustJar(t *testing.T) http.CookieJar {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return jar
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func TestTaskLifecycleOverHTTP(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()

	pe := c.createUser("Pe", "pe@example.org", "pe-passwort-123", false)
	peID := id(pe["id"])
	martinID := id(c.user["id"])

	project := c.do(http.MethodPost, "/api/projects", map[string]any{"title": "Haushalt"}, http.StatusCreated)
	projectID := id(project["id"])

	task := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Müll rausbringen",
		"due": "2026-12-15", "priority": 1, "assignee_ids": []any{martinID, peID},
	}, http.StatusCreated)
	if task["state"] != "new" {
		t.Fatalf("new task state = %v", task["state"])
	}
	taskID := id(task["id"])

	started := c.do(http.MethodPost, "/api/tasks/"+itoa(taskID)+"/start", nil, http.StatusOK)
	if started["state"] != "in_progress" {
		t.Fatalf("after start = %v", started["state"])
	}

	// PATCH must not move the state, even if a state field is sent.
	patched := c.do(http.MethodPatch, "/api/tasks/"+itoa(taskID), map[string]any{
		"title": "Müll rausbringen (altpapier)", "state": "accepted",
	}, http.StatusOK)
	if patched["state"] != "in_progress" {
		t.Fatalf("PATCH changed state to %v", patched["state"])
	}

	// Owner finishes first: still waiting for Pe.
	done := c.do(http.MethodPost, "/api/tasks/"+itoa(taskID)+"/finish", nil, http.StatusOK)
	if done["state"] != "done" {
		t.Fatalf("after one finish = %v", done["state"])
	}

	// Pe finishes: accepted.
	peClient := &apiClient{t: t, base: c.base, client: &http.Client{Jar: mustJar(t)}}
	peClient.do(http.MethodPost, "/api/login", map[string]any{
		"email": "pe@example.org", "password": "pe-passwort-123",
	}, http.StatusOK)
	accepted := peClient.do(http.MethodPost, "/api/tasks/"+itoa(taskID)+"/finish", nil, http.StatusOK)
	if accepted["state"] != "accepted" {
		t.Fatalf("after both finishes = %v", accepted["state"])
	}

	// The task is gone from the open view.
	open := c.do(http.MethodGet, "/api/tasks?view=open", nil, http.StatusOK)
	if len(open["list"].([]any)) != 0 {
		t.Fatalf("open view still contains %v", open["list"])
	}

	// Reopen puts it back to work and clears approvals.
	reopened := c.do(http.MethodPost, "/api/tasks/"+itoa(taskID)+"/reopen", nil, http.StatusOK)
	if reopened["state"] != "in_progress" {
		t.Fatalf("after reopen = %v", reopened["state"])
	}
	if got := reopened["approved_by"].([]any); len(got) != 0 {
		t.Fatalf("approvals after reopen = %v", got)
	}

	// History records the path.
	events := c.do(http.MethodGet, "/api/tasks/"+itoa(taskID)+"/events", nil, http.StatusOK)
	if len(events["list"].([]any)) < 6 {
		t.Fatalf("events too short: %v", events["list"])
	}
}

func TestRejectNeedsReasonAndChildBlock(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()

	pe := c.createUser("Pe", "pe@example.org", "pe-passwort-123", false)
	peID := id(pe["id"])
	martinID := id(c.user["id"])
	project := c.do(http.MethodPost, "/api/projects", map[string]any{"title": "Umzug"}, http.StatusCreated)
	projectID := id(project["id"])

	parent := c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Umzug", "assignee_ids": []any{martinID, peID},
	}, http.StatusCreated)
	parentID := id(parent["id"])
	c.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Kisten", "parent_id": parentID, "assignee_ids": []any{martinID, peID},
	}, http.StatusCreated)

	c.do(http.MethodPost, "/api/tasks/"+itoa(parentID)+"/finish", nil, http.StatusOK)

	peClient := &apiClient{t: t, base: c.base, client: &http.Client{Jar: mustJar(t)}}
	peClient.do(http.MethodPost, "/api/login", map[string]any{
		"email": "pe@example.org", "password": "pe-passwort-123",
	}, http.StatusOK)
	peClient.do(http.MethodPost, "/api/tasks/"+itoa(parentID)+"/finish", nil, http.StatusConflict)

	// Reject without reason is a bad request.
	peClient.do(http.MethodPost, "/api/tasks/"+itoa(parentID)+"/reject", map[string]any{}, http.StatusBadRequest)
	rejected := peClient.do(http.MethodPost, "/api/tasks/"+itoa(parentID)+"/reject",
		map[string]any{"reason": "Kisten fehlen"}, http.StatusOK)
	if rejected["state"] != "in_progress" {
		t.Fatalf("after reject = %v", rejected["state"])
	}

	// Discounted tasks are gone from the open view.
	c.do(http.MethodPost, "/api/tasks/"+itoa(parentID)+"/discard",
		map[string]any{"reason": "anderweitig erledigt"}, http.StatusOK)
	open := c.do(http.MethodGet, "/api/tasks?view=open", nil, http.StatusOK)
	for _, raw := range open["list"].([]any) {
		item := raw.(map[string]any)
		if id(item["id"]) == parentID {
			t.Fatal("discarded task still in open view")
		}
	}
}

func TestUnknownTaskIs404(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()
	c.do(http.MethodGet, "/api/tasks/999", nil, http.StatusNotFound)
	c.do(http.MethodPost, "/api/tasks/999/finish", nil, http.StatusNotFound)
	c.do(http.MethodGet, "/api/tasks/abc", nil, http.StatusBadRequest)
}
