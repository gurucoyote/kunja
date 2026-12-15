package httpapi

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gurucoyote/kronach/internal/caldav"
	"github.com/gurucoyote/kronach/internal/tracker"
)

type fakeCalendarBackend struct {
	mu        sync.Mutex
	err       error
	calendars []caldav.Calendar
	events    []caldav.EventSummary
	foundUID  string

	lastCalendar    string
	lastStart       time.Time
	lastEnd         time.Time
	createdCalendar string
	createdParams   caldav.CreateParams
	updateCalendar  string
	updateUID       string
	updateParams    caldav.UpdateParams
	deletedCalendar string
	deletedUID      string
	findPrefix      string
}

func (f *fakeCalendarBackend) ListCalendars(context.Context) ([]caldav.Calendar, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.calendars, nil
}

func (f *fakeCalendarBackend) ListEvents(_ context.Context, calendarID string, start, end time.Time) ([]caldav.EventSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastCalendar = calendarID
	f.lastStart = start
	f.lastEnd = end
	if f.err != nil {
		return nil, f.err
	}
	return f.events, nil
}

func (f *fakeCalendarBackend) CreateEvent(_ context.Context, calendarID string, params caldav.CreateParams) (string, error) {
	f.createdCalendar = calendarID
	f.createdParams = params
	if f.err != nil {
		return "", f.err
	}
	return "uid-new", nil
}

func (f *fakeCalendarBackend) UpdateEvent(_ context.Context, calendarID, uid string, params caldav.UpdateParams) error {
	f.updateCalendar = calendarID
	f.updateUID = uid
	f.updateParams = params
	return f.err
}

func (f *fakeCalendarBackend) DeleteEvent(_ context.Context, calendarID, uid string) error {
	f.deletedCalendar = calendarID
	f.deletedUID = uid
	return f.err
}

func (f *fakeCalendarBackend) FindEventCalendar(_ context.Context, uidPrefix string) (string, string, error) {
	f.findPrefix = uidPrefix
	if f.err != nil {
		return "", "", f.err
	}
	calendar := f.updateCalendar
	if calendar == "" {
		calendar = "Privat"
	}
	return calendar, f.foundUID, nil
}

func newCalendarEnv(t *testing.T, backend CalendarBackend) (*webClient, *apiClient, *Server) {
	t.Helper()
	store, err := tracker.Open(filepath.Join(t.TempDir(), "cal.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	server := New(store)
	server.Now = func() time.Time { return time.Date(2026, 12, 15, 11, 0, 0, 0, time.Local) }
	server.Calendar = backend
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(server.Handler())
	t.Cleanup(srv.Close)
	client := &http.Client{Jar: jar}
	web := &webClient{t: t, base: srv.URL, client: client}
	api := &apiClient{t: t, base: srv.URL, client: client}
	api.setup()
	return web, api, server
}

func TestCalendarUnconfigured(t *testing.T) {
	web, api, _ := newCalendarEnv(t, nil)

	for _, path := range []string{"/api/calendar/calendars", "/api/calendar/events"} {
		resp, err := api.client.Get(api.base + path)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s = %d, want 503 (body %s)", path, resp.StatusCode, raw)
		}
		if !strings.Contains(string(raw), "not configured") {
			t.Fatalf("%s body = %s, want not configured message", path, raw)
		}
	}

	// Unauthenticated calendar API requests are 401, not 503.
	fresh := &http.Client{}
	req, _ := http.NewRequest(http.MethodGet, api.base+"/api/calendar/calendars", nil)
	resp, err := fresh.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated calendars = %d, want 401", resp.StatusCode)
	}

	// The web view renders an explicit unconfigured state, not an error page.
	status, body := web.get("/calendar")
	if status != 200 || !strings.Contains(body, "nicht konfiguriert") {
		t.Fatalf("calendar page status=%d body=%s", status, body)
	}
}

