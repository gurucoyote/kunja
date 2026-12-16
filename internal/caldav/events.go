package caldav

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

func statusCodeOK(status string) bool {
	// status is typically like "HTTP/1.1 200 OK" but providers vary.
	// We accept any leading HTTP version as long as the code parses as 200.
	parts := strings.Fields(status)
	if len(parts) < 2 {
		return false
	}
	// second field should be status code.
	codeStr := parts[1]
	if len(codeStr) != 3 {
		return false
	}
	if codeStr[0] < '0' || codeStr[0] > '9' {
		return false
	}
	return codeStr == "200"
}

// caldavReport sends a CalDAV calendar-query REPORT request and parses
// the response. We implement this ourselves because go-webdav v0.7.0
// has a bug parsing iCloud's multistatus responses.
func (c *Client) caldavReport(ctx context.Context, calendarURL string, start, end time.Time) ([]EventSummary, error) {
	// Build the CalDAV calendar-query XML body
	startStr := start.UTC().Format("20060102T150405Z")
	endStr := end.UTC().Format("20060102T150405Z")

	queryXML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<c:calendar-query xmlns:d="DAV:" xmlns:c="urn:ietf:params:xml:ns:caldav">
  <d:prop>
    <d:getetag/>
    <c:calendar-data/>
  </d:prop>
  <c:filter>
    <c:comp-filter name="VCALENDAR">
      <c:comp-filter name="VEVENT">
        <c:time-range start="%s" end="%s"/>
      </c:comp-filter>
    </c:comp-filter>
  </c:filter>
</c:calendar-query>`, startStr, endStr)

	req, err := http.NewRequestWithContext(ctx, "REPORT", calendarURL, bytes.NewReader([]byte(queryXML)))
	if err != nil {
		return nil, fmt.Errorf("creating REPORT request: %w", err)
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("Depth", "1")
	req.SetBasicAuth(c.config.Username, c.config.Password)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("REPORT request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 207 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("REPORT returned %d: %s", resp.StatusCode, string(body))
	}

	// Parse the multistatus XML response
	return parseMultiStatusResponse(resp.Body, start, end)
}

// parseMultiStatusResponse extracts iCal data from a DAV:multistatus response.
// Recurring events are expanded into one entry per occurrence in [start, end);
// EXDATE removes a day, a RECURRENCE-ID override replaces the occurrence it
// points at.
func parseMultiStatusResponse(body io.Reader, start, end time.Time) ([]EventSummary, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("reading response body: %w", err)
	}

	var ms multiStatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return nil, fmt.Errorf("parsing multistatus XML: %w", err)
	}

	var events []EventSummary
	for _, resp := range ms.Responses {
		for _, propstat := range resp.Propstat {
			if !statusCodeOK(propstat.Status) {
				continue
			}
			if propstat.Prop.CalendarData == "" {
				continue
			}

			// Parse the iCal data
			cal, err := ical.NewDecoder(bytes.NewReader([]byte(propstat.Prop.CalendarData))).Decode()
			if err != nil {
				continue
			}

			events = append(events, expandCalendar(cal, start, end)...)
		}
	}

	return events, nil
}

// expandCalendar turns the VEVENTs of one calendar object into event entries
// for the [start, end) window. VEVENTs with the same UID form a series: the
// one without RECURRENCE-ID is the master, the others are overrides of a
// single occurrence.
func expandCalendar(cal *ical.Calendar, start, end time.Time) []EventSummary {
	evs := cal.Events()
	var order []string
	type series struct {
		master    *ical.Event
		overrides []ical.Event
	}
	byUID := map[string]*series{}
	for i := range evs {
		ev := &evs[i]
		uid, _ := ev.Props.Text(ical.PropUID)
		if uid == "" {
			continue // handled below as a plain single event
		}
		s, ok := byUID[uid]
		if !ok {
			s = &series{}
			byUID[uid] = s
			order = append(order, uid)
		}
		if ev.Props.Get(ical.PropRecurrenceID) != nil {
			s.overrides = append(s.overrides, *ev)
		} else if s.master == nil {
			s.master = ev
		} else {
			s.overrides = append(s.overrides, *ev)
		}
	}

	var out []EventSummary
	for i := range evs {
		if uid, _ := evs[i].Props.Text(ical.PropUID); uid == "" {
			out = append(out, parseEventSummary(evs[i]))
		}
	}
	for _, uid := range order {
		s := byUID[uid]
		if s.master == nil {
			for _, ov := range s.overrides {
				if eventInWindow(ov, start, end) {
					out = append(out, parseEventSummary(ov))
				}
			}
			continue
		}
		if s.master.Props.Get(ical.PropRecurrenceRule) == nil {
			out = append(out, parseEventSummary(*s.master))
			for _, ov := range s.overrides {
				if eventInWindow(ov, start, end) {
					out = append(out, parseEventSummary(ov))
				}
			}
			continue
		}
		out = append(out, expandSeries(*s.master, s.overrides, start, end)...)
	}
	return out
}

// eventInWindow reports whether an event's own start lies in [start, end).
func eventInWindow(ev ical.Event, start, end time.Time) bool {
	t, err := ev.DateTimeStart(time.Local)
	if err != nil {
		return false
	}
	return !t.Before(start) && t.Before(end)
}

// recurrenceKey normalises an occurrence or RECURRENCE-ID so a master
// occurrence and its override match regardless of zone representation.
func recurrenceKey(t time.Time) string {
	return t.UTC().Format("20060102T150405")
}

// propDateTimes parses a comma-separated date list (EXDATE, RDATE).
func propDateTimes(prop ical.Prop, loc *time.Location) []time.Time {
	var out []time.Time
	for v := range strings.SplitSeq(prop.Value, ",") {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		cp := prop
		cp.Value = v
		if t, err := cp.DateTime(loc); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// expandSeries expands one recurring master into its occurrences in
// [start, end). Overrides replace the occurrence named by RECURRENCE-ID and
// are emitted at their own (possibly moved) time.
func expandSeries(master ical.Event, overrides []ical.Event, start, end time.Time) []EventSummary {
	loc := time.Local
	summary := parseEventSummary(master)

	mstart, err := master.DateTimeStart(loc)
	if err != nil {
		return []EventSummary{summary}
	}
	mend, _ := master.DateTimeEnd(loc)
	allDay := summary.AllDay

	// Duration: whole days for all-day events (date arithmetic, no DST shift),
	// wall-clock distance for timed ones.
	days := 1
	var dur time.Duration
	if allDay {
		days = max(daysBetween(mstart, mend), 1)
	} else if mend.After(mstart) {
		dur = mend.Sub(mstart)
	}

	ruleProp := master.Props.Get(ical.PropRecurrenceRule)
	opt, err := rrule.StrToROptionInLocation(ruleProp.Value, loc)
	if err != nil {
		return []EventSummary{summary}
	}
	opt.Dtstart = mstart
	rule, err := rrule.NewRRule(*opt)
	if err != nil {
		return []EventSummary{summary}
	}
	set := rrule.Set{}
	set.RRule(rule)
	for _, p := range master.Props[ical.PropExceptionDates] {
		for _, t := range propDateTimes(p, loc) {
			set.ExDate(t)
		}
	}
	for _, p := range master.Props[ical.PropRecurrenceDates] {
		for _, t := range propDateTimes(p, loc) {
			set.RDate(t)
		}
	}

	overridden := map[string]bool{}
	for _, ov := range overrides {
		if p := ov.Props.Get(ical.PropRecurrenceID); p != nil {
			if t, err := p.DateTime(loc); err == nil {
				overridden[recurrenceKey(t)] = true
			}
		}
	}

	var out []EventSummary
	for _, occ := range set.Between(start, end, true) {
		if occ.Before(start) || !occ.Before(end) {
			continue
		}
		if overridden[recurrenceKey(occ)] {
			continue
		}
		ev := summary
		if allDay {
			ev.Start = occ.Format("2006-01-02")
			ev.End = occ.AddDate(0, 0, days).Format("2006-01-02")
		} else {
			ev.Start = occ.Format(time.RFC3339)
			ev.End = occ.Add(dur).Format(time.RFC3339)
		}
		out = append(out, ev)
	}
	for _, ov := range overrides {
		if eventInWindow(ov, start, end) {
			out = append(out, parseEventSummary(ov))
		}
	}
	return out
}

// AllDayLastDay returns the inclusive last day of an all-day event from the
// exclusive iCal DTEND date, or "" when the end is missing, invalid, or not
// after the start. Dates are YYYY-MM-DD; a longer timestamp uses its date part.
func AllDayLastDay(start, end string) string {
	if len(start) < 10 || len(end) < 10 {
		return ""
	}
	s, err := time.Parse("2006-01-02", start[:10])
	if err != nil {
		return ""
	}
	e, err := time.Parse("2006-01-02", end[:10])
	if err != nil {
		return ""
	}
	last := e.AddDate(0, 0, -1)
	if last.Before(s) {
		return ""
	}
	return last.Format("2006-01-02")
}

// daysBetween counts calendar days from start's date to end's date.
func daysBetween(start, end time.Time) int {
	a := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.UTC)
	b := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.UTC)
	return int(b.Sub(a).Hours() / 24)
}

// XML types for parsing the DAV:multistatus response.
type multiStatus struct {
	XMLName   xml.Name      `xml:"multistatus"`
	Responses []respElement `xml:"response"`
}

type respElement struct {
	Href     string            `xml:"href"`
	Propstat []propstatElement `xml:"propstat"`
}

type propstatElement struct {
	Prop   propElement `xml:"prop"`
	Status string      `xml:"status"`
}

type propElement struct {
	CalendarData string `xml:"calendar-data"`
}

// ListEvents returns events in the given calendar within the [start, end) time range.
// Recurring events are expanded into one entry per occurrence in the range,
// with EXDATE and RECURRENCE-ID overrides applied.
// Results are sorted by Start time. Events starting before `start` are filtered out
// (CalDAV time-range may return overlapping multi-day events).
// The Calendar field is set to the resolved calendar's Name.
func (c *Client) ListEvents(ctx context.Context, calendarID string, start, end time.Time) ([]EventSummary, error) {
	cal, err := c.ResolveCalendar(ctx, calendarID)
	if err != nil {
		return nil, err
	}

	// Build the full URL for the calendar
	calURL, err := c.ensureURL(cal.URL)
	if err != nil {
		return nil, fmt.Errorf("resolving calendar URL: %w", err)
	}

	events, err := c.caldavReport(ctx, calURL, start, end)
	if err != nil {
		return nil, err
	}

	// Set calendar name on each event
	for i := range events {
		events[i].Calendar = cal.Name
	}

	// Filter out events starting before the requested start date
	events = filterFrom(events, start)

	// Sort by start time
	sortByStart(events)

	return events, nil
}

// ResolveEventUID finds the full UID for a short UID prefix by searching
// the given calendar's events in the [start, end) range.
func (c *Client) ResolveEventUID(ctx context.Context, calendarID string, shortUID string, start, end time.Time) (string, error) {
	events, err := c.ListEvents(ctx, calendarID, start, end)
	if err != nil {
		return "", err
	}
	var matches []string
	for _, ev := range events {
		if strings.HasPrefix(ev.UID, shortUID) {
			matches = append(matches, ev.UID)
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no event found matching UID prefix %q", shortUID)
	case 1:
		return matches[0], nil
	default:
		return "", fmt.Errorf("UID prefix %q is ambiguous (%d matches)", shortUID, len(matches))
	}
}

// FindEventCalendar searches all calendars for an event matching the given UID
// prefix and returns the calendar name and full UID. If no match is found,
// or multiple matches exist across calendars, an error is returned.
func (c *Client) FindEventCalendar(ctx context.Context, uidPrefix string) (calendarName string, fullUID string, err error) {
	calendars, err := c.ListCalendars(ctx)
	if err != nil {
		return "", "", fmt.Errorf("listing calendars: %w", err)
	}

	now := time.Now()
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, -1, 0)
	to := from.AddDate(0, 2, 0)

	var calMatch, uidMatch string
	for _, cal := range calendars {
		events, err := c.ListEvents(ctx, cal.Name, from, to)
		if err != nil {
			continue
		}
		for _, ev := range events {
			if strings.HasPrefix(ev.UID, uidPrefix) {
				if calMatch != "" {
					return "", "", fmt.Errorf("UID prefix %q matches events in multiple calendars (%s, %s)", uidPrefix, calMatch, cal.Name)
				}
				calMatch = cal.Name
				uidMatch = ev.UID
			}
		}
	}
	if calMatch == "" {
		return "", "", fmt.Errorf("no event found matching UID prefix %q", uidPrefix)
	}
	return calMatch, uidMatch, nil
}

// parseEventSummary extracts an EventSummary from an ical.Event.
func parseEventSummary(ev ical.Event) EventSummary {
	s := EventSummary{}

	if uid, err := ev.Props.Text(ical.PropUID); err == nil {
		s.UID = uid
	}
	if summary, err := ev.Props.Text(ical.PropSummary); err == nil {
		s.Summary = summary
	}
	if desc, err := ev.Props.Text(ical.PropDescription); err == nil {
		s.Description = desc
	}
	if location, err := ev.Props.Text(ical.PropLocation); err == nil {
		s.Location = location
	}

	// Detect all-day: check VALUE=DATE parameter on DTSTART
	if dtstartProp := ev.Props.Get(ical.PropDateTimeStart); dtstartProp != nil {
		s.AllDay = dtstartProp.ValueType() == ical.ValueDate
	}

	// Parse start/end times using local timezone
	loc := time.Local
	if dtstart, err := ev.DateTimeStart(loc); err == nil {
		if s.AllDay {
			s.Start = dtstart.Format("2006-01-02")
		} else {
			s.Start = dtstart.Format(time.RFC3339)
		}
	}
	if dtend, err := ev.DateTimeEnd(loc); err == nil {
		if s.AllDay {
			s.End = dtend.Format("2006-01-02")
		} else {
			s.End = dtend.Format(time.RFC3339)
		}
	}

	return s
}

// filterFrom removes events whose start date is before the given from time.
// CalDAV time-range queries return events that overlap the range, including
// multi-day events that started earlier. This filters them out client-side.
func filterFrom(events []EventSummary, from time.Time) []EventSummary {
	fromStr := from.Format("2006-01-02")
	filtered := make([]EventSummary, 0, len(events))
	for _, ev := range events {
		evDate := ev.Start
		if len(evDate) > 10 {
			evDate = evDate[:10]
		}
		if evDate >= fromStr {
			filtered = append(filtered, ev)
		}
	}
	return filtered
}

// sortByStart sorts events by their Start field (string comparison works
// because the format is ISO-8601: either "2006-01-02" or RFC3339).
func sortByStart(events []EventSummary) {
	sort.Slice(events, func(i, j int) bool { return events[i].Start < events[j].Start })
}
