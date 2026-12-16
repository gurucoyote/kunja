package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type calendarInfo struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	URL     string          `json:"url"`
	Color   string          `json:"color"`
	Foreign bool            `json:"foreign,omitempty"`
	Owner   string          `json:"owner,omitempty"`
	Shares  []calendarShare `json:"shares,omitempty"`
}

type calendarShare struct {
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	Access   string `json:"access"`
	Accepted bool   `json:"accepted"`
}

type calendarEvent struct {
	UID         string `json:"uid"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	Start       string `json:"start"`
	End         string `json:"end"`
	Location    string `json:"location"`
	AllDay      bool   `json:"all_day"`
	Calendar    string `json:"calendar"`
}

type calendarAPIClient struct {
	base  string
	token string
	http  *http.Client
}

func newCalendarAPIClient(base, token string) *calendarAPIClient {
	return &calendarAPIClient{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http:  &http.Client{Timeout: 60 * time.Second},
	}
}

func currentCalendarClient() (*calendarAPIClient, error) {
	base := configBaseURL()
	token := viper.GetString("token")
	if base == "" || token == "" {
		return nil, fmt.Errorf("missing baseurl or token; run kh login first")
	}
	return newCalendarAPIClient(base, token), nil
}

func (c *calendarAPIClient) request(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(raw, &payload); err == nil && payload.Error != "" {
			return nil, resp.StatusCode, fmt.Errorf("status %d: %s", resp.StatusCode, payload.Error)
		}
		return nil, resp.StatusCode, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, resp.StatusCode, nil
}

func (c *calendarAPIClient) calendars(ctx context.Context) ([]calendarInfo, error) {
	raw, _, err := c.request(ctx, http.MethodGet, "/api/calendar/calendars", nil)
	if err != nil {
		return nil, err
	}
	var out []calendarInfo
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *calendarAPIClient) events(ctx context.Context, calendar, from, to string) ([]calendarEvent, error) {
	values := url.Values{}
	if calendar != "" {
		values.Set("calendar", calendar)
	}
	if from != "" {
		values.Set("from", from)
	}
	if to != "" {
		values.Set("to", to)
	}
	path := "/api/calendar/events"
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	raw, _, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	var out []calendarEvent
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *calendarAPIClient) create(ctx context.Context, payload map[string]any) (string, error) {
	raw, _, err := c.request(ctx, http.MethodPost, "/api/calendar/events", payload)
	if err != nil {
		return "", err
	}
	var out struct {
		UID string `json:"uid"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	return out.UID, nil
}

func (c *calendarAPIClient) update(ctx context.Context, uid string, patch map[string]any) error {
	_, _, err := c.request(ctx, http.MethodPatch, "/api/calendar/events/"+url.PathEscape(uid), patch)
	return err
}

func (c *calendarAPIClient) delete(ctx context.Context, calendar, uid string) error {
	path := "/api/calendar/events/" + url.PathEscape(uid)
	if calendar != "" {
		path += "?calendar=" + url.QueryEscape(calendar)
	}
	_, _, err := c.request(ctx, http.MethodDelete, path, nil)
	return err
}

// ------------------------------------------------------------ helpers ---

type eventInput struct {
	Calendar     string
	Summary      string
	Start        string
	End          string
	Description  string
	Location     string
	AlarmMinutes int
	AllDay       bool
	AllDaySet    bool
}

// parseWhen reads the date forms a person types: bare dates as well as
// local date-times, RFC3339 and the German dotted forms.
func parseWhen(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	for _, layout := range []string{
		"2006-01-02 15:04", "2006-01-02T15:04:05", "2006-01-02T15:04",
		time.RFC3339, "2006-01-02", "02.01.2006", "02.01.2006 15:04",
	} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("%q is not a date (YYYY-MM-DD or YYYY-MM-DD HH:MM)", s)
}

// isBareDate reports a date without a time: all-day by convention.
func isBareDate(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 10 {
		return false
	}
	_, err := time.ParseInLocation("2006-01-02", s, time.Local)
	return err == nil
}

func offsetSuffix(t time.Time) string {
	_, offset := t.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	return fmt.Sprintf("%s%02d:%02d", sign, offset/3600, (offset%3600)/60)
}

func localRFC3339(t time.Time) string {
	return t.Format("2006-01-02T15:04:05") + offsetSuffix(t)
}

