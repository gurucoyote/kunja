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
	// eventsByCalendar overrides events per calendar when non-nil.
	eventsByCalendar map[string][]caldav.EventSummary
	foundUID         string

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
	sharingCalls    int
}

func (f *fakeCalendarBackend) ListCalendars(context.Context) ([]caldav.Calendar, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.calendars, nil
}

func (f *fakeCalendarBackend) ListCalendarsWithSharing(context.Context) ([]caldav.Calendar, error) {
	f.mu.Lock()
	f.sharingCalls++
	f.mu.Unlock()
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
	if f.eventsByCalendar != nil {
		return f.eventsByCalendar[calendarID], nil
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
	api.createUser("Pe", "pe@example.org", "pe-passwort-123", false)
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
			{ID: "Privat", Name: "Privat", URL: "/cal/privat/", Owner: "Martin Example", Shares: []caldav.Share{{Email: "alice@example.org", Name: "Alice Example", Access: "read-write", Accepted: true}}},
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
	first := list[0].(map[string]any)
	if first["owner"] != "Martin Example" {
		t.Errorf("calendar owner in API = %v, want Martin Example", first["owner"])
	}
	shares, ok := first["shares"].([]any)
	if !ok || len(shares) != 1 {
		t.Fatalf("calendar shares in API = %v", first["shares"])
	}
	share := shares[0].(map[string]any)
	if share["email"] != "alice@example.org" || share["name"] != "Alice Example" || share["access"] != "read-write" || share["accepted"] != true {
		t.Errorf("share JSON = %v", share)
	}
	if backend.sharingCalls == 0 {
		t.Errorf("calendar list API did not read sharing metadata")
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

func TestCalendarSharedMultiView(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{
			{ID: "Leer", Name: "Leer", URL: "/cal/leer/", Owner: "Martin Example"},
			{ID: "Privat", Name: "Privat", URL: "/cal/privat/", Owner: "Martin Example"},
			{ID: "Familie", Name: "Familie", URL: "/cal/familie/", Owner: "Martin Example", Shares: []caldav.Share{{Email: "pe@example.org", Access: "read-write", Accepted: true}}},
			{ID: "Arbeit", Name: "Arbeit", URL: "/cal/arbeit/", Owner: "Petra Example", Foreign: true},
			{ID: "Pending", Name: "Pending", URL: "/cal/pending/", Owner: "Martin Example", Shares: []caldav.Share{{Email: "other@example.org", Access: "read", Accepted: false}}},
			{ID: "GeteiltLeer", Name: "GeteiltLeer", URL: "/cal/geteiltleer/", Owner: "Petra Example", Foreign: true},
		},
		eventsByCalendar: map[string][]caldav.EventSummary{
			"Privat":  {{UID: "p1", Summary: "Privattermin", Start: "2026-12-16T10:00:00+01:00", End: "2026-12-16T11:00:00+01:00"}},
			"Familie": {{UID: "f1", Summary: "Familietermin", Start: "2026-12-16T11:00:00+01:00", End: "2026-12-16T12:00:00+01:00"}},
			"Arbeit":  {{UID: "a1", Summary: "Arbeitstermin", Start: "2026-12-16T09:00:00+01:00", End: "2026-12-16T10:00:00+01:00"}},
			"Pending": {{UID: "n1", Summary: "Pendingtermin", Start: "2026-12-16T12:00:00+01:00", End: "2026-12-16T13:00:00+01:00"}},
		},
	}
	web, _, _ := newCalendarEnv(t, backend)

	status, body := web.get("/calendar")
	if status != 200 {
		t.Fatalf("GET /calendar = %d", status)
	}
	for _, want := range []string{
		`<span class="context">Alle geteilten</span>`,
		`href="/calendar?from=2026-12-15" aria-current="page">Alle geteilten</a>`,
		`<select id="c-calendar" name="calendar" required>`,
		`<input type="hidden" name="return" value="shared">`,
		`<input type="hidden" name="from" value="2026-12-15">`,
		`<option value="Familie" selected>Familie - Martin, geteilt (1)</option>`,
		`<option value="Privat">Privat - Martin</option>`,
		`<details class="more-calendars">`,
		`<summary>Weitere</summary>`,
		`<span class="calendar">Familie</span>`,
		`<span class="calendar">Arbeit</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("shared calendar page missing %q", want)
		}
	}
	if strings.Contains(body, "Privattermin") || strings.Contains(body, "Pendingtermin") {
		t.Errorf("non-shared calendar event appears in shared view")
	}
	if got := strings.Count(body, `class="event-row"`); got != 2 {
		t.Errorf("shared event row count = %d, want 2", got)
	}
	if strings.Index(body, "Arbeitstermin") > strings.Index(body, "Familietermin") {
		t.Errorf("shared events not sorted by time")
	}
	idxWeitere := strings.Index(body, "<summary>Weitere</summary>")
	idxPrivatTab := strings.Index(body, "calendar?calendar=Privat")
	idxFamilieTab := strings.Index(body, "calendar?calendar=Familie")
	idxArbeitTab := strings.Index(body, "calendar?calendar=Arbeit")
	idxLeerTab := strings.Index(body, "calendar?calendar=Leer")
	idxPendingTab := strings.Index(body, "calendar?calendar=Pending")
	idxGeteiltLeerTab := strings.Index(body, "calendar?calendar=GeteiltLeer")
	if idxWeitere < 0 || idxPrivatTab < 0 || idxFamilieTab < 0 || idxArbeitTab < 0 ||
		idxLeerTab < 0 || idxPendingTab < 0 || idxGeteiltLeerTab < 0 {
		t.Fatalf("missing calendar navigation links (weitere=%d privat=%d familie=%d arbeit=%d leer=%d pending=%d geteiltleer=%d)",
			idxWeitere, idxPrivatTab, idxFamilieTab, idxArbeitTab, idxLeerTab, idxPendingTab, idxGeteiltLeerTab)
	}
	for _, idx := range []int{idxPrivatTab, idxFamilieTab, idxArbeitTab, idxPendingTab} {
		if idx > idxWeitere {
			t.Errorf("calendar with events placed after Weitere")
		}
	}
	for _, idx := range []int{idxLeerTab, idxGeteiltLeerTab} {
		if idx < idxWeitere {
			t.Errorf("calendar without events placed before Weitere")
		}
	}
	if !(idxPrivatTab < idxFamilieTab && idxFamilieTab < idxArbeitTab && idxArbeitTab < idxPendingTab) {
		t.Errorf("event calendars did not keep calendar order")
	}

	// The new appointment form must be below the actual appointments.
	idxEvent := strings.Index(body, "Familietermin")
	idxForm := strings.Index(body, "<h2>Neuer Termin</h2>")
	idxLastDay := strings.LastIndex(body, `<section class="calendar-day">`)
	if idxEvent < 0 || idxForm < 0 || idxLastDay < 0 {
		t.Fatalf("missing event/form markers: event=%d form=%d day=%d", idxEvent, idxForm, idxLastDay)
	}
	if idxForm < idxLastDay || idxForm < idxEvent {
		t.Errorf("new appointment form is not below the events")
	}

	// A single calendar shows only its own events and hides the calendar label.
	status, body = web.get("/calendar?calendar=Privat")
	if status != 200 {
		t.Fatalf("GET /calendar?calendar=Privat = %d", status)
	}
	if !strings.Contains(body, "Privattermin") || strings.Contains(body, "Familietermin") || strings.Contains(body, "Arbeitstermin") {
		t.Errorf("single calendar view did not filter events")
	}
	if got := strings.Count(body, `class="event-row"`); got != 1 {
		t.Errorf("single calendar event row count = %d, want 1", got)
	}
	if strings.Contains(body, `<span class="calendar">`) {
		t.Errorf("single calendar view shows calendar label")
	}
	if !strings.Contains(body, `<option value="Privat" selected>Privat - Martin</option>`) {
		t.Errorf("single calendar form does not preselect Privat")
	}
	if strings.Contains(body, `<input type="hidden" name="return" value="shared">`) {
		t.Errorf("single calendar form still carries the shared return marker")
	}
	if !strings.Contains(body, `href="/calendar?calendar=Privat&amp;from=2026-12-15" aria-current="page" aria-label="Privat, Martin"><span class="cal-name">Privat</span> <span class="cal-meta">Martin</span></a>`) {
		t.Errorf("single calendar tab is not marked current")
	}
	if !strings.Contains(body, `href="/calendar?calendar=Privat&amp;from=2026-12-22"`) {
		t.Errorf("next week link did not preserve selected calendar")
	}

	// Saving from the shared view returns to the shared view and keeps the
	// shown week when the created calendar belongs there.
	status, body = web.post("/calendar/events", map[string][]string{
		"calendar": {"Familie"}, "return": {"shared"}, "from": {"2026-12-22"},
		"summary": {"Neuer Familietermin"}, "date": {"2026-12-23"},
		"start_time": {"18:00"}, "end_time": {"19:00"}, "all_day": {""},
		"description": {""}, "location": {""},
	})
	if status != 200 || !strings.Contains(body, "Termin gespeichert") {
		t.Fatalf("create from shared view status=%d body=%s", status, body)
	}
	if backend.createdCalendar != "Familie" {
		t.Fatalf("created calendar = %q, want Familie", backend.createdCalendar)
	}
	if !strings.Contains(body, `<span class="context">Alle geteilten</span>`) {
		t.Errorf("create from shared view did not return to shared view")
	}
	if strings.Contains(body, `<span class="context">Familie</span>`) {
		t.Errorf("create from shared view jumped into the single-calendar filter")
	}
	if !strings.Contains(body, `<h2>2026-12-23</h2>`) {
		t.Errorf("create from shared view did not preserve the shown week")
	}

	// If the created calendar is not in the shared view, open it so the new
	// event is visible.
	status, body = web.post("/calendar/events", map[string][]string{
		"calendar": {"Privat"}, "return": {"shared"}, "from": {"2026-12-15"},
		"summary": {"Neuer Privattermin"}, "date": {"2026-12-16"},
		"start_time": {"18:00"}, "end_time": {"19:00"}, "all_day": {""},
		"description": {""}, "location": {""},
	})
	if status != 200 || !strings.Contains(body, "Termin gespeichert") {
		t.Fatalf("create private from shared view status=%d body=%s", status, body)
	}
	if backend.createdCalendar != "Privat" {
		t.Fatalf("created calendar = %q, want Privat", backend.createdCalendar)
	}
	if !strings.Contains(body, `<span class="context">Privat</span>`) {
		t.Errorf("create private from shared view did not open the private calendar")
	}

	// The chosen period changes which calendars have events and their order.
	backend.mu.Lock()
	backend.eventsByCalendar = map[string][]caldav.EventSummary{
		"Arbeit": {{UID: "a2", Summary: "Arbeitstermin", Start: "2026-12-23T09:00:00+01:00", End: "2026-12-23T10:00:00+01:00"}},
	}
	backend.mu.Unlock()
	status, body = web.get("/calendar?from=2026-12-22")
	if status != 200 {
		t.Fatalf("GET /calendar?from=2026-12-22 = %d", status)
	}
	idxWeitere = strings.Index(body, "<summary>Weitere</summary>")
	idxArbeitTab = strings.Index(body, "calendar?calendar=Arbeit")
	idxPrivatTab = strings.Index(body, "calendar?calendar=Privat")
	if idxWeitere < 0 || idxArbeitTab < 0 || idxPrivatTab < 0 {
		t.Fatalf("missing period navigation markers")
	}
	if idxArbeitTab > idxWeitere || idxPrivatTab < idxWeitere {
		t.Errorf("calendar tabs did not reorder for the chosen period")
	}
	if !strings.Contains(body, "Arbeitstermin") || strings.Contains(body, "Familietermin") {
		t.Errorf("chosen period events wrong")
	}
}

func TestCalendarDuplicateNamesShownDistinct(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{
			{ID: "Privat", Name: "Privat", URL: "/cal/one/", Owner: "Martin Example", Shares: []caldav.Share{{Name: "Pe Example", Email: "pe@example.org", Access: "read-write", Accepted: true}}},
			{ID: "Privat", Name: "Privat", URL: "/cal/two/", Owner: "Petra Example", Foreign: true},
			{ID: "Arbeit", Name: "Arbeit", URL: "/cal/work/", Owner: "Martin Example"},
		},
		eventsByCalendar: map[string][]caldav.EventSummary{
			"one": {{UID: "ev-1", Summary: "Termin eins", Start: "2026-12-16T10:00:00+01:00", End: "2026-12-16T11:00:00+01:00"}},
			"two": {{UID: "ev-2", Summary: "Termin zwei", Start: "2026-12-16T11:00:00+01:00", End: "2026-12-16T12:00:00+01:00"}},
		},
	}
	web, _, _ := newCalendarEnv(t, backend)

	status, body := web.get("/calendar")
	if status != 200 {
		t.Fatalf("GET /calendar = %d", status)
	}
	for _, want := range []string{
		`<span class="cal-name">Privat [one]</span> <span class="cal-meta">Martin, geteilt (1)</span>`,
		`<span class="cal-name">Privat [two]</span> <span class="cal-meta">Pe, geteilt (1)</span>`,
		`href="/calendar?calendar=one&amp;from=2026-12-15"`,
		`href="/calendar?calendar=two&amp;from=2026-12-15"`,
		`<option value="one" selected>Privat [one] - Martin, geteilt (1)</option>`,
		`<option value="two">Privat [two] - Pe, geteilt (1)</option>`,
		`<option value="Arbeit">Arbeit - Martin</option>`,
		`<span class="calendar">Privat [one]</span>`,
		`<span class="calendar">Privat [two]</span>`,
		`href="/calendar/event?calendar=one&amp;uid=ev-1"`,
		`href="/calendar/event?calendar=two&amp;uid=ev-2"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("duplicate calendar page missing %q", want)
		}
	}
	for _, unwanted := range []string{"Pe Example", "pe@example.org", "Petra Example", "Martin Example", "geteilt mit", "mein Kalender"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("duplicate calendar page still shows verbose metadata %q", unwanted)
		}
	}
	if strings.Contains(body, "calendar?calendar=Privat") {
		t.Errorf("duplicate calendars still use the ambiguous display name in links")
	}
	if !strings.Contains(body, `aria-label="Privat [one], Martin, geteilt (1)"`) {
		t.Errorf("duplicate calendar tab aria-label missing metadata")
	}

	// Selecting the second duplicate must reach the second calendar, not the first.
	status, body = web.get("/calendar?calendar=two")
	if status != 200 {
		t.Fatalf("GET /calendar?calendar=two = %d", status)
	}
	if !strings.Contains(body, `<span class="context">Privat [two]</span>`) {
		t.Errorf("selected duplicate context missing")
	}
	if !strings.Contains(body, "Termin zwei") || strings.Contains(body, "Termin eins") {
		t.Errorf("selected duplicate did not show only its own event")
	}
	if !strings.Contains(body, `<option value="two" selected>Privat [two] - Pe, geteilt (1)</option>`) {
		t.Errorf("selected duplicate form did not preselect the second calendar")
	}
}

