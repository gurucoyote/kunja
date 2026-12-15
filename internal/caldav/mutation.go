package caldav

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// Calendar mutations are exposed through the kronach HTTP API: CreateEvent,
// UpdateEvent and DeleteEvent move events directly on the CalDAV server.

// CreateEvent creates a new event and returns the UID.
func (c *Client) CreateEvent(ctx context.Context, calendarID string, params CreateParams) (string, error) {
	cal, err := c.ResolveCalendar(ctx, calendarID)
	if err != nil {
		return "", err
	}

	calURL, err := c.ensureURL(cal.URL)
	if err != nil {
		return "", fmt.Errorf("resolving calendar URL: %w", err)
	}

	uid := generateUID()
	eventURL := calURL
	if !strings.HasSuffix(eventURL, "/") {
		eventURL += "/"
	}
	eventURL += uid + ".ics"

	// Build iCal data
	icalData := buildICalEvent(uid, params)

	// PUT the event
	req, err := http.NewRequestWithContext(ctx, "PUT", eventURL, bytes.NewReader([]byte(icalData)))
	if err != nil {
		return "", fmt.Errorf("creating PUT request: %w", err)
	}
	req.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	req.Header.Set("If-None-Match", "*") // create only
	req.SetBasicAuth(c.config.Username, c.config.Password)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("creating event: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 && resp.StatusCode != 204 {
		return "", fmt.Errorf("PUT event returned %d", resp.StatusCode)
	}

	return uid, nil
}

// UpdateEvent updates an existing event. Only non-nil fields in params are changed.
func (c *Client) UpdateEvent(ctx context.Context, calendarID string, uid string, params UpdateParams) error {
	// First get the current event
	cal, err := c.ResolveCalendar(ctx, calendarID)
	if err != nil {
		return err
	}

	calURL, err := c.ensureURL(cal.URL)
	if err != nil {
		return fmt.Errorf("resolving calendar URL: %w", err)
	}

	eventURL := calURL
	if !strings.HasSuffix(eventURL, "/") {
		eventURL += "/"
	}
	eventURL += uid + ".ics"

	// Fetch existing event
	req, err := http.NewRequestWithContext(ctx, "GET", eventURL, nil)
	if err != nil {
		return fmt.Errorf("creating GET request: %w", err)
	}
	req.SetBasicAuth(c.config.Username, c.config.Password)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("fetching event: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("GET event returned %d", resp.StatusCode)
	}

	// Parse and modify
	calData, err := ical.NewDecoder(resp.Body).Decode()
	if err != nil {
		return fmt.Errorf("parsing event iCal: %w", err)
	}

	events := calData.Events()
	if len(events) == 0 {
		return fmt.Errorf("no VEVENT found")
	}

	ev := events[0]

	// Apply updates
	if params.Summary != nil {
		p := ical.NewProp(ical.PropSummary)
		p.SetText(*params.Summary)
		ev.Props.Set(p)
	}
	if params.Description != nil {
		p := ical.NewProp(ical.PropDescription)
		p.SetText(*params.Description)
		ev.Props.Set(p)
	}
	if params.Location != nil {
		p := ical.NewProp(ical.PropLocation)
		p.SetText(*params.Location)
		ev.Props.Set(p)
	}
	if params.AllDay != nil && *params.AllDay {
		if params.Start == nil || params.End == nil {
			return fmt.Errorf("all-day update requires start and end dates")
		}
		setDateProp(ev, ical.PropDateTimeStart, *params.Start)
		setDateProp(ev, ical.PropDateTimeEnd, *params.End)
	} else {
		if params.Start != nil {
			setDateTimeProp(ev, ical.PropDateTimeStart, *params.Start)
		}
		if params.End != nil {
			setDateTimeProp(ev, ical.PropDateTimeEnd, *params.End)
		}
	}

	// DTSTAMP is mandatory in iCalendar. Events we created before the fix
	// carry none, and go-ical refuses to encode such an event. Add it if the
	// stored copy lacks it, keep the existing one otherwise.
	ensureDTSTAMP(ev)

	// Re-serialize and PUT back
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(calData); err != nil {
		return fmt.Errorf("serializing updated event: %w", err)
	}

	putReq, err := http.NewRequestWithContext(ctx, "PUT", eventURL, bytes.NewReader(buf.Bytes()))
	if err != nil {
		return fmt.Errorf("creating PUT request: %w", err)
	}
	putReq.Header.Set("Content-Type", "text/calendar; charset=utf-8")
	putReq.SetBasicAuth(c.config.Username, c.config.Password)

	putResp, err := c.httpClient().Do(putReq)
	if err != nil {
		return fmt.Errorf("updating event: %w", err)
	}
	defer putResp.Body.Close()

	if putResp.StatusCode != 204 && putResp.StatusCode != 200 {
		return fmt.Errorf("PUT update returned %d", putResp.StatusCode)
	}

	return nil
}

