package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gurucoyote/kronach/internal/caldav"
	"github.com/gurucoyote/kronach/internal/tracker"
)

const testBasePath = "/tasks/gc_und_bird"

func newBasePathWeb(t *testing.T, basePath string) (*webClient, *tracker.Store) {
	t.Helper()
	store, err := tracker.Open(filepath.Join(t.TempDir(), "basepath.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(store)
	s.BasePath = basePath
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &webClient{t: t, base: srv.URL, client: &http.Client{Jar: jar}}, store
}

func (c *webClient) rawRequest(method, path, contentType string, body io.Reader) (*http.Response, string) {
	c.t.Helper()
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := &http.Client{
		Jar:           c.client.Jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func TestBasePathServesOnlyUnderPrefix(t *testing.T) {
	c, _ := newBasePathWeb(t, testBasePath)

	for _, path := range []string{"/", "/healthz", "/api/me", "/login", "/static/app.css", "/manifest.webmanifest"} {
		resp, err := (&http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}).Get(c.base + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("unprefixed GET %s = %d, want 404", path, resp.StatusCode)
		}
	}

	resp, _ := c.rawRequest("GET", testBasePath, "", nil)
	if resp.StatusCode != http.StatusPermanentRedirect || resp.Header.Get("Location") != testBasePath+"/" {
		t.Fatalf("GET %s = %d Location=%q, want 308 %q", testBasePath, resp.StatusCode, resp.Header.Get("Location"), testBasePath+"/")
	}

	status, body := c.get(testBasePath + "/healthz")
	if status != http.StatusOK || !strings.Contains(body, `"status":"ok"`) {
		t.Fatalf("prefixed healthz = %d %s", status, body)
	}

	resp, _ = c.rawRequest("GET", testBasePath+"/", "", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != testBasePath+"/login" {
		t.Fatalf("unauthenticated dashboard = %d Location=%q, want 303 %q", resp.StatusCode, resp.Header.Get("Location"), testBasePath+"/login")
	}

	status, login := c.get(testBasePath + "/login")
	if status != http.StatusOK {
		t.Fatalf("prefixed login = %d", status)
	}
	for _, want := range []string{
		`action="` + testBasePath + `/login"`,
		`href="` + testBasePath + `/static/app.css"`,
		`href="` + testBasePath + `/manifest.webmanifest"`,
		`href="` + testBasePath + `/app-icon-192.png"`,
		`href="` + testBasePath + `/apple-touch-icon.png"`,
		`name="base-path" content="` + testBasePath + `/"`,
	} {
		if !strings.Contains(login, want) {
			t.Errorf("prefixed login page missing %q", want)
		}
	}
	for _, old := range []string{
		`action="/login"`,
		`href="/manifest.webmanifest"`,
		`href="/static/app.css"`,
	} {
		if strings.Contains(login, old) {
			t.Errorf("prefixed login page still contains unprefixed %q", old)
		}
	}

	setupResp, setupBody := c.rawRequest("POST", testBasePath+"/api/setup", "application/json",
		strings.NewReader(`{"name":"Martin","email":"martin@example.org","password":"start-passwort-1"}`))
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("prefixed setup = %d %s", setupResp.StatusCode, setupBody)
	}
	sessionPath := ""
	for _, cookie := range setupResp.Cookies() {
		if cookie.Name == SessionCookieName {
			sessionPath = cookie.Path
		}
	}
	if sessionPath != testBasePath {
		t.Fatalf("session cookie path = %q, want %q", sessionPath, testBasePath)
	}

	status, dash := c.post(testBasePath+"/login", url.Values{
		"email": {"martin@example.org"}, "password": {"start-passwort-1"},
	})
	if status != http.StatusOK || !strings.Contains(dash, "Alle") {
		t.Fatalf("web login under prefix = %d %s", status, dash)
	}

	api := &apiClient{t: t, base: c.base, client: c.client}
	api.do("POST", testBasePath+"/api/projects", map[string]any{"title": "Haushalt"}, http.StatusCreated)
	api.do("POST", testBasePath+"/api/tasks", map[string]any{
		"project_id": 1, "title": "Miete", "assignee_ids": []int{1},
	}, http.StatusCreated)

	status, dash = c.get(testBasePath + "/")
	if status != http.StatusOK {
		t.Fatalf("prefixed dashboard = %d", status)
	}
	for _, want := range []string{
		`action="` + testBasePath + `/logout"`,
		`action="` + testBasePath + `/tasks"`,
		`action="` + testBasePath + `/projects"`,
		`href="` + testBasePath + `/recent"`,
		`href="` + testBasePath + `/calendar"`,
		`href="` + testBasePath + `/tasks/1/menu"`,
		`data-detail="` + testBasePath + `/tasks/1"`,
		`src="` + testBasePath + `/static/app.js"`,
		`value="` + testBasePath + `/"`,
		`href="` + testBasePath + `/?project=1"`,
	} {
		if !strings.Contains(dash, want) {
			t.Errorf("prefixed dashboard missing %q", want)
		}
	}
	for _, old := range []string{
		`href="/recent"`,
		`href="/calendar"`,
		`action="/logout"`,
		`href="/tasks/1`,
		`data-detail="/tasks/1"`,
		`src="/static/app.js"`,
	} {
		if strings.Contains(dash, old) {
			t.Errorf("prefixed dashboard still contains unprefixed %q", old)
		}
	}

	pages := []string{
		testBasePath + "/recent",
		testBasePath + "/calendar",
		testBasePath + "/tasks/1",
		testBasePath + "/tasks/1/edit",
		testBasePath + "/tasks/1/menu",
	}
	for _, path := range pages {
		status, body := c.get(path)
		if status != http.StatusOK {
			t.Errorf("GET %s = %d", path, status)
			continue
		}
		if !strings.Contains(body, `href="`+testBasePath+`/static/app.css"`) {
			t.Errorf("GET %s missing prefixed CSS link", path)
		}
		for _, old := range []string{
			`href="/static/`,
			`href="/manifest.webmanifest"`,
			`href="/calendar"`,
			`href="/recent"`,
			`href="/tasks/1`,
			`action="/logout"`,
		} {
			if strings.Contains(body, old) {
				t.Errorf("GET %s contains unprefixed %q", path, old)
			}
		}
	}

	quickResp, quickBody := c.rawRequest("POST", testBasePath+"/tasks", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"title": {"Formularaufgabe"}, "priority": {"2"}, "project_id": {"1"}}.Encode()))
	if quickResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("prefixed quick add = %d %s", quickResp.StatusCode, quickBody)
	}
	if loc := quickResp.Header.Get("Location"); !strings.HasPrefix(loc, testBasePath+"/?") {
		t.Fatalf("prefixed quick add Location = %q", loc)
	}
	projectPath := ""
	for _, cookie := range quickResp.Cookies() {
		if cookie.Name == projectCookie {
			projectPath = cookie.Path
		}
	}
	if projectPath != testBasePath {
		t.Fatalf("project cookie path = %q, want %q", projectPath, testBasePath)
	}
}