func buildCreateEventPayload(in eventInput) (map[string]any, error) {
	if strings.TrimSpace(in.Summary) == "" {
		return nil, fmt.Errorf("summary is required")
	}
	start, err := parseWhen(in.Start)
	if err != nil {
		return nil, fmt.Errorf("start: %w", err)
	}
	if start.IsZero() {
		return nil, fmt.Errorf("start is required")
	}
	end, err := parseWhen(in.End)
	if err != nil {
		return nil, fmt.Errorf("end: %w", err)
	}
	allDay := in.AllDay || isBareDate(in.Start) || (start.Hour() == 0 && start.Minute() == 0)
	if allDay {
		start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.Local)
		end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, time.Local)
		if end.IsZero() {
			end = start.AddDate(0, 0, 1)
		}
		if !end.After(start) {
			end = start.AddDate(0, 0, 1)
		}
	} else {
		if end.IsZero() {
			end = start.Add(time.Hour)
		}
		if !end.After(start) {
			return nil, fmt.Errorf("end is not after start (%s to %s)", start.Format("02.01. 15:04"), end.Format("02.01. 15:04"))
		}
	}
	payload := map[string]any{
		"summary": strings.TrimSpace(in.Summary),
		"all_day": allDay,
	}
	if allDay {
		payload["start"] = start.Format("2006-01-02")
		payload["end"] = end.Format("2006-01-02")
	} else {
		payload["start"] = localRFC3339(start)
		payload["end"] = localRFC3339(end)
	}
	if in.Calendar != "" {
		payload["calendar"] = in.Calendar
	}
	if in.Description != "" {
		payload["description"] = in.Description
	}
	if in.Location != "" {
		payload["location"] = in.Location
	}
	if in.AlarmMinutes > 0 {
		payload["alarm_minutes"] = in.AlarmMinutes
	}
	return payload, nil
}

func buildUpdateEventPayload(in eventInput) (map[string]any, error) {
	patch := map[string]any{}
	if in.Summary != "" {
		patch["summary"] = in.Summary
	}
	if in.Description != "" {
		patch["description"] = in.Description
	}
	if in.Location != "" {
		patch["location"] = in.Location
	}
	allDay := in.AllDay || isBareDate(in.Start) || isBareDate(in.End)
	if in.AllDaySet || allDay {
		patch["all_day"] = allDay
	}
	if in.Start != "" {
		start, err := parseWhen(in.Start)
		if err != nil {
			return nil, fmt.Errorf("start: %w", err)
		}
		if allDay {
			patch["start"] = start.Format("2006-01-02")
		} else {
			patch["start"] = localRFC3339(start)
		}
	}
	if in.End != "" {
		end, err := parseWhen(in.End)
		if err != nil {
			return nil, fmt.Errorf("end: %w", err)
		}
		if allDay {
			patch["end"] = end.Format("2006-01-02")
		} else {
			patch["end"] = localRFC3339(end)
		}
	}
	if len(patch) == 0 {
		return nil, fmt.Errorf("update needs at least one field (summary, description, location, start, end, all-day)")
	}
	return patch, nil
}

// resolveEventRef turns a short UID prefix into the full UID and its calendar.
// A delete may never touch a foreign calendar; without a calendar name it
// searches every own calendar, with one it checks that exact calendar.
type eventMatch struct {
	cal calendarInfo
	ev  calendarEvent
}

