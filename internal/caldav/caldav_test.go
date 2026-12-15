package caldav

import (
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func TestFromEnv_NamesMissingVariables(t *testing.T) {
	_, err := FromEnv(func(k string) string { return "" })
	if err == nil {
		t.Fatal("without credentials it must be an error")
	}
	for _, name := range []string{"CALDAV_BASE_URL", "CALDAV_USERNAME", "CALDAV_PASSWORD"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("Fehler nennt %s nicht: %v", name, err)
		}
	}
}

func TestFromEnv_TrimsTrailingSlash(t *testing.T) {
	env := map[string]string{
		"CALDAV_BASE_URL": "https://caldav.icloud.com/",
		"CALDAV_USERNAME": " martin ",
		"CALDAV_PASSWORD": "geheim",
	}
	cfg, err := FromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BaseURL != "https://caldav.icloud.com" || cfg.Username != "martin" {
		t.Errorf("Konfiguration nicht bereinigt: %+v", cfg)
	}
}

// The ICS text must mask special characters, else the event breaks.
func TestBuildICalEvent_EscapesAndFormatsUTC(t *testing.T) {
	start := time.Date(2026, 12, 6, 9, 0, 0, 0, time.Local)
	end := start.Add(time.Hour)
	ics := buildICalEvent("uid-1", CreateParams{
		Summary:     "Arzt; Kontrolle, kurz",
		Start:       start,
		End:         end,
		Description: "Zeile eins\nZeile zwei",
		Location:    "Praxis",
	})
	for _, want := range []string{
		"UID:uid-1",
		"SUMMARY:Arzt\\; Kontrolle\\, kurz",
		"DTSTART:" + start.UTC().Format("20060102T150405Z"),
		"DESCRIPTION:Zeile eins\\nZeile zwei",
		"LOCATION:Praxis",
	} {
		if !strings.Contains(ics, want) {
			t.Errorf("%q fehlt in:\n%s", want, ics)
		}
	}
}

// An all-day event carries the day, no time: VALUE=DATE, DTEND on the
// next day. A UTC time would shift the event into a time window.
func TestBuildICalEvent_AllDayUsesVALUEDate(t *testing.T) {
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, time.Local)
	ics := buildICalEvent("uid-2", CreateParams{
		Summary: "lait test",
		Start:   day,
		End:     day.AddDate(0, 0, 1),
		AllDay:  true,
	})
	for _, want := range []string{
		"DTSTART;VALUE=DATE:20261206",
		"DTEND;VALUE=DATE:20261207",
	} {
		if !strings.Contains(ics, want) {
			t.Errorf("%q fehlt in:\n%s", want, ics)
		}
	}
	if strings.Contains(ics, "T000000Z") {
		t.Errorf("Ganztagstermin darf keine UTC-Zeit tragen:\n%s", ics)
	}
	// Only DTSTART/DTEND must be date-pure; per RFC DTSTAMP carries a UTC time.
	for line := range strings.SplitSeq(ics, "\r\n") {
		if strings.HasPrefix(line, "DTSTART") || strings.HasPrefix(line, "DTEND") {
			if !strings.Contains(line, "VALUE=DATE") {
				t.Errorf("Ganztagstermin mit Uhrzeit: %q", line)
			}
		}
	}
}

// DTSTAMP is mandatory. Without it go-ical refuses to encode, and
// calendar_edit can no longer save an existing event.
func TestBuildICalEvent_HasDTSTAMP(t *testing.T) {
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, time.Local)
	ics := buildICalEvent("uid-3", CreateParams{Summary: "x", Start: day, End: day, AllDay: true})
	if !strings.Contains(ics, "\r\nDTSTAMP:") {
		t.Errorf("DTSTAMP fehlt in:\n%s", ics)
	}
}

func TestEnsureDTSTAMP_AddsMissing(t *testing.T) {
	ev := ical.NewEvent()
	ensureDTSTAMP(*ev)
	if got := len(ev.Props[ical.PropDateTimeStamp]); got != 1 {
		t.Fatalf("DTSTAMP nicht ergaenzt, %d gefunden", got)
	}
}

func TestEnsureDTSTAMP_KeepsExisting(t *testing.T) {
	ev := ical.NewEvent()
	p := ical.NewProp(ical.PropDateTimeStamp)
	p.Value = "19960704T120000Z"
	ev.Props.Set(p)
	ensureDTSTAMP(*ev)
	props := ev.Props[ical.PropDateTimeStamp]
	if len(props) != 1 || props[0].Value != "19960704T120000Z" {
		t.Fatalf("vorhandener DTSTAMP wurde veraendert: %+v", props)
	}
}

// The multistatus response carries the iCal of the events; from it the
// summary, time and all-day flag are read.
func TestParseMultiStatusResponse_ReadsEvents(t *testing.T) {
	body := `<?xml version="1.0"?>
<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response>
    <d:href>/cal/1.ics</d:href>
    <d:propstat>
      <d:prop><c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:abc-123
SUMMARY:Zahnarzt
DTSTART:20261206T080000Z
DTEND:20261206T090000Z
LOCATION:Praxis
END:VEVENT
END:VCALENDAR</c:calendar-data></d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
  <d:response>
    <d:href>/cal/2.ics</d:href>
    <d:propstat>
      <d:prop><c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:def-456
SUMMARY:Geburtstag
DTSTART;VALUE=DATE:20261207
DTEND;VALUE=DATE:20261208
END:VEVENT
END:VCALENDAR</c:calendar-data></d:prop>
      <d:status>HTTP/1.1 200 OK</d:status>
    </d:propstat>
  </d:response>
</d:multistatus>`
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	to := time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	events, err := parseMultiStatusResponse(strings.NewReader(body), from, to)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("zwei Termine erwartet, bekam %d: %+v", len(events), events)
	}
	var timed, allDay *EventSummary
	for i := range events {
		if events[i].UID == "abc-123" {
			timed = &events[i]
		}
		if events[i].UID == "def-456" {
			allDay = &events[i]
		}
	}
	if timed == nil || timed.Summary != "Zahnarzt" || timed.AllDay {
		t.Errorf("terminierter Termin falsch: %+v", timed)
	}
	if allDay == nil || !allDay.AllDay || allDay.Start != "2026-12-07" {
		t.Errorf("Ganztagstermin falsch: %+v", allDay)
	}
}

// One broken entry must not take the others down with it.
func TestParseMultiStatusResponse_SkipsBrokenEntry(t *testing.T) {
	body := `<d:multistatus xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:response><d:propstat>
    <d:prop><c:calendar-data>nicht ical</c:calendar-data></d:prop>
    <d:status>HTTP/1.1 200 OK</d:status>
  </d:propstat></d:response>
  <d:response><d:propstat>
    <d:prop><c:calendar-data>BEGIN:VCALENDAR
VERSION:2.0
BEGIN:VEVENT
UID:ok-1
SUMMARY:Gut
DTSTART:20261206T080000Z
DTEND:20261206T090000Z
END:VEVENT
END:VCALENDAR</c:calendar-data></d:prop>
    <d:status>HTTP/1.1 200 OK</d:status>
  </d:propstat></d:response>
</d:multistatus>`
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local)
	to := time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local)
	events, err := parseMultiStatusResponse(strings.NewReader(body), from, to)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(events) != 1 || events[0].UID != "ok-1" {
		t.Fatalf("guter Eintrag fehlt: %+v", events)
	}
}
