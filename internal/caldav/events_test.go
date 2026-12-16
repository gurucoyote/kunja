package caldav

import (
	"strings"
	"testing"
	"time"
)

// tk27ICS builds the calendar object as Apple Calendar stores it: one master
// with RRULE and EXDATE, one override VEVENT with the same UID and a
// RECURRENCE-ID. Times are written in UTC from local wall clock so the test
// does not depend on the machine's time zone.
func tk27ICS() string {
	local := func(year int, month time.Month, day, hour int) string {
		return time.Date(year, month, day, hour, 0, 0, 0, time.Local).UTC().Format("20060102T150405Z")
	}
	masterStart := local(2027, time.January, 14, 18)
	masterEnd := local(2027, time.January, 14, 20)
	exdate := local(2027, time.January, 28, 18)
	override := local(2027, time.February, 4, 18)
	overrideEnd := local(2027, time.February, 4, 20)
	return `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:4AD41F9E-0000-0000-0000-000000000001
SUMMARY:TK27-1
DTSTART:` + masterStart + `
DTEND:` + masterEnd + `
RRULE:FREQ=WEEKLY;UNTIL=20270210T235959Z
EXDATE:` + exdate + `
END:VEVENT
BEGIN:VEVENT
UID:4AD41F9E-0000-0000-0000-000000000001
SUMMARY:18 TK27-1 glasieren
DTSTART:` + override + `
DTEND:` + overrideEnd + `
RECURRENCE-ID:` + override + `
END:VEVENT
END:VCALENDAR`
}

func TestAllDayLastDay(t *testing.T) {
	cases := []struct {
		name, start, end, want string
	}{
		{"multi-day stay", "2026-12-23", "2026-12-28", "2026-12-27"},
		{"one day", "2026-12-07", "2026-12-08", "2026-12-07"},
		{"zero length", "2026-12-23", "2026-12-23", ""},
		{"missing end", "2026-12-23", "", ""},
		{"invalid end", "2026-12-23", "tomorrow", ""},
		{"end before start", "2026-12-23", "2026-12-20", ""},
	}
	for _, tc := range cases {
		if got := AllDayLastDay(tc.start, tc.end); got != tc.want {
			t.Errorf("%s: AllDayLastDay(%q, %q) = %q, want %q", tc.name, tc.start, tc.end, got, tc.want)
		}
	}
}

func multistatusWith(ics string) string {
	return `<?xml version="1.0"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:href>/cal/tk27.ics</d:href>
    <d:propstat>
      <d:prop><c:calendar-data>` + ics + `</c:calendar-data></d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`
}

// Claim: a weekly series yields one event per occurrence in the window,
// EXDATE removes the cancelled day, and a RECURRENCE-ID override replaces
// the occurrence it points at instead of adding a second one.
func TestParseMultiStatusResponse_ExpandsWeeklySeries(t *testing.T) {
	from := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
	to := time.Date(2027, 4, 1, 0, 0, 0, 0, time.Local)
	events, err := parseMultiStatusResponse(strings.NewReader(multistatusWith(tk27ICS())), from, to)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var dates, summaries []string
	for _, ev := range events {
		dates = append(dates, ev.Start[:10])
		summaries = append(summaries, ev.Summary)
	}
	wantDates := "2027-01-14,2027-01-21,2027-02-04"
	if strings.Join(dates, ",") != wantDates {
		t.Fatalf("Termine = %v (%v), want %s", dates, summaries, wantDates)
	}
	if summaries[2] != "18 TK27-1 glasieren" {
		t.Errorf("Ausnahme am 04.02 nicht übernommen: %v", summaries)
	}
	for _, d := range dates {
		if d == "2027-01-28" {
			t.Errorf("EXDATE 28.01 darf nicht erscheinen: %s", summaries)
		}
	}
}