func resolveEventRef(ctx context.Context, c *calendarAPIClient, calendar, uidPrefix string, guardForeign bool) (string, string, error) {
	uidPrefix = strings.TrimSpace(uidPrefix)
	if uidPrefix == "" {
		return "", "", fmt.Errorf("uid is required")
	}
	cals, err := c.calendars(ctx)
	if err != nil {
		return "", "", err
	}
	if len(cals) == 0 {
		return "", "", fmt.Errorf("the CalDAV account has no calendar")
	}
	var candidates []calendarInfo
	if input := strings.TrimSpace(calendar); input != "" {
		for _, cal := range cals {
			if strings.EqualFold(cal.Name, input) {
				candidates = append(candidates, cal)
			}
		}
		if len(candidates) == 0 {
			for _, cal := range cals {
				if cal.URL != "" && strings.Contains(cal.URL, input) {
					candidates = append(candidates, cal)
				}
			}
		}
		if len(candidates) == 0 {
			return "", "", fmt.Errorf("calendar %q not found", calendar)
		}
		if len(candidates) > 1 {
			var refs []string
			for _, cal := range candidates {
				refs = append(refs, cal.Name+" ["+calendarShortID(cal)+"]")
			}
			return "", "", fmt.Errorf("calendar %q is ambiguous (%s)", calendar, strings.Join(refs, ", "))
		}
		if guardForeign && candidates[0].Foreign {
			return "", "", fmt.Errorf("calendar %q is foreign (belongs to someone else) and is not changed", calendar)
		}
	} else {
		for _, cal := range cals {
			if guardForeign && cal.Foreign {
				continue
			}
			candidates = append(candidates, cal)
		}
		if len(candidates) == 0 {
			return "", "", fmt.Errorf("all calendars belong to someone else")
		}
	}
	now := time.Now()
	from := now.AddDate(-3, 0, 0).Format("2006-01-02")
	to := now.AddDate(1, 0, 0).Format("2006-01-02")

	var matches []eventMatch
	for _, cal := range candidates {
		events, err := c.events(ctx, calendarRef(cal), from, to)
		if err != nil {
			return "", "", err
		}
		for _, ev := range events {
			if strings.HasPrefix(ev.UID, uidPrefix) {
				matches = append(matches, eventMatch{cal: cal, ev: ev})
			}
		}
	}
	switch len(matches) {
	case 0:
		return "", "", fmt.Errorf("no event found matching UID prefix %q%s", uidPrefix, calendarHint(candidates))
	case 1:
		return calendarRef(matches[0].cal), matches[0].ev.UID, nil
	default:
		var names []string
		for _, m := range matches {
			names = append(names, m.cal.Name+" ["+calendarShortID(m.cal)+"]/"+shortUID(m.ev.UID))
		}
		return "", "", fmt.Errorf("UID prefix %q is ambiguous (%s)", uidPrefix, strings.Join(names, ", "))
	}
}

func calendarHint(cals []calendarInfo) string {
	if len(cals) == 1 {
		return " in calendar " + cals[0].Name
	}
	return ""
}

func shortUID(uid string) string {
	if len(uid) > 8 {
		return uid[:8]
	}
	return uid
}

func calendarRef(c calendarInfo) string {
	if c.URL != "" {
		return c.URL
	}
	return c.Name
}

func calendarShortID(c calendarInfo) string {
	path := strings.TrimSuffix(c.URL, "/")
	if i := strings.LastIndex(path, "/"); i >= 0 {
		path = path[i+1:]
	}
	if len(path) > 8 {
		path = path[:8]
	}
	if path == "" {
		return "?"
	}
	return path
}

func calendarDisplayName(c *calendarAPIClient, ref string) string {
	cals, err := c.calendars(context.Background())
	if err == nil {
		for _, cal := range cals {
			if calendarRef(cal) == ref || strings.EqualFold(cal.Name, ref) {
				return cal.Name
			}
		}
	}
	return ref
}