// DeleteEvent deletes an event by UID.
func (c *Client) DeleteEvent(ctx context.Context, calendarID string, uid string) error {
	cal, err := c.ResolveCalendar(ctx, calendarID)
	if err != nil {
		return err
	}

	calURL, err := c.ensureURL(cal.URL)
	if err != nil {
		return fmt.Errorf("resolving calendar URL: %w", err)
	}

	eventURL := calURL
	if !strings.HasSuffix(eventURL, "/") {
		eventURL += "/"
	}
	eventURL += uid + ".ics"

	req, err := http.NewRequestWithContext(ctx, "DELETE", eventURL, nil)
	if err != nil {
		return fmt.Errorf("creating DELETE request: %w", err)
	}
	req.SetBasicAuth(c.config.Username, c.config.Password)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("deleting event: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 204 && resp.StatusCode != 200 {
		return fmt.Errorf("DELETE returned %d", resp.StatusCode)
	}

	return nil
}

// generateUID creates a random UID for new events.
func generateUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// Fallback: not cryptographically strong, but avoids empty UID.
		// We mix in time and a process-local counter using binary operations.
		t := time.Now().UnixNano()
		binary.LittleEndian.PutUint64(b[0:8], uint64(t))
		// Remaining bytes stay as-is.
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// buildICalEvent constructs an iCal string for a new event.
func buildICalEvent(uid string, params CreateParams) string {
	var buf bytes.Buffer
	buf.WriteString("BEGIN:VCALENDAR\r\n")
	buf.WriteString("VERSION:2.0\r\n")
	buf.WriteString("PRODID:-//gregor//CalDAV//EN\r\n")
	buf.WriteString("BEGIN:VEVENT\r\n")
	buf.WriteString(fmt.Sprintf("UID:%s\r\n", uid))
	buf.WriteString(fmt.Sprintf("DTSTAMP:%s\r\n", dtstampValue()))
	buf.WriteString(fmt.Sprintf("SUMMARY:%s\r\n", escapeICalText(params.Summary)))
	if params.AllDay {
		// VALUE=DATE carries the day only; a UTC timestamp would move the
		// event into a time slot. DTEND is the day after, exclusive.
		buf.WriteString(fmt.Sprintf("DTSTART;VALUE=DATE:%s\r\n", params.Start.Format("20060102")))
		buf.WriteString(fmt.Sprintf("DTEND;VALUE=DATE:%s\r\n", params.End.Format("20060102")))
	} else {
		buf.WriteString(fmt.Sprintf("DTSTART:%s\r\n", formatICalTime(params.Start)))
		buf.WriteString(fmt.Sprintf("DTEND:%s\r\n", formatICalTime(params.End)))
	}
	if params.Description != "" {
		buf.WriteString(fmt.Sprintf("DESCRIPTION:%s\r\n", escapeICalText(params.Description)))
	}
	if params.Location != "" {
		buf.WriteString(fmt.Sprintf("LOCATION:%s\r\n", escapeICalText(params.Location)))
	}
	if params.AlarmMinutes != nil {
		buf.WriteString("BEGIN:VALARM\r\n")
		buf.WriteString("ACTION:DISPLAY\r\n")
		buf.WriteString(fmt.Sprintf("TRIGGER:-PT%dM\r\n", *params.AlarmMinutes))
		buf.WriteString("DESCRIPTION:Reminder\r\n")
		buf.WriteString("END:VALARM\r\n")
	}
	buf.WriteString("END:VEVENT\r\n")
	buf.WriteString("END:VCALENDAR\r\n")
	return buf.String()
}

// dtstampValue formats the current time for DTSTAMP.
func dtstampValue() string {
	return time.Now().UTC().Format("20060102T150405Z")
}

// ensureDTSTAMP adds a DTSTAMP property when the event has none. iCalendar
// requires it, and go-ical refuses to encode an event without it.
func ensureDTSTAMP(ev ical.Event) {
	if len(ev.Props[ical.PropDateTimeStamp]) > 0 {
		return
	}
	p := ical.NewProp(ical.PropDateTimeStamp)
	p.Value = dtstampValue()
	ev.Props.Set(p)
}

// formatICalTime formats a time.Time for iCal DTSTART/DTEND.
func formatICalTime(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

// escapeICalText escapes special characters in iCal text values.
func escapeICalText(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, ";", "\\;")
	s = strings.ReplaceAll(s, ",", "\\,")
	s = strings.ReplaceAll(s, "\n", "\\n")
	return s
}

// setDateProp sets a VALUE=DATE property on an event component.
func setDateProp(ev ical.Event, propName string, t time.Time) {
	prop := ical.NewProp(propName)
	prop.SetValueType(ical.ValueDate)
	prop.Value = t.Format("20060102")
	ev.Props.Set(prop)
}

// setDateTimeProp sets a date-time property on an event component.
func setDateTimeProp(ev ical.Event, propName string, t time.Time) {
	prop := ical.NewProp(propName)
	prop.Value = t.UTC().Format("20060102T150405Z")
	ev.Props.Set(prop)
}
