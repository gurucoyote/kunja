package httpapi

import (
	"net/http"
	"testing"
	"time"

	"github.com/gurucoyote/kronach/internal/caldav"
)

func TestCalendarAPIRangeWithDateTime(t *testing.T) {
	backend := &fakeCalendarBackend{
		calendars: []caldav.Calendar{{ID: "Privat", Name: "Privat", URL: "/cal/privat/"}},
	}
	_, api, _ := newCalendarEnv(t, backend)

	api.do(http.MethodGet, "/api/calendar/events?from=2026-12-15%2000:00&to=2026-12-22%2000:00&calendar=Privat", nil, http.StatusOK)
	wantStart := time.Date(2026, 12, 15, 0, 0, 0, 0, time.Local)
	wantEnd := time.Date(2026, 12, 22, 0, 0, 0, 0, time.Local)
	if !backend.lastStart.Equal(wantStart) || !backend.lastEnd.Equal(wantEnd) {
		t.Fatalf("range = %v..%v, want %v..%v", backend.lastStart, backend.lastEnd, wantStart, wantEnd)
	}

	api.do(http.MethodGet, "/api/calendar/events?from=2026-12-15%2014:30&to=2026-12-15%2018:00&calendar=Privat", nil, http.StatusOK)
	wantStart = time.Date(2026, 12, 15, 14, 30, 0, 0, time.Local)
	wantEnd = time.Date(2026, 12, 15, 18, 0, 0, 0, time.Local)
	if !backend.lastStart.Equal(wantStart) || !backend.lastEnd.Equal(wantEnd) {
		t.Fatalf("datetime range = %v..%v, want %v..%v", backend.lastStart, backend.lastEnd, wantStart, wantEnd)
	}
}