func TestCalendarAPI(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{
			{ID: "Privat", Name: "Privat", URL: "/cal/privat/"},
			{ID: "Arbeit", Name: "Arbeit", URL: "/cal/arbeit/"},
		},
		events: []caldav.EventSummary{
			{UID: "ev-1", Summary: "Zahnarzt", Start: "2026-12-16T10:00:00+01:00", End: "2026-12-16T11:00:00+01:00", Calendar: "Privat"},
		},
		foundUID: "ev-1",
	}
	_, api, _ := newCalendarEnv(t, backend)

	cals := api.do(http.MethodGet, "/api/calendar/calendars", nil, http.StatusOK)
	list := cals["list"].([]any)
	if len(list) != 2 || list[0].(map[string]any)["name"] != "Privat" {
		t.Fatalf("calendars = %v", cals)
	}

	// Default range: today through seven days ahead, local midnight bounds.
	events := api.do(http.MethodGet, "/api/calendar/events", nil, http.StatusOK)
	if got := len(events["list"].([]any)); got != 1 {
		t.Fatalf("events = %v", events)
	}
	if backend.lastCalendar != "Privat" {
		t.Fatalf("default calendar = %q, want Privat", backend.lastCalendar)
	}
	wantStart := time.Date(2026, 12, 15, 0, 0, 0, 0, time.Local)
	wantEnd := time.Date(2026, 12, 23, 0, 0, 0, 0, time.Local)
	if !backend.lastStart.Equal(wantStart) || !backend.lastEnd.Equal(wantEnd) {
		t.Fatalf("default range = %v..%v, want %v..%v", backend.lastStart, backend.lastEnd, wantStart, wantEnd)
	}

	api.do(http.MethodGet, "/api/calendar/events?from=2026-12-20&to=2026-12-21&calendar=Arbeit", nil, http.StatusOK)
	if backend.lastCalendar != "Arbeit" || backend.lastStart.Format("2006-01-02") != "2026-12-20" ||
		backend.lastEnd.Format("2006-01-02") != "2026-12-22" {
		t.Fatalf("explicit range = %q %v..%v", backend.lastCalendar, backend.lastStart, backend.lastEnd)
	}
	api.do(http.MethodGet, "/api/calendar/events?from=bad", nil, http.StatusBadRequest)

	created := api.do(http.MethodPost, "/api/calendar/events", map[string]any{
		"calendar": "Privat", "summary": "Essen", "description": "bei Pe",
		"location": "Küche", "start": "2026-12-16T18:00:00+01:00",
		"end": "2026-12-16T20:00:00+01:00",
	}, http.StatusCreated)
	if created["uid"] != "uid-new" {
		t.Fatalf("created = %v", created)
	}
	if backend.createdCalendar != "Privat" || backend.createdParams.Summary != "Essen" ||
		backend.createdParams.Location != "Küche" || backend.createdParams.AllDay {
		t.Fatalf("create params = %q %+v", backend.createdCalendar, backend.createdParams)
	}

	api.do(http.MethodPatch, "/api/calendar/events/ev-1", map[string]any{
		"summary": "Zahnarzt neu", "location": "Praxis",
		"start": "2026-12-17T09:30:00+01:00", "end": "2026-12-17T10:30:00+01:00",
	}, http.StatusOK)
	if backend.updateUID != "ev-1" || backend.updateParams.Summary == nil ||
		*backend.updateParams.Summary != "Zahnarzt neu" || backend.updateParams.Start == nil ||
		backend.updateParams.Start.Hour() != 9 {
		t.Fatalf("update = %q %+v", backend.updateUID, backend.updateParams)
	}

	api.do(http.MethodPatch, "/api/calendar/events/ev-1", map[string]any{
		"all_day": true, "start": "2026-12-18", "end": "2026-12-19",
	}, http.StatusOK)
	if backend.updateParams.AllDay == nil || !*backend.updateParams.AllDay {
		t.Fatalf("all-day update params = %+v", backend.updateParams)
	}

	api.do(http.MethodDelete, "/api/calendar/events/ev-1", nil, http.StatusNoContent)
	if backend.deletedUID != "ev-1" {
		t.Fatalf("deleted = %+v", backend)
	}
}