func TestBasePathManifestAndServiceWorker(t *testing.T) {
	c, _ := newBasePathWeb(t, testBasePath)

	manifestResp, manifestRaw := c.rawRequest("GET", testBasePath+"/manifest.webmanifest", "", nil)
	if manifestResp.StatusCode != http.StatusOK {
		t.Fatalf("prefixed manifest = %d %s", manifestResp.StatusCode, manifestRaw)
	}
	var manifest struct {
		ID       string `json:"id"`
		StartURL string `json:"start_url"`
		Scope    string `json:"scope"`
		Icons    []struct {
			Src string `json:"src"`
		} `json:"icons"`
	}
	if err := json.Unmarshal([]byte(manifestRaw), &manifest); err != nil {
		t.Fatalf("manifest JSON: %v\n%s", err, manifestRaw)
	}
	wantBase := testBasePath + "/"
	if manifest.ID != wantBase || manifest.StartURL != wantBase || manifest.Scope != wantBase {
		t.Fatalf("manifest id/start/scope = %q / %q / %q, want %q", manifest.ID, manifest.StartURL, manifest.Scope, wantBase)
	}
	if len(manifest.Icons) == 0 {
		t.Fatal("manifest has no icons")
	}
	for _, icon := range manifest.Icons {
		if !strings.HasPrefix(icon.Src, wantBase) {
			t.Errorf("manifest icon src = %q, want prefix %q", icon.Src, wantBase)
		}
	}

	swResp, sw := c.rawRequest("GET", testBasePath+"/sw.js", "", nil)
	if swResp.StatusCode != http.StatusOK {
		t.Fatalf("prefixed sw = %d %s", swResp.StatusCode, sw)
	}
	if got := swResp.Header.Get("Service-Worker-Allowed"); got != wantBase {
		t.Fatalf("Service-Worker-Allowed = %q, want %q", got, wantBase)
	}
	for _, want := range []string{
		`const BASE_PATH = "` + wantBase + `";`,
		`BASE_PATH + "/static/app.css"`,
		`BASE_PATH + "/manifest.webmanifest"`,
		`url.pathname.startsWith(BASE_PATH + "/static/")`,
	} {
		if !strings.Contains(sw, want) {
			t.Errorf("prefixed service worker missing %q\n%s", want, sw)
		}
	}
	for _, bad := range []string{"__BASE_PATH__", "__BUILD_HASH__"} {
		if strings.Contains(sw, bad) {
			t.Errorf("prefixed service worker still contains placeholder %q", bad)
		}
	}

	_, js := c.get(testBasePath + "/static/app.js")
	for _, want := range []string{
		`meta[name="base-path"]`,
		`register(basePath + "sw.js"`,
		`scope: basePath`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("prefixed app.js missing %q", want)
		}
	}
}

