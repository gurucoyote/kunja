package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCalendarAPIClient(t *testing.T) {
	var gotAuth, gotPath, gotMethod, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.RequestURI()
		gotMethod = r.Method
		if r.Body != nil {
			buf := make([]byte, 4096)
			n, _ := r.Body.Read(buf)
			gotBody = string(buf[:n])
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/calendar/calendars"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"id":"Privat","name":"Privat"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/calendar/events":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"uid":"u1","summary":"Zahnarzt","start":"2026-12-16T10:00:00+01:00","end":"2026-12-16T11:00:00+01:00"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/calendar/events":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"uid":"new-uid"}`))
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/calendar/events/"):
			_, _ = w.Write([]byte(`{"status":"updated"}`))
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/calendar/events/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := newCalendarAPIClient(srv.URL, "secret-token")
	ctx := context.Background()

	cals, err := c.calendars(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cals) != 1 || cals[0].Name != "Privat" || gotAuth != "Bearer secret-token" {
		t.Fatalf("calendars = %+v auth=%q", cals, gotAuth)
	}

	events, err := c.events(ctx, "Privat", "2026-12-15", "2026-12-22")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Summary != "Zahnarzt" {
		t.Fatalf("events = %+v", events)
	}
	if !strings.Contains(gotPath, "calendar=Privat") || !strings.Contains(gotPath, "from=2026-12-15") {
		t.Fatalf("events path = %q", gotPath)
	}

	uid, err := c.create(ctx, map[string]any{"summary": "Essen", "calendar": "Privat", "start": "2026-12-17T18:00:00+01:00", "end": "2026-12-17T20:00:00+01:00"})
	if err != nil {
		t.Fatal(err)
	}
	if uid != "new-uid" || gotMethod != http.MethodPost || !strings.Contains(gotBody, "Essen") {
		t.Fatalf("create uid=%q method=%s body=%s", uid, gotMethod, gotBody)
	}

	if err := c.update(ctx, "u1", map[string]any{"summary": "Neu"}); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodPatch || !strings.Contains(gotPath, "/api/calendar/events/u1") {
		t.Fatalf("update method=%s path=%s", gotMethod, gotPath)
	}

	if err := c.delete(ctx, "Privat", "u1"); err != nil {
		t.Fatal(err)
	}
	if gotMethod != http.MethodDelete || !strings.Contains(gotPath, "/api/calendar/events/u1") || !strings.Contains(gotPath, "calendar=Privat") {
		t.Fatalf("delete method=%s path=%s", gotMethod, gotPath)
	}
}

func TestEventWhenAllDayUsesInclusiveLastDay(t *testing.T) {
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	end := start.Add(time.Hour)
	cases := []struct {
		name string
		ev   calendarEvent
		want string
	}{
		{"multi-day all-day", calendarEvent{Start: "2026-12-23", End: "2026-12-28", AllDay: true}, "2026-12-23 (all day, until 2026-12-27)"},
		{"one-day all-day", calendarEvent{Start: "2026-12-23", End: "2026-12-24", AllDay: true}, "2026-12-23 (all day)"},
		{"missing end", calendarEvent{Start: "2026-12-23", AllDay: true}, "2026-12-23 (all day)"},
		{"invalid end", calendarEvent{Start: "2026-12-23", End: "tomorrow", AllDay: true}, "2026-12-23 (all day)"},
		{"timed", calendarEvent{Start: localRFC3339(start), End: localRFC3339(end)}, "16.12. 10:00-11:00"},
	}
	for _, tc := range cases {
		if got := eventWhen(tc.ev); got != tc.want {
			t.Errorf("%s: eventWhen = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCalendarSharingNoteOwnerAndNames(t *testing.T) {
	got := calendarSharingNote(calendarInfo{
		Foreign: true,
		Owner:   "Other Example",
		Shares: []calendarShare{{
			Email: "alice@example.org", Name: "Alice Example", Access: "read-write", Accepted: true,
		}},
	})
	want := " (belongs to Other Example, shared with Alice Example (alice@example.org), read-write)"
	if got != want {
		t.Fatalf("sharing note = %q, want %q", got, want)
	}
}

func TestCalendarAPIClientNotConfiguredError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "calendar is not configured"})
	}))
	defer srv.Close()
	c := newCalendarAPIClient(srv.URL, "tok")
	if _, err := c.calendars(context.Background()); err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v, want not configured", err)
	}
}