func calendarSharingNote(c calendarInfo) string {
	var parts []string
	if c.Foreign {
		if strings.TrimSpace(c.Owner) != "" {
			parts = append(parts, "belongs to "+strings.TrimSpace(c.Owner))
		} else {
			parts = append(parts, "belongs to someone else")
		}
	}
	switch len(c.Shares) {
	case 0:
		if len(parts) == 0 {
			return " (private, nobody else)"
		}
	case 1:
		parts = append(parts, "shared with "+shareNote(c.Shares[0]))
	default:
		var names []string
		for _, s := range c.Shares {
			names = append(names, shareNote(s))
		}
		parts = append(parts, fmt.Sprintf("shared with %d people (%s)", len(c.Shares), strings.Join(names, ", ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

func shareNote(s calendarShare) string {
	state := ""
	if !s.Accepted {
		state = ", not accepted yet"
	}
	who := strings.TrimSpace(s.Email)
	if name := strings.TrimSpace(s.Name); name != "" && !strings.EqualFold(name, who) {
		who = fmt.Sprintf("%s (%s)", name, who)
	}
	return fmt.Sprintf("%s, %s%s", who, s.Access, state)
}

func localDate(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func eventWhen(ev calendarEvent) string {
	if ev.AllDay || len(ev.Start) == 10 {
		start := localDate(ev.Start)
		end := localDate(ev.End)
		if end != "" && end != nextDay(start) {
			return fmt.Sprintf("%s (all day, until %s)", start, end)
		}
		return start + " (all day)"
	}
	start, err := time.Parse(time.RFC3339, ev.Start)
	if err != nil {
		return ev.Start
	}
	end, endErr := time.Parse(time.RFC3339, ev.End)
	if endErr == nil {
		return fmt.Sprintf("%s %s-%s", start.Local().Format("02.01."), start.Local().Format("15:04"), end.Local().Format("15:04"))
	}
	return start.Local().Format("02.01. 15:04")
}

func nextDay(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 1).Format("2006-01-02")
}

func eventExtras(ev calendarEvent) string {
	var parts []string
	if ev.Location != "" {
		parts = append(parts, ev.Location)
	}
	if ev.Calendar != "" {
		parts = append(parts, ev.Calendar)
	}
	if ev.UID != "" {
		parts = append(parts, "uid "+shortUID(ev.UID))
	}
	if len(parts) == 0 {
		return ""
	}
	return " (" + strings.Join(parts, ", ") + ")"
}

// --------------------------------------------------------------- CLI ---

var calendarCmd = &cobra.Command{
	Use:   "calendar",
	Short: "Calendar commands against the kronach API",
}

var calendarCalendarsCmd = &cobra.Command{
	Use:   "calendars",
	Short: "List calendars",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		cals, err := c.calendars(cmd.Context())
		if err != nil {
			return err
		}
		if Verbose {
			raw, _ := json.MarshalIndent(cals, "", "  ")
			fmt.Println(string(raw))
			return nil
		}
		if len(cals) == 0 {
			fmt.Println("the CalDAV account has no calendars")
			return nil
		}
		fmt.Printf("%d %s\n", len(cals), plural(len(cals), "calendar", "calendars"))
		for _, cal := range cals {
			fmt.Printf("- %s [%s]%s\n", cal.Name, calendarShortID(cal), calendarSharingNote(cal))
		}
		return nil
	},
}

var calendarEventsCmd = &cobra.Command{
	Use:   "events",
	Short: "List events in a date range (default today to seven days ahead)",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		calendar, _ := cmd.Flags().GetString("calendar")
		fromStr, _ := cmd.Flags().GetString("from")
		toStr, _ := cmd.Flags().GetString("to")
		from, to, err := calendarRange(fromStr, toStr)
		if err != nil {
			return err
		}
		fromQuery := from.Format("2006-01-02 15:04")
		toQuery := to.Format("2006-01-02 15:04")

		var cals []calendarInfo
		if strings.TrimSpace(calendar) == "" {
			cals, err = c.calendars(cmd.Context())
			if err != nil {
				return err
			}
			if len(cals) == 0 {
				fmt.Println("the CalDAV account has no calendars")
				return nil
			}
		} else {
			cals = []calendarInfo{{Name: strings.TrimSpace(calendar)}}
		}
		var events []calendarEvent
		for _, cal := range cals {
			ref := cal.Name
			if strings.TrimSpace(calendar) == "" {
				ref = calendarRef(cal)
			}
			got, err := c.events(cmd.Context(), ref, fromQuery, toQuery)
			if err != nil {
				return err
			}
			for _, ev := range got {
				ev.Calendar = cal.Name
				events = append(events, ev)
			}
		}
		sort.Slice(events, func(i, j int) bool { return events[i].Start < events[j].Start })
		scope := strings.TrimSpace(calendar)
		if scope == "" {
			scope = "all calendars"
		}
		if len(events) == 0 {
			fmt.Printf("no events in %s from %s to %s\n", scope, from.Format("02.01.2006"), to.Format("02.01.2006"))
			return nil
		}
		fmt.Printf("%d %s in %s from %s to %s\n", len(events), plural(len(events), "event", "events"), scope, from.Format("02.01.2006"), to.Format("02.01.2006"))
		for _, ev := range events {
			fmt.Printf("- %s  %s%s\n", eventWhen(ev), ev.Summary, eventExtras(ev))
		}
		return nil
	},
}

var calendarNewCmd = &cobra.Command{
	Use:   "new",
	Short: "Create an event",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		in := eventInput{}
		in.Calendar, _ = cmd.Flags().GetString("calendar")
		in.Summary, _ = cmd.Flags().GetString("summary")
		in.Start, _ = cmd.Flags().GetString("start")
		in.End, _ = cmd.Flags().GetString("end")
		in.Description, _ = cmd.Flags().GetString("description")
		in.Location, _ = cmd.Flags().GetString("location")
		in.AlarmMinutes, _ = cmd.Flags().GetInt("alarm-minutes")
		in.AllDay, _ = cmd.Flags().GetBool("all-day")
		payload, err := buildCreateEventPayload(in)
		if err != nil {
			return err
		}
		uid, err := c.create(cmd.Context(), payload)
		if err != nil {
			return err
		}
		fmt.Printf("created event %q (uid %s)\n", in.Summary, uid)
		return nil
	},
}

var calendarUpdateCmd = &cobra.Command{
	Use:   "update <uid>",
	Short: "Update an event (short UID prefix is enough)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		in := eventInput{}
		in.Calendar, _ = cmd.Flags().GetString("calendar")
		in.Summary, _ = cmd.Flags().GetString("summary")
		in.Start, _ = cmd.Flags().GetString("start")
		in.End, _ = cmd.Flags().GetString("end")
		in.Description, _ = cmd.Flags().GetString("description")
		in.Location, _ = cmd.Flags().GetString("location")
		in.AllDay, _ = cmd.Flags().GetBool("all-day")
		in.AllDaySet = cmd.Flags().Changed("all-day")
		patch, err := buildUpdateEventPayload(in)
		if err != nil {
			return err
		}
		calendar, uid, err := resolveEventRef(cmd.Context(), c, in.Calendar, args[0], false)
		if err != nil {
			return err
		}
		patch["calendar"] = calendar
		if err := c.update(cmd.Context(), uid, patch); err != nil {
			return err
		}
		fmt.Printf("updated event in %s (uid %s)\n", calendarDisplayName(c, calendar), shortUID(uid))
		return nil
	},
}

var calendarDeleteCmd = &cobra.Command{
	Use:   "delete <uid>",
	Short: "Delete an event (short UID prefix is enough)",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		calendarFlag, _ := cmd.Flags().GetString("calendar")
		calendar, uid, err := resolveEventRef(cmd.Context(), c, calendarFlag, args[0], true)
		if err != nil {
			return err
		}
		if err := c.delete(cmd.Context(), calendar, uid); err != nil {
			return err
		}
		fmt.Printf("deleted event in %s (uid %s)\n", calendarDisplayName(c, calendar), shortUID(uid))
		return nil
	},
}