func TestCalendarOwnerLabelAndShareCount(t *testing.T) {
	users := []tracker.User{{Name: "Martin"}, {Name: "Pe"}, {Name: "Peter"}}
	labels := []struct {
		name string
		cal  caldav.Calendar
		want string
	}{
		{"full Martin", caldav.Calendar{Owner: "Martin Spernau"}, "Martin"},
		{"Petra matches Pe", caldav.Calendar{Owner: "Petra Prestele"}, "Pe"},
		{"longest prefix wins", caldav.Calendar{Owner: "Peter Parker"}, "Peter"},
		{"unknown owner falls back", caldav.Calendar{Owner: "Other Person"}, "Other Person"},
		{"empty own uses current user", caldav.Calendar{}, "Martin"},
		{"empty foreign", caldav.Calendar{Foreign: true}, "anderes Konto"},
	}
	for _, tc := range labels {
		if got := calendarOwnerLabel(tc.cal, users, "Martin"); got != tc.want {
			t.Errorf("%s: owner label = %q, want %q", tc.name, got, tc.want)
		}
	}
	counts := []struct {
		name string
		cal  caldav.Calendar
		want int
	}{
		{"own private", caldav.Calendar{}, 0},
		{"own one share", caldav.Calendar{Shares: []caldav.Share{{Email: "pe@example.org"}}}, 1},
		{"foreign calendar with us", caldav.Calendar{Foreign: true}, 1},
		{"foreign with another share", caldav.Calendar{Foreign: true, Shares: []caldav.Share{{Email: "other@example.org"}}}, 2},
	}
	for _, tc := range counts {
		if got := calendarShareCount(tc.cal); got != tc.want {
			t.Errorf("%s: share count = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestCalendarWebAllDayShowsInclusiveLastDay(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{
			{ID: "Privat", Name: "Privat", URL: "/cal/privat/", Owner: "Martin Example"},
		},
		eventsByCalendar: map[string][]caldav.EventSummary{
			"Privat": {
				{UID: "trier", Summary: "Unterkunft Trier", Start: "2026-12-23", End: "2026-12-28", AllDay: true, Calendar: "Privat"},
				{UID: "single", Summary: "Geburtstag", Start: "2026-12-24", End: "2026-12-25", AllDay: true, Calendar: "Privat"},
			},
		},
	}
	web, _, _ := newCalendarEnv(t, backend)
	status, body := web.get("/calendar?calendar=Privat&from=2026-12-21")
	if status != 200 {
		t.Fatalf("GET calendar = %d", status)
	}
	for _, want := range []string{
		`<span class="time">ganztägig bis 2026-12-27</span>`,
		`aria-label="ganztägig bis 2026-12-27: Unterkunft Trier"`,
		`<span class="time">ganztägig</span>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("calendar page missing %q", want)
		}
	}
	for _, unwanted := range []string{"ganztägig bis 2026-12-28", "ganztägig bis 2026-12-24"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("calendar page still shows wrong all-day end %q", unwanted)
		}
	}
}

func TestCalendarWeb(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{
			{ID: "Privat", Name: "Privat", URL: "/cal/privat/", Shares: []caldav.Share{{Email: "pe@example.org", Access: "read-write", Accepted: true}}},
			{ID: "Arbeit", Name: "Arbeit", URL: "/cal/arbeit/"},
		},
		eventsByCalendar: map[string][]caldav.EventSummary{
			"Privat": {
				{UID: "ev-1", Summary: "Zahnarzt", Start: "2026-12-16T10:00:00+01:00", End: "2026-12-16T11:00:00+01:00", Location: "Praxis", Calendar: "Privat"},
			},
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