func TestBasePathCookieScopedLogout(t *testing.T) {
	c, _ := newBasePathWeb(t, testBasePath)
	api := &apiClient{t: t, base: c.base, client: c.client}
	api.do("POST", testBasePath+"/api/setup", map[string]any{
		"name": "Martin", "email": "martin@example.org", "password": "start-passwort-1",
	}, http.StatusCreated)

	resp, _ := c.rawRequest("POST", testBasePath+"/logout", "", nil)
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != testBasePath+"/login" {
		t.Fatalf("prefixed logout = %d Location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	clearPath := ""
	for _, cookie := range resp.Cookies() {
		if cookie.Name == SessionCookieName {
			clearPath = cookie.Path
		}
	}
	if clearPath != testBasePath {
		t.Fatalf("logout cookie path = %q, want %q", clearPath, testBasePath)
	}
}

func TestBasePathCalendarPagesUsePrefix(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{{ID: "Privat", Name: "Privat", URL: "/cal/privat/", Foreign: true}},
		events: []caldav.EventSummary{{
			UID: "ev-1", Summary: "Zahnarzt", Calendar: "Privat",
			Start: "2026-12-16T10:00:00+01:00", End: "2026-12-16T11:00:00+01:00",
		}},
		foundUID: "ev-1",
	}
	store, err := tracker.Open(filepath.Join(t.TempDir(), "basepath-cal.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	s := New(store)
	s.BasePath = testBasePath
	s.Calendar = backend
	s.Now = func() time.Time { return time.Date(2026, 12, 15, 11, 0, 0, 0, time.Local) }
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	web := &webClient{t: t, base: srv.URL, client: client}
	api := &apiClient{t: t, base: srv.URL, client: client}
	api.do("POST", testBasePath+"/api/setup", map[string]any{
		"name": "Martin", "email": "martin@example.org", "password": "start-passwort-1",
	}, http.StatusCreated)

	status, body := web.get(testBasePath + "/calendar")
	if status != http.StatusOK {
		t.Fatalf("prefixed calendar = %d %s", status, body)
	}
	for _, want := range []string{
		`action="` + testBasePath + `/calendar/events"`,
		`href="` + testBasePath + `/calendar/event?calendar=Privat&amp;uid=ev-1"`,
		`href="` + testBasePath + `/recent"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("prefixed calendar page missing %q", want)
		}
	}
	for _, bad := range []string{
		`action="/calendar/events"`,
		`href="/calendar/event?`,
		`href="/recent"`,
	} {
		if strings.Contains(body, bad) {
			t.Errorf("prefixed calendar page has unprefixed %q", bad)
		}
	}

	status, body = web.get(testBasePath + "/calendar/event?calendar=Privat&uid=ev-1")
	if status != http.StatusOK {
		t.Fatalf("prefixed event page = %d %s", status, body)
	}
	for _, want := range []string{
		`action="` + testBasePath + `/calendar/event"`,
		`action="` + testBasePath + `/calendar/event/delete"`,
		`href="` + testBasePath + `/calendar?calendar=Privat"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("prefixed event page missing %q", want)
		}
	}
	for _, bad := range []string{
		`action="/calendar/event"`,
		`action="/calendar/event/delete"`,
		`href="/calendar?`,
	} {
		if strings.Contains(body, bad) {
			t.Errorf("prefixed event page has unprefixed %q", bad)
		}
	}
}