// Claim: an all-day series (VALUE=DATE, date-only UNTIL and EXDATE) yields
// every date in the window except the excluded one, with End on the next day
// as iCal stores it.
func TestParseMultiStatusResponse_ExpandsAllDaySeries(t *testing.T) {
	ics := `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:allday-1
SUMMARY:Kurs
DTSTART;VALUE=DATE:20270114
DTEND;VALUE=DATE:20270115
RRULE:FREQ=WEEKLY;UNTIL=20270210
EXDATE;VALUE=DATE:20270128
END:VEVENT
END:VCALENDAR`
	from := time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	to := time.Date(2027, 2, 1, 0, 0, 0, 0, time.Local)
	events, err := parseMultiStatusResponse(strings.NewReader(multistatusWith(ics)), from, to)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var got []string
	for _, ev := range events {
		if !ev.AllDay {
			t.Errorf("Ganztagstermin als Uhrzeit: %+v", ev)
		}
		got = append(got, ev.Start)
	}
	want := "2027-01-14,2027-01-21"
	if strings.Join(got, ",") != want {
		t.Fatalf("Termine = %v, want %s", got, want)
	}
	wantEnd := time.Date(2027, 1, 21, 0, 0, 0, 0, time.Local).AddDate(0, 0, 1).Format("2006-01-02")
	if events[1].End != wantEnd {
		t.Errorf("Ende am 21.01 = %q, want %q", events[1].End, wantEnd)
	}
}

// Claim: an override whose new time moved to another day replaces the
// original occurrence; the original day stays empty and the new day shows
// the override.
func TestParseMultiStatusResponse_MovedOverrideReplacesOccurrence(t *testing.T) {
	ics := `BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:moved-1
SUMMARY:Kurs
DTSTART;VALUE=DATE:20270114
DTEND;VALUE=DATE:20270115
RRULE:FREQ=WEEKLY;UNTIL=20270210
END:VEVENT
BEGIN:VEVENT
UID:moved-1
SUMMARY:Kurs verschoben
DTSTART;VALUE=DATE:20270205
DTEND;VALUE=DATE:20270206
RECURRENCE-ID;VALUE=DATE:20270204
END:VEVENT
END:VCALENDAR`
	from := time.Date(2027, 2, 1, 0, 0, 0, 0, time.Local)
	to := time.Date(2027, 2, 8, 0, 0, 0, 0, time.Local)
	events, err := parseMultiStatusResponse(strings.NewReader(multistatusWith(ics)), from, to)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("eine verschobene Ausnahme erwartet, bekam %d: %+v", len(events), events)
	}
	if events[0].Start != "2027-02-05" || events[0].Summary != "Kurs verschoben" {
		t.Errorf("verschobener Termin falsch: %+v", events[0])
	}
}

// Claim: asking for one day returns the occurrence on that day with its own
// wall clock time, not the master's start date.
func TestParseMultiStatusResponse_SeriesSingleDay(t *testing.T) {
	from := time.Date(2027, 1, 21, 0, 0, 0, 0, time.Local)
	to := time.Date(2027, 1, 22, 0, 0, 0, 0, time.Local)
	events, err := parseMultiStatusResponse(strings.NewReader(multistatusWith(tk27ICS())), from, to)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("ein Termin am 21.01 erwartet, bekam %d: %+v", len(events), events)
	}
	wantStart := time.Date(2027, 1, 21, 18, 0, 0, 0, time.Local)
	gotStart, err := time.Parse(time.RFC3339, events[0].Start)
	if err != nil {
		t.Fatalf("Start nicht RFC3339: %q", events[0].Start)
	}
	if events[0].Summary != "TK27-1" || !gotStart.Equal(wantStart) {
		t.Errorf("21.01: %+v, want Start %s", events[0], wantStart.Format(time.RFC3339))
	}
	if gotStart.In(time.Local).Format("15:04") != "18:00" {
		t.Errorf("21.01 nicht um 18 Uhr lokal: %s", gotStart.In(time.Local))
	}
}