func TestCalendarWeb(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{
			{ID: "Privat", Name: "Privat", URL: "/cal/privat/"},
			{ID: "Arbeit", Name: "Arbeit", URL: "/cal/arbeit/"},
		},
		events: []caldav.EventSummary{
			{UID: "ev-1", Summary: "Zahnarzt", Start: "2026-12-16T10:00:00+01:00", End: "2026-12-16T11:00:00+01:00", Location: "Praxis", Calendar: "Privat"},
		},
	}
	web, _, _ := newCalendarEnv(t, backend)

	_, dash := web.get("/")
	if !strings.Contains(dash, `href="/calendar"`) {
		t.Errorf("dashboard missing link to /calendar")
	}

	status, body := web.get("/calendar")
	if status != 200 {
		t.Fatalf("GET /calendar = %d", status)
	}
	if strings.Count(body, "<h1") != 1 || !strings.Contains(body, "Kalender") {
		t.Errorf("calendar page missing single h1")
	}
	for _, want := range []string{"Privat", "Arbeit", "aria-current=", "2026-12-16", "Zahnarzt", "Termin speichern", "Abbrechen", `class="event-row"`} {
		if !strings.Contains(body, want) {
			t.Errorf("calendar page missing %q\n%s", want, body)
		}
	}
	if strings.Count(body, `class="event-row"`) != 1 {
		t.Errorf("event row count = %d, want 1", strings.Count(body, `class="event-row"`))
	}

	// Create through the native form.
	status, body = web.post("/calendar/events", map[string][]string{
		"calendar":    {"Privat"},
		"summary":     {"Essen"},
		"description": {"bei Pe"},
		"location":    {"Küche"},
		"date":        {"2026-12-17"},
		"start_time":  {"18:00"},
		"end_time":    {"20:00"},
		"all_day":     {""},
	})
	if status != 200 || !strings.Contains(body, "Termin gespeichert") {
		t.Fatalf("create form status=%d body=%s", status, body)
	}
	if backend.createdParams.Summary != "Essen" || backend.createdParams.Start.Hour() != 18 ||
		backend.createdParams.End.Hour() != 20 || backend.createdCalendar != "Privat" {
		t.Fatalf("created params = %q %+v", backend.createdCalendar, backend.createdParams)
	}

	// Edit page and update.
	status, body = web.get("/calendar/event?calendar=Privat&uid=ev-1")
	if status != 200 || !strings.Contains(body, "Zahnarzt") || !strings.Contains(body, `value="10:00"`) {
		t.Fatalf("edit page status=%d body=%s", status, body)
	}
	status, body = web.post("/calendar/event", map[string][]string{
		"calendar": {"Privat"}, "uid": {"ev-1"},
		"summary": {"Zahnarzt neu"}, "description": {""}, "location": {"Praxis"},
		"date": {"2026-12-17"}, "start_time": {"09:30"}, "end_time": {"10:30"},
		"all_day": {""},
	})
	if status != 200 || !strings.Contains(body, "Termin gespeichert") {
		t.Fatalf("update form status=%d body=%s", status, body)
	}
	if backend.updateParams.Summary == nil || *backend.updateParams.Summary != "Zahnarzt neu" {
		t.Fatalf("update params = %+v", backend.updateParams)
	}

	// Delete.
	status, _ = web.post("/calendar/event/delete", map[string][]string{
		"calendar": {"Privat"}, "uid": {"ev-1"},
	})
	if status != 200 || backend.deletedUID != "ev-1" {
		t.Fatalf("delete status=%d deleted=%q", status, backend.deletedUID)
	}
}
