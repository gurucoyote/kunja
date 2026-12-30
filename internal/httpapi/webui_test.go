package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/gurucoyote/kronach/internal/tracker"
)

type webClient struct {
	t      *testing.T
	base   string
	client *http.Client
}

func newWeb(t *testing.T) (*webClient, *tracker.Store) {
	t.Helper()
	store, err := tracker.Open(filepath.Join(t.TempDir(), "web.db"))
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
	return &webClient{t: t, base: srv.URL, client: &http.Client{Jar: jar}}, store
}

func (c *webClient) setup() {
	c.t.Helper()
	api := &apiClient{t: c.t, base: c.base, client: c.client}
	api.do("POST", "/api/setup", map[string]any{
		"name": "Martin", "email": "martin@example.org", "password": "start-passwort-1",
	}, 201)
	api.do("POST", "/api/users", map[string]any{
		"name": "Pe", "email": "pe@example.org", "password": "pe-passwort-123",
	}, 201)
}

func (c *webClient) get(path string) (int, string) {
	c.t.Helper()
	resp, err := c.client.Get(c.base + path)
	if err != nil {
		c.t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func (c *webClient) post(path string, form url.Values) (int, string) {
	c.t.Helper()
	resp, err := c.client.PostForm(c.base+path, form)
	if err != nil {
		c.t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func TestWebRequiresLogin(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := noRedirect.Get(c.base + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET / without session = %d, want 303", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/login" {
		t.Fatalf("redirect = %q, want /login", loc)
	}
	fresh := &webClient{t: t, base: c.base, client: &http.Client{}}
	status, body := fresh.get("/login")
	if status != 200 || !strings.Contains(body, `type="password"`) {
		t.Fatalf("login page status=%d body=%s", status, body)
	}
}

func TestWebLoginForm(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	logout := &webClient{t: t, base: c.base, client: &http.Client{}}
	jar, _ := cookiejar.New(nil)
	logout.client.Jar = jar
	status, body := logout.post("/login", url.Values{
		"email": {"martin@example.org"}, "password": {"wrong-password"},
	})
	if status != 200 || !strings.Contains(body, "E-Mail oder Passwort") {
		t.Fatalf("bad login status=%d body=%s", status, body)
	}
	status, _ = logout.post("/login", url.Values{
		"email": {"martin@example.org"}, "password": {"start-passwort-1"},
	})
	if status != 200 {
		t.Fatalf("login status=%d", status)
	}
	status, body = logout.get("/")
	if status != 200 || !strings.Contains(body, "Alle") {
		t.Fatalf("dashboard after login status=%d body=%s", status, body)
	}
}

func TestDashboardTabsRowsAndOrder(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	api := &apiClient{t: t, base: c.base, client: c.client}
	p1 := api.do("POST", "/api/projects", map[string]any{"title": "Haushalt"}, 201)
	p2 := api.do("POST", "/api/projects", map[string]any{"title": "Garten"}, 201)
	// Overdue, with description, two assignees, one approval already given.
	api.do("POST", "/api/tasks", map[string]any{
		"project_id": p1["id"], "title": "Miete", "description": "Konto prüfen",
		"due": "2026-12-10", "assignee_ids": []int{1, 2},
	}, 201)
	api.do("POST", "/api/tasks/1/start", nil, 200)
	api.do("POST", "/api/tasks/1/finish", nil, 200)
	api.do("POST", "/api/tasks", map[string]any{
		"project_id": p2["id"], "title": "Hecke", "assignee_ids": []int{1},
	}, 201)

	status, body := c.get("/")
	if status != 200 {
		t.Fatalf("GET / = %d", status)
	}
	if strings.Count(body, "<h1") != 1 {
		t.Fatalf("want exactly one h1, got %d", strings.Count(body, "<h1"))
	}
	for _, want := range []string{
		"Alle (2)", "Haushalt (1)", "Garten (1)",
		`aria-current="page"`,
		"Aufgaben",
		"add task",
		`aria-label="Überfällig: Miete, Details, wartet auf Pe"`,
		`aria-label="Hecke"`,
		"Details</a>",
		">Fertig<",
		"Bearbeiten",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing %q\n%s", want, body)
		}
	}
	// Overdue task comes before the other one.
	if strings.Index(body, "Miete") > strings.Index(body, "Hecke") {
		t.Errorf("overdue task not first")
	}

	// Project filter shows its own context and drops the project label.
	status, body = c.get("/?project=" + intID(p1["id"]))
	if status != 200 {
		t.Fatalf("project view = %d", status)
	}
	if !strings.Contains(body, "Haushalt") || strings.Contains(body, "Hecke") {
		t.Errorf("project filter did not filter: %s", body)
	}
	if strings.Contains(body, `<span class="project">Haushalt</span>`) {
		t.Errorf("project label shown inside project tab")
	}
}

func TestDashboardRowMenuStaysHiddenUntilActivated(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	api := &apiClient{t: t, base: c.base, client: c.client}
	p := api.do("POST", "/api/projects", map[string]any{"title": "Haushalt"}, 201)
	api.do("POST", "/api/tasks", map[string]any{"project_id": p["id"], "title": "Miete"}, 201)

	status, body := c.get("/")
	if status != 200 {
		t.Fatalf("GET / = %d", status)
	}
	if !strings.Contains(body, `<div class="row-menu" hidden>`) {
		t.Fatalf("row menu is not hidden in dashboard markup")
	}
	status, css := c.get("/static/app.css")
	if status != 200 {
		t.Fatalf("GET /static/app.css = %d", status)
	}
	hiddenRule := regexp.MustCompile(`(?s)\.row-menu\[hidden\]\s*\{[^}]*display:\s*none`)
	if !hiddenRule.MatchString(css) {
		t.Fatalf("app.css does not force display:none for hidden row menus; .row-menu display rule overrides the hidden attribute")
	}
}

func intID(v any) string { return itoa(int64(v.(float64))) }

func TestDashboardQuickAddAndFinish(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	api := &apiClient{t: t, base: c.base, client: c.client}
	p := api.do("POST", "/api/projects", map[string]any{"title": "Haushalt"}, 201)

	status, body := c.post("/tasks", url.Values{
		"title": {"Brot kaufen"}, "priority": {"1"}, "project_id": {intID(p["id"])},
	})
	if status != 200 || !strings.Contains(body, "Brot kaufen") {
		t.Fatalf("quick add status=%d body=%s", status, body)
	}
	if !strings.Contains(body, "Angelegt: Brot kaufen") {
		t.Errorf("missing status message after quick add")
	}
	// Finish from the dashboard for the current user (single assignee closes).
	status, body = c.post("/tasks/1/finish", nil)
	if status != 200 {
		t.Fatalf("finish status=%d body=%s", status, body)
	}
	if !strings.Contains(body, "Fertig: Brot kaufen") {
		t.Errorf("missing finish status message")
	}
	if strings.Contains(body, `aria-label="Brot kaufen"`) {
		t.Errorf("accepted task still on dashboard")
	}
	if !strings.Contains(body, "nichts offen") {
		t.Errorf("missing empty state")
	}
}

func TestDashboardProjectSelect(t *testing.T) {
	c, store := newWeb(t)
	c.setup()
	api := &apiClient{t: t, base: c.base, client: c.client}
	haushalt := api.do("POST", "/api/projects", map[string]any{"title": "Haushalt"}, 201)
	garten := api.do("POST", "/api/projects", map[string]any{"title": "Garten"}, 201)
	archiv := api.do("POST", "/api/projects", map[string]any{"title": "Archiv"}, 201)
	if err := store.SetProjectArchived(t.Context(), id(archiv["id"]), true); err != nil {
		t.Fatalf("archive project: %v", err)
	}
	haushaltID := id(haushalt["id"])
	gartenID := id(garten["id"])
	archivID := id(archiv["id"])

	status, body := c.get("/")
	if status != 200 {
		t.Fatalf("dashboard status = %d", status)
	}
	for _, want := range []string{
		`<label for="qproject">Projekt</label>`,
		`<select id="qproject" name="project_id" required>`,
		`<option value="` + strconv.FormatInt(gartenID, 10) + `" selected>Garten</option>`,
		`<option value="` + strconv.FormatInt(haushaltID, 10) + `">Haushalt</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard missing project select fragment %q", want)
		}
	}
	if strings.Contains(body, `<option value="`+strconv.FormatInt(archivID, 10)+`">Archiv</option>`) {
		t.Errorf("archived project appears in quick-add select")
	}
	if strings.Contains(body, `<input type="hidden" name="project_id"`) {
		t.Errorf("quick-add still has hidden project_id")
	}

	// A project tab preselects its project even when the cookie differs.
	status, body = c.get("/?project=" + strconv.FormatInt(haushaltID, 10))
	if status != 200 {
		t.Fatalf("project dashboard status = %d", status)
	}
	if !strings.Contains(body, `<option value="`+strconv.FormatInt(haushaltID, 10)+`" selected>Haushalt</option>`) {
		t.Errorf("project tab did not preselect Haushalt")
	}

	// Submitting the select creates the task in the chosen project and stores it as last used.
	status, body = c.post("/tasks", url.Values{
		"title": {"Blumen gießen"}, "priority": {"2"}, "project_id": {strconv.FormatInt(haushaltID, 10)},
	})
	if status != 200 || !strings.Contains(body, "Angelegt: Blumen gießen") {
		t.Fatalf("quick add selected project status=%d body=%s", status, body)
	}
	task := api.do("GET", "/api/tasks/1", nil, 200)
	if id(task["project_id"]) != haushaltID {
		t.Errorf("task project = %v, want %d", task["project_id"], haushaltID)
	}
	status, body = c.get("/")
	if status != 200 || !strings.Contains(body, `<option value="`+strconv.FormatInt(haushaltID, 10)+`" selected>Haushalt</option>`) {
		t.Errorf("last-used project was not preselected after quick add")
	}
}

func TestDashboardNoJSFallbackAndDetail(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	api := &apiClient{t: t, base: c.base, client: c.client}
	p := api.do("POST", "/api/projects", map[string]any{"title": "Haushalt"}, 201)
	api.do("POST", "/api/tasks", map[string]any{
		"project_id": p["id"], "title": "Miete", "description": "Konto prüfen",
		"priority": 1, "due": "2026-12-20", "remind": "2026-12-18",
		"assignee_ids": []int{1, 2},
	}, 201)
	api.do("POST", "/api/tasks/1/comments", map[string]any{"body": "Steht noch aus"}, 201)

	status, body := c.get("/tasks/1/menu")
	if status != 200 {
		t.Fatalf("menu page = %d", status)
	}
	for _, want := range []string{"Fertig", "Bearbeiten", "Details", "Löschen"} {
		if !strings.Contains(body, want) {
			t.Errorf("menu page missing %q", want)
		}
	}

	status, body = c.get("/tasks/1")
	if status != 200 {
		t.Fatalf("detail = %d", status)
	}
	for _, want := range []string{
		"<h1", "Miete", "Konto prüfen", "Hoch", "2026-12-20", "2026-12-18",
		"Martin", "Pe", "Steht noch aus", "Zurück", "Start", "Fertig",
		"Bearbeiten", "Verwerfen",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("detail missing %q\n%s", want, body)
		}
	}

	status, body = c.get("/tasks/1/edit")
	if status != 200 || !strings.Contains(body, `name="assignee_ids"`) {
		t.Fatalf("edit page status=%d body=%s", status, body)
	}
	status, body = c.post("/tasks/1/edit", url.Values{
		"title": {"Miete Dezember"}, "description": {"Konto prüfen"},
		"priority": {"2"}, "due": {"2026-12-21"}, "remind": {""},
		"owner_id": {"1"}, "assignee_ids": {"1", "2"}, "project_id": {intID(p["id"])},
		"notify_email": {"1"},
	})
	if status != 200 || !strings.Contains(body, "Miete Dezember") {
		t.Fatalf("edit post status=%d body=%s", status, body)
	}
	task := api.do("GET", "/api/tasks/1", nil, 200)
	if task["title"] != "Miete Dezember" || task["notify_email"] != true {
		t.Errorf("edit did not persist: %v", task)
	}

	status, body = c.post("/tasks/1/comments", url.Values{"body": {"Neuer Kommentar"}})
	if status != 200 || !strings.Contains(body, "Neuer Kommentar") {
		t.Fatalf("comment post status=%d body=%s", status, body)
	}
}

func TestWebNoKronachBranding(t *testing.T) {
	c, _ := newWeb(t)
	c.setup()
	api := &apiClient{t: t, base: c.base, client: c.client}
	p := api.do("POST", "/api/projects", map[string]any{"title": "Haushalt"}, 201)
	api.do("POST", "/api/tasks", map[string]any{"project_id": p["id"], "title": "Milch"}, 201)

	fresh := &webClient{t: t, base: c.base, client: &http.Client{}}
	loginStatus, loginBody := fresh.get("/login")
	if loginStatus != 200 || strings.Contains(strings.ToLower(loginBody), "kronach") {
		t.Fatalf("login page contains project name: status=%d", loginStatus)
	}
	for _, path := range []string{"/", "/recent", "/calendar", "/tasks/1", "/tasks/1/edit", "/tasks/1/menu"} {
		status, body := c.get(path)
		if status != 200 {
			t.Fatalf("GET %s = %d", path, status)
		}
		if strings.Contains(strings.ToLower(body), "kronach") {
			t.Fatalf("GET %s contains project name in UI", path)
		}
	}
}

func TestWebCreateProject(t *testing.T) {
	c, store := newWeb(t)
	c.setup()
	status, body := c.get("/")
	if status != 200 || !strings.Contains(body, "/projects") {
		t.Fatalf("dashboard missing project form: status=%d", status)
	}
	status, body = c.post("/projects", url.Values{"title": {"rpg"}})
	if status != 200 || !strings.Contains(body, "rpg (0)") {
		t.Fatalf("project creation status=%d body=%s", status, body)
	}
	projects, err := store.ListProjects(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 || projects[0].Title != "rpg" {
		t.Fatalf("projects = %+v", projects)
	}
	status, body = c.post("/projects", url.Values{"title": {"  "}})
	if status != 200 || !strings.Contains(body, "Projekttitel fehlt") {
		t.Fatalf("empty title status=%d body=%s", status, body)
	}
}

func TestRecentViewWeb(t *testing.T) {
	c, store := newWeb(t)
	c.setup()
	api := &apiClient{t: t, base: c.base, client: c.client}
	p := api.do("POST", "/api/projects", map[string]any{"title": "Haushalt"}, 201)

	waiting := api.do("POST", "/api/tasks", map[string]any{
		"project_id": p["id"], "title": "Miete", "assignee_ids": []int{1, 2},
	}, 201)
	api.do("POST", "/api/tasks/"+itoa(int64(waiting["id"].(float64)))+"/finish", nil, 200)

	accepted := api.do("POST", "/api/tasks", map[string]any{
		"project_id": p["id"], "title": "Hecke", "assignee_ids": []int{1},
	}, 201)
	api.do("POST", "/api/tasks/"+itoa(int64(accepted["id"].(float64)))+"/finish", nil, 200)

	discarded := api.do("POST", "/api/tasks", map[string]any{
		"project_id": p["id"], "title": "Altpapier", "assignee_ids": []int{1},
	}, 201)
	api.do("POST", "/api/tasks/"+itoa(int64(discarded["id"].(float64)))+"/discard",
		map[string]any{"reason": "weg"}, 200)

	old := api.do("POST", "/api/tasks", map[string]any{
		"project_id": p["id"], "title": "Uralt", "assignee_ids": []int{1},
	}, 201)
	oldID := int64(old["id"].(float64))
	api.do("POST", "/api/tasks/"+itoa(oldID)+"/finish", nil, 200)
	if _, err := store.DB().Exec(`UPDATE approvals SET created_at = ? WHERE task_id = ?`,
		"2020-01-01T00:00:00Z", oldID); err != nil {
		t.Fatal(err)
	}

	_, dash := c.get("/")
	if !strings.Contains(dash, `href="/recent"`) {
		t.Errorf("dashboard missing link to /recent")
	}

	status, body := c.get("/recent")
	if status != 200 {
		t.Fatalf("GET /recent = %d", status)
	}
	if strings.Count(body, "<h1") != 1 || !strings.Contains(body, "Kürzlich") {
		t.Errorf("recent page missing single h1")
	}
	for _, want := range []string{
		"Wartet auf Abzeichnung", "Kürzlich abgeschlossen",
		"fertig: Miete", "wartet auf Pe",
		"abgenommen: Hecke", "verworfen: Altpapier",
		`href="/tasks/`, "Haushalt",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("recent page missing %q\n%s", want, body)
		}
	}
	if strings.Contains(body, "Uralt") {
		t.Errorf("old closed task shown in recent view")
	}
	// One focusable element per row.
	rows := strings.Count(body, `class="task-row"`)
	if rows != 3 {
		t.Errorf("recent rows = %d, want 3", rows)
	}

	// Project filter.
	status, body = c.get("/recent?project=" + intID(p["id"]))
	if status != 200 || !strings.Contains(body, "Miete") {
		t.Fatalf("recent project filter status=%d", status)
	}

	// Empty view.
	empty, _ := newWeb(t)
	empty.setup()
	status, body = empty.get("/recent")
	if status != 200 || !strings.Contains(body, "nichts") {
		t.Fatalf("empty recent view status=%d body=%s", status, body)
	}
}