func calendarRange(fromStr, toStr string) (time.Time, time.Time, error) {
	now := time.Now()
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	to := from.AddDate(0, 0, 7)
	if strings.TrimSpace(fromStr) != "" {
		when, err := parseWhen(fromStr)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("from: %w", err)
		}
		from = when
	}
	if strings.TrimSpace(toStr) != "" {
		when, err := parseWhen(toStr)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("to: %w", err)
		}
		to = when
	}
	return from, to, nil
}

func init() {
	calendarEventsCmd.Flags().String("calendar", "", "calendar name")
	calendarEventsCmd.Flags().String("from", "", "start date YYYY-MM-DD or YYYY-MM-DD HH:MM")
	calendarEventsCmd.Flags().String("to", "", "end date (exclusive) YYYY-MM-DD or YYYY-MM-DD HH:MM")

	calendarNewCmd.Flags().String("calendar", "", "calendar name")
	calendarNewCmd.Flags().String("summary", "", "event title")
	calendarNewCmd.Flags().String("start", "", "start YYYY-MM-DD (all day) or YYYY-MM-DD HH:MM")
	calendarNewCmd.Flags().String("end", "", "end YYYY-MM-DD or YYYY-MM-DD HH:MM")
	calendarNewCmd.Flags().String("description", "", "event description")
	calendarNewCmd.Flags().String("location", "", "event location")
	calendarNewCmd.Flags().Int("alarm-minutes", 0, "reminder this many minutes before")
	calendarNewCmd.Flags().Bool("all-day", false, "all-day event")

	calendarUpdateCmd.Flags().String("calendar", "", "calendar name")
	calendarUpdateCmd.Flags().String("summary", "", "event title")
	calendarUpdateCmd.Flags().String("start", "", "start YYYY-MM-DD (all day) or YYYY-MM-DD HH:MM")
	calendarUpdateCmd.Flags().String("end", "", "end YYYY-MM-DD or YYYY-MM-DD HH:MM")
	calendarUpdateCmd.Flags().String("description", "", "event description")
	calendarUpdateCmd.Flags().String("location", "", "event location")
	calendarUpdateCmd.Flags().Bool("all-day", false, "all-day event")

	calendarDeleteCmd.Flags().String("calendar", "", "calendar name")

	calendarCmd.AddCommand(calendarCalendarsCmd, calendarEventsCmd, calendarNewCmd, calendarUpdateCmd, calendarDeleteCmd)
	rootCmd.AddCommand(calendarCmd)
}

func plural(n int, singular, many string) string {
	if n == 1 {
		return singular
	}
	return many
}
