package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gurucoyote/kronach/internal/tracker"
)

func (c *apiClient) raw(method, path string, body []byte, wantStatus int) []byte {
	c.t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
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
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	if resp.StatusCode != wantStatus {
		c.t.Fatalf("%s %s = %d, want %d (body %s)", method, path, resp.StatusCode, wantStatus, raw)
	}
	return raw
}

func (c *apiClient) asUser(email, password string) *apiClient {
	c.t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		c.t.Fatal(err)
	}
	other := &apiClient{t: c.t, base: c.base, client: &http.Client{Jar: jar}}
	other.do(http.MethodPost, "/api/login", map[string]any{"email": email, "password": password}, http.StatusOK)
	return other
}

func newAPIWithBase(t *testing.T) (*apiClient, *tracker.Store) {
	t.Helper()
	store, err := tracker.Open(filepath.Join(t.TempDir(), "api.db"))
	if err != nil {
		t.Fatal(err)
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

func TestExportImportHTTPRoundTrip(t *testing.T) {
	src, _ := newAPI(t)
	src.setup()
	src.createUser("Pe", "pe@example.org", "pe-passwort-1", false)
	project := src.do(http.MethodPost, "/api/projects", map[string]any{"title": "Haushalt"}, http.StatusCreated)
	projectID := id(project["id"])
	task := src.do(http.MethodPost, "/api/tasks", map[string]any{
		"project_id": projectID, "title": "Milch kaufen", "assignee_ids": []int64{1, 2},
	}, http.StatusCreated)
	taskID := id(task["id"])
	src.do(http.MethodPost, fmt.Sprintf("/api/tasks/%d/start", taskID), nil, http.StatusOK)
	src.do(http.MethodPost, fmt.Sprintf("/api/tasks/%d/comments", taskID), map[string]any{"body": "Notiz"}, http.StatusCreated)

	// Non-admin cannot export or import.
	pe := src.asUser("pe@example.org", "pe-passwort-1")
	pe.raw(http.MethodGet, "/api/export", nil, http.StatusForbidden)
	pe.raw(http.MethodPost, "/api/import", []byte(`{}`), http.StatusForbidden)

	rawExport := src.raw(http.MethodGet, "/api/export", nil, http.StatusOK)
	var dump tracker.Dump
	if err := json.Unmarshal(rawExport, &dump); err != nil {
		t.Fatalf("export is not a tracker dump: %v", err)
	}
	if dump.FormatVersion != tracker.ExportFormatVersion || len(dump.Users) != 2 ||
		len(dump.Projects) != 1 || len(dump.Tasks) != 1 || len(dump.TaskAssignees) != 2 ||
		len(dump.Events) == 0 {
		t.Fatalf("unexpected export counts: %+v", dump.Counts())
	}
	if !bytes.Contains(rawExport, []byte(`"password_hash"`)) || !bytes.Contains(rawExport, []byte(`"token_hash"`)) {
		t.Fatal("export must contain password and token hashes for a complete dump")
	}

	// Second instance: setup its own admin, then replace everything.
	target, targetStore := newAPIWithBase(t)
	target.setup()
	target.do(http.MethodPost, "/api/projects", map[string]any{"title": "Weg damit"}, http.StatusCreated)
	importRaw := target.raw(http.MethodPost, "/api/import", rawExport, http.StatusOK)
	var result struct {
		Status string             `json:"status"`
		Counts tracker.DumpCounts `json:"counts"`
	}
	if err := json.Unmarshal(importRaw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "imported" || result.Counts.Users != 2 || result.Counts.Tasks != 1 {
		t.Fatalf("import result = %s", importRaw)
	}

	// The importing session belonged to the old database and is gone; the
	// restored credentials work and the old target data is replaced.
	target.raw(http.MethodGet, "/api/me", nil, http.StatusUnauthorized)
	restored := target.asUser("martin@example.org", "start-passwort-1")
	projects := restored.do(http.MethodGet, "/api/projects", nil, http.StatusOK)
	list := projects["list"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["title"] != "Haushalt" {
		t.Fatalf("restored projects = %v", list)
	}
	tasks := restored.do(http.MethodGet, "/api/tasks?view=all", nil, http.StatusOK)
	if len(tasks["list"].([]any)) != 1 {
		t.Fatalf("restored tasks = %v", tasks)
	}
	got, err := targetStore.ExportDump(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Users) != 2 || len(got.Tasks) != 1 || len(got.Projects) != 1 {
		t.Fatalf("target dump after import = %+v", got.Counts())
	}
}

func TestImportHTTPRejectsInvalidFileWithoutChangingData(t *testing.T) {
	c, _ := newAPI(t)
	c.setup()
	c.do(http.MethodPost, "/api/projects", map[string]any{"title": "Bleibt"}, http.StatusCreated)
	rawExport := c.raw(http.MethodGet, "/api/export", nil, http.StatusOK)

	var dump tracker.Dump
	if err := json.Unmarshal(rawExport, &dump); err != nil {
		t.Fatal(err)
	}
	dump.Tasks = []tracker.DumpTask{{
		ID: 1, ProjectID: 999, Title: "Kaputt", Priority: 2, OwnerID: 1,
		State: "new", CreatedAt: "2026-12-15T10:00:00Z", UpdatedAt: "2026-12-15T10:00:00Z",
	}}
	broken, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	body := c.raw(http.MethodPost, "/api/import", broken, http.StatusBadRequest)
	if !strings.Contains(string(body), "unknown project_id") {
		t.Fatalf("validation error body = %s", body)
	}

	// Malformed JSON and unknown fields are also rejected as bad requests.
	c.raw(http.MethodPost, "/api/import", []byte(`{"format_version":1`), http.StatusBadRequest)
	c.raw(http.MethodPost, "/api/import", []byte(`{"format_version":1,"unknown":true}`), http.StatusBadRequest)
	c.raw(http.MethodPost, "/api/import", append(append([]byte{}, rawExport...), []byte(`{}`)...), http.StatusBadRequest)

	projects := c.do(http.MethodGet, "/api/projects", nil, http.StatusOK)
	if len(projects["list"].([]any)) != 1 {
		t.Fatalf("failed import changed existing projects: %v", projects)
	}
	if me := c.do(http.MethodGet, "/api/me", nil, http.StatusOK); me["email"] != "martin@example.org" {
		t.Fatalf("failed import changed session: %v", me)
	}
}

func TestExportImportRequireAuth(t *testing.T) {
	c, _ := newAPI(t)
	c.raw(http.MethodGet, "/api/export", nil, http.StatusUnauthorized)
	c.raw(http.MethodPost, "/api/import", []byte(`{}`), http.StatusUnauthorized)
}
