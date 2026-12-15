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

func TestParseWhenLocal(t *testing.T) {
	got, err := parseWhen("2026-12-15 14:30")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 15, 14, 30, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("parseWhen = %v, want %v", got, want)
	}
	if isBareDate("2026-12-15 14:30") || !isBareDate("2026-12-15") {
		t.Fatal("isBareDate misclassified input")
	}
	if _, err := parseWhen("morgen"); err == nil {
		t.Fatal("parseWhen accepted nonsense")
	}
}

func TestBuildCreateEventPayload(t *testing.T) {
	payload, err := buildCreateEventPayload(eventInput{
		Calendar: "Privat", Summary: "Zahnarzt",
		Start: "2026-12-16 10:00", End: "2026-12-16 11:00",
		AlarmMinutes: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload["calendar"] != "Privat" || payload["all_day"] != false ||
		payload["start"] != "2026-12-16T10:00:00"+offsetSuffix(time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)) ||
		payload["alarm_minutes"] != 30 {
		t.Fatalf("payload = %v", payload)
	}

	allDay, err := buildCreateEventPayload(eventInput{Summary: "Urlaub", Start: "2026-12-20"})
	if err != nil {
		t.Fatal(err)
	}
	if allDay["all_day"] != true || allDay["start"] != "2026-12-20" || allDay["end"] != "2026-12-21" {
		t.Fatalf("all-day payload = %v", allDay)
	}
}

func TestBuildUpdateEventPayload(t *testing.T) {
	patch, err := buildUpdateEventPayload(eventInput{Summary: "Neu", Start: "2026-12-16 10:00"})
	if err != nil {
		t.Fatal(err)
	}
	if patch["summary"] != "Neu" || patch["start"] != "2026-12-16T10:00:00"+offsetSuffix(time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)) {
		t.Fatalf("patch = %v", patch)
	}
	if _, ok := patch["end"]; ok {
		t.Fatalf("patch unexpectedly has end: %v", patch)
	}
	if _, err := buildUpdateEventPayload(eventInput{}); err == nil {
		t.Fatal("empty update accepted")
	}
}

func TestCalendarResolveUIDAndForeignGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/calendar/calendars":
			_, _ = w.Write([]byte(`[{"id":"p","name":"Privat"},{"id":"f","name":"Geteilt","foreign":true}]`))
		case "/api/calendar/events":
			cal := r.URL.Query().Get("calendar")
			if cal == "Privat" {
				_, _ = w.Write([]byte(`[{"uid":"abcdef-1234","summary":"Termin","calendar":"Privat"}]`))
			} else {
				_, _ = w.Write([]byte(`[]`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := newCalendarAPIClient(srv.URL, "tok")
	ctx := context.Background()

	cal, uid, err := resolveEventRef(ctx, c, "", "abcdef", false)
	if err != nil || cal != "Privat" || uid != "abcdef-1234" {
		t.Fatalf("resolve = %q %q %v", cal, uid, err)
	}
	if _, _, err := resolveEventRef(ctx, c, "Geteilt", "abcdef", true); err == nil || !strings.Contains(err.Error(), "foreign") {
		t.Fatalf("foreign delete err = %v", err)
	}
	if _, _, err := resolveEventRef(ctx, c, "", "zzz", false); err == nil || !strings.Contains(err.Error(), "no event") {
		t.Fatalf("missing uid err = %v", err)
	}
}

func TestEVENTJSON(t *testing.T) {
	var tasks []apiTask
	if err := json.Unmarshal([]byte(`[{"id":1,"state":"new"}]`), &tasks); err != nil || tasks[0].State != "new" {
		t.Fatalf("tasks = %+v err=%v", tasks, err)
	}
}
