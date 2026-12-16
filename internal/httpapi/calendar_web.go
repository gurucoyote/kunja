package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gurucoyote/kronach/internal/caldav"
	"github.com/gurucoyote/kronach/internal/tracker"
)

type calendarTabView struct {
	Name        string
	Ref         string
	Label       string
	Meta        string
	OptionLabel string
	AriaLabel   string
	Current     bool
}

type calendarEntry struct {
	cal         caldav.Calendar
	ref         string
	label       string
	meta        string
	optionLabel string
	ariaLabel   string
}

type calendarEventRow struct {
	UID           string
	Calendar      string
	CalendarLabel string
	Summary       string
	AriaLabel     string
	TimeLabel     string
	Location      string
}

type calendarDay struct {
	Date   string
	Events []calendarEventRow
}

// calendarIsShared reports whether at least two users can see the calendar:
// a foreign calendar is shared with this account, and an owned calendar with
// at least one accepted share is shared with that person.
func calendarIsShared(c caldav.Calendar) bool {
	if c.Foreign {
		return true
	}
	for _, share := range c.Shares {
		if share.Accepted {
			return true
		}
	}
	return false
}

// calendarShortID matches the CLI's short display identifier derived from the
// calendar URL. It is used to disambiguate duplicate display names.
func calendarShortID(c caldav.Calendar) string {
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

func calendarNameKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func ownerMatchesUser(owner, userName string) bool {
	userName = strings.ToLower(strings.TrimSpace(userName))
	if userName == "" {
		return false
	}
	words := strings.Fields(strings.ToLower(owner))
	return len(words) > 0 && strings.HasPrefix(words[0], userName)
}

func calendarOwnerLabel(c caldav.Calendar, users []tracker.User, currentUserName string) string {
	owner := strings.TrimSpace(c.Owner)
	if owner != "" {
		best := ""
		for _, user := range users {
			name := strings.TrimSpace(user.Name)
			if ownerMatchesUser(owner, name) && len(name) > len(best) {
				best = name
			}
		}
		if best != "" {
			return best
		}
		return owner
	}
	if !c.Foreign && strings.TrimSpace(currentUserName) != "" {
		return strings.TrimSpace(currentUserName)
	}
	if c.Foreign {
		return "anderes Konto"
	}
	return "?"
}

func calendarShareCount(c caldav.Calendar) int {
	count := len(c.Shares)
	if c.Foreign {
		count++
	}
	return count
}

func calendarMeta(c caldav.Calendar, users []tracker.User, currentUserName string) string {
	owner := calendarOwnerLabel(c, users, currentUserName)
	count := calendarShareCount(c)
	if count > 0 {
		return fmt.Sprintf("%s, geteilt (%d)", owner, count)
	}
	return owner
}

func buildCalendarEntries(cals []caldav.Calendar, users []tracker.User, currentUserName string) []calendarEntry {
	counts := make(map[string]int, len(cals))
	for _, cal := range cals {
		counts[calendarNameKey(cal.Name)]++
	}
	nameSet := make(map[string]bool, len(cals))
	for _, cal := range cals {
		nameSet[calendarNameKey(cal.Name)] = true
	}
	used := make(map[string]bool, len(cals))
	entries := make([]calendarEntry, len(cals))
	for i, cal := range cals {
		dup := counts[calendarNameKey(cal.Name)] > 1
		ref := cal.Name
		id := calendarShortID(cal)
		if dup {
			ref = id
			if ref == "" || ref == "?" || strings.EqualFold(ref, cal.Name) || nameSet[calendarNameKey(ref)] || used[calendarNameKey(ref)] {
				if cal.URL != "" {
					ref = cal.URL
				}
			}
		}
		used[calendarNameKey(ref)] = true
		label := cal.Name
		if dup {
			label = fmt.Sprintf("%s [%s]", cal.Name, id)
		}
		meta := calendarMeta(cal, users, currentUserName)
		optionLabel := label
		ariaLabel := label
		if meta != "" {
			optionLabel = label + " - " + meta
			ariaLabel = label + ", " + meta
		}
		entries[i] = calendarEntry{
			cal: cal, ref: ref, label: label, meta: meta,
			optionLabel: optionLabel, ariaLabel: ariaLabel,
		}
	}
	return entries
}

func findCalendarEntry(entries []calendarEntry, selected string) int {
	for i, entry := range entries {
		if entry.ref == selected {
			return i
		}
	}
	for i, entry := range entries {
		if strings.EqualFold(entry.cal.Name, selected) {
			return i
		}
	}
	return -1
}

type calendarPage struct {
	AppTitle      string
	BasePath      string
	Configured    bool
	SharedView    bool
	Message       string
	Error         string
	Context       string
	Calendars     []calendarTabView
	MoreCalendars []calendarTabView
	FormCalendars []calendarTabView
	Calendar      string
	From          string
	To            string
	PrevFrom      string
	NextFrom      string
	ShowCalendar  bool
	Days          []calendarDay
}

type eventEditPage struct {
	AppTitle    string
	BasePath    string
	Configured  bool
	Message     string
	Error       string
	Calendar    string
	UID         string
	Summary     string
	Description string
	Location    string
	Date        string
	StartTime   string
	EndTime     string
	AllDay      bool
}

func (s *Server) webCalendar(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	page := calendarPage{
		AppTitle: s.appTitle(),
		BasePath: s.webBase(),
		Context:  "Kalender",
		Message:  r.URL.Query().Get("msg"),
		From:     r.URL.Query().Get("from"),
	}
	backend, err := s.calendar()
	if err != nil {
		renderTemplate(w, "calendar.html", page)
		return
	}
	page.Configured = true
	ctx := r.Context()
	cals, err := backend.ListCalendarsWithSharing(ctx)
	if err != nil {
		page.Error = "Kalender nicht erreichbar: " + err.Error()
		renderTemplate(w, "calendar.html", page)
		return
	}
	selected := r.URL.Query().Get("calendar")
	page.SharedView = selected == ""
	page.Calendar = selected
	users, _ := s.Store.ListUsers(ctx)
	entries := buildCalendarEntries(cals, users, user.Name)
	selectedIdx := -1
	if !page.SharedView {
		selectedIdx = findCalendarEntry(entries, selected)
		if selectedIdx >= 0 {
			page.Calendar = entries[selectedIdx].ref
			page.Context = entries[selectedIdx].label
		} else {
			page.Context = selected
		}
	} else {
		page.Context = "Alle geteilten"
	}

	now := s.Now().In(time.Local)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	if raw := r.URL.Query().Get("from"); raw != "" {
		parsed, err := parseCalendarDate(raw)
		if err != nil {
			page.Error = "Datum muss YYYY-MM-DD sein."
			renderTemplate(w, "calendar.html", page)
			return
		}
		from = parsed
	}
	toDate := from.AddDate(0, 0, 7)
	end := toDate.AddDate(0, 0, 1)
	page.From = from.Format(tracker.DateLayout)
	page.To = toDate.Format(tracker.DateLayout)
	page.PrevFrom = from.AddDate(0, 0, -7).Format(tracker.DateLayout)
	page.NextFrom = from.AddDate(0, 0, 7).Format(tracker.DateLayout)

	eventsByCalendar := make(map[string][]caldav.EventSummary, len(entries))
	hasEvents := make(map[string]bool, len(entries))
	for _, entry := range entries {
		events, err := backend.ListEvents(ctx, entry.ref, from, end)
		if err != nil {
			page.Error = "Kalender nicht erreichbar: " + err.Error()
			renderTemplate(w, "calendar.html", page)
			return
		}
		eventsByCalendar[entry.ref] = events
		if len(events) > 0 {
			hasEvents[entry.ref] = true
		}
	}
	for i, entry := range entries {
		tab := calendarTabView{
			Name: entry.cal.Name, Ref: entry.ref, Label: entry.label, Meta: entry.meta,
			OptionLabel: entry.optionLabel, AriaLabel: entry.ariaLabel, Current: i == selectedIdx,
		}
		if hasEvents[entry.ref] {
			page.Calendars = append(page.Calendars, tab)
		} else {
			page.MoreCalendars = append(page.MoreCalendars, tab)
		}
	}
	formCalendar := ""
	if selectedIdx >= 0 {
		formCalendar = entries[selectedIdx].ref
	}
	if formCalendar == "" {
		for i, entry := range entries {
			if calendarIsShared(entry.cal) {
				formCalendar = entries[i].ref
				break
			}
		}
	}
	if formCalendar == "" && len(entries) > 0 {
		formCalendar = entries[0].ref
	}
	for _, entry := range entries {
		page.FormCalendars = append(page.FormCalendars, calendarTabView{
			Name: entry.cal.Name, Ref: entry.ref, Label: entry.label, Meta: entry.meta,
			OptionLabel: entry.optionLabel, AriaLabel: entry.ariaLabel, Current: entry.ref == formCalendar,
		})
	}

	page.ShowCalendar = page.SharedView
	byDay := map[string][]calendarEventRow{}
	for i, entry := range entries {
		if page.SharedView {
			if !calendarIsShared(entry.cal) {
				continue
			}
		} else if i != selectedIdx {
			continue
		}
		for _, ev := range eventsByCalendar[entry.ref] {
			date := eventDate(ev.Start)
			if date == "" {
				continue
			}
			row := calendarEventRow{
				UID: ev.UID, Calendar: entry.ref, CalendarLabel: entry.label,
				Summary: ev.Summary, TimeLabel: eventTimeLabel(ev), Location: ev.Location,
			}
			row.AriaLabel = row.TimeLabel + ": " + ev.Summary
			if page.ShowCalendar && entry.ariaLabel != "" {
				row.AriaLabel += ", " + entry.ariaLabel
			}
			if ev.Location != "" {
				row.AriaLabel += ", " + ev.Location
			}
			byDay[date] = append(byDay[date], row)
		}
	}
	for day := from; !day.After(toDate); day = day.AddDate(0, 0, 1) {
		key := day.Format(tracker.DateLayout)
		rows := byDay[key]
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].TimeLabel < rows[j].TimeLabel })
		page.Days = append(page.Days, calendarDay{Date: key, Events: rows})
	}
	renderTemplate(w, "calendar.html", page)
}

func eventDate(stamp string) string {
	if len(stamp) >= 10 {
		return stamp[:10]
	}
	return ""
}

func eventTimeLabel(ev caldav.EventSummary) string {
	if ev.AllDay || len(ev.Start) == 10 {
		if last := caldav.AllDayLastDay(ev.Start, ev.End); last != "" && last != eventDate(ev.Start) {
			return "ganztägig bis " + last
		}
		return "ganztägig"
	}
	start, err := time.Parse(time.RFC3339, ev.Start)
	if err != nil {
		return ev.Start
	}
	if end, err := time.Parse(time.RFC3339, ev.End); err == nil {
		if end.Year() == start.Year() && end.YearDay() == start.YearDay() {
			return start.Format("15:04") + "-" + end.Format("15:04")
		}
		return start.Format("15:04") + "-" + end.Format("2006-01-02 15:04")
	}
	return start.Format("15:04")
}

func (s *Server) webCalendarCreate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentWebUser(w, r); !ok {
		return
	}
	backend, err := s.calendar()
	if err != nil {
		s.redirectCalendar(w, r, "", "Fehler: "+err.Error())
		return
	}
	_ = r.ParseForm()
	calendarName := r.FormValue("calendar")
	from := strings.TrimSpace(r.FormValue("from"))
	redirectName := calendarName
	if r.FormValue("return") == "shared" {
		redirectName = sharedReturnTarget(r.Context(), backend, calendarName)
	}
	summary := strings.TrimSpace(r.FormValue("summary"))
	start, end, allDay, err := formEventTimes(r)
	if err != nil || summary == "" {
		s.redirectCalendarFrom(w, r, redirectName, from, "Fehler: Titel und gueltige Zeitangaben noetig.")
		return
	}
	if _, err := backend.CreateEvent(r.Context(), calendarName, caldav.CreateParams{
		Summary: summary, Description: r.FormValue("description"),
		Location: r.FormValue("location"), Start: start, End: end, AllDay: allDay,
	}); err != nil {
		s.redirectCalendarFrom(w, r, redirectName, from, "Fehler: "+err.Error())
		return
	}
	s.redirectCalendarFrom(w, r, redirectName, from, "Termin gespeichert")
}

// sharedReturnTarget keeps the created calendar as the redirect target unless
// the request came from the shared view and the calendar is visible there; in
// that case an empty target returns to the shared view.
func sharedReturnTarget(ctx context.Context, backend CalendarBackend, calendarName string) string {
	if calendarName == "" {
		return ""
	}
	cals, err := backend.ListCalendarsWithSharing(ctx)
	if err != nil {
		return calendarName
	}
	for _, entry := range buildCalendarEntries(cals, nil, "") {
		if entry.ref == calendarName || strings.EqualFold(entry.cal.Name, calendarName) {
			if calendarIsShared(entry.cal) {
				return ""
			}
			return entry.ref
		}
	}
	return calendarName
}

func (s *Server) webCalendarEvent(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentWebUser(w, r); !ok {
		return
	}
	page := eventEditPage{
		AppTitle: s.appTitle(),
		BasePath: s.webBase(),
		Message:  r.URL.Query().Get("msg"),
		Calendar: r.URL.Query().Get("calendar"),
		UID:      r.URL.Query().Get("uid"),
	}
	backend, err := s.calendar()
	if err != nil {
		renderTemplate(w, "calendar_event.html", page)
		return
	}
	page.Configured = true
	event, err := findEvent(r, backend, page.Calendar, page.UID)
	if err != nil {
		page.Error = "Termin nicht gefunden."
		w.WriteHeader(http.StatusNotFound)
		renderTemplate(w, "calendar_event.html", page)
		return
	}
	page.Summary = event.Summary
	page.Description = event.Description
	page.Location = event.Location
	if event.AllDay || len(event.Start) == 10 {
		page.AllDay = true
		page.Date = eventDate(event.Start)
	} else if start, err := time.Parse(time.RFC3339, event.Start); err == nil {
		page.Date = start.In(time.Local).Format(tracker.DateLayout)
		page.StartTime = start.In(time.Local).Format("15:04")
		if end, err := time.Parse(time.RFC3339, event.End); err == nil {
			page.EndTime = end.In(time.Local).Format("15:04")
		}
	}
	renderTemplate(w, "calendar_event.html", page)
}

func findEvent(r *http.Request, backend CalendarBackend, calendarName, uid string) (caldav.EventSummary, error) {
	now := time.Now().In(time.Local)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(-1, 0, 0)
	to := from.AddDate(2, 0, 0)
	events, err := backend.ListEvents(r.Context(), calendarName, from, to)
	if err != nil {
		return caldav.EventSummary{}, err
	}
	for _, ev := range events {
		if ev.UID == uid || strings.HasPrefix(ev.UID, uid) {
			return ev, nil
		}
	}
	return caldav.EventSummary{}, errors.New("event not found")
}

func (s *Server) webCalendarUpdate(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentWebUser(w, r); !ok {
		return
	}
	backend, err := s.calendar()
	if err != nil {
		s.redirectCalendar(w, r, "", "Fehler: "+err.Error())
		return
	}
	_ = r.ParseForm()
	calendarName := r.FormValue("calendar")
	uid := r.FormValue("uid")
	summary := strings.TrimSpace(r.FormValue("summary"))
	start, end, allDay, err := formEventTimes(r)
	if err != nil || summary == "" || uid == "" {
		s.redirectCalendar(w, r, calendarName, "Fehler: Titel und gueltige Zeitangaben noetig.")
		return
	}
	description := r.FormValue("description")
	location := r.FormValue("location")
	if err := backend.UpdateEvent(r.Context(), calendarName, uid, caldav.UpdateParams{
		Summary: &summary, Description: &description, Location: &location,
		Start: &start, End: &end, AllDay: &allDay,
	}); err != nil {
		s.redirectCalendar(w, r, calendarName, "Fehler: "+err.Error())
		return
	}
	s.redirectCalendar(w, r, calendarName, "Termin gespeichert")
}

func (s *Server) webCalendarDelete(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentWebUser(w, r); !ok {
		return
	}
	backend, err := s.calendar()
	if err != nil {
		s.redirectCalendar(w, r, "", "Fehler: "+err.Error())
		return
	}
	_ = r.ParseForm()
	calendarName := r.FormValue("calendar")
	uid := r.FormValue("uid")
	if uid == "" {
		s.redirectCalendar(w, r, calendarName, "Fehler: Termin fehlt.")
		return
	}
	if err := backend.DeleteEvent(r.Context(), calendarName, uid); err != nil {
		s.redirectCalendar(w, r, calendarName, "Fehler: "+err.Error())
		return
	}
	s.redirectCalendar(w, r, calendarName, "Termin gelöscht")
}

func formEventTimes(r *http.Request) (time.Time, time.Time, bool, error) {
	date, err := parseCalendarDate(r.FormValue("date"))
	if err != nil {
		return time.Time{}, time.Time{}, false, err
	}
	allDay := r.FormValue("all_day") != ""
	if allDay {
		return date, date.AddDate(0, 0, 1), true, nil
	}
	start, err := parseHourMinute(date, r.FormValue("start_time"))
	if err != nil {
		return time.Time{}, time.Time{}, false, err
	}
	end, err := parseHourMinute(date, r.FormValue("end_time"))
	if err != nil {
		return time.Time{}, time.Time{}, false, err
	}
	if !end.After(start) {
		return time.Time{}, time.Time{}, false, errors.New("end must be after start")
	}
	return start, end, false, nil
}

func (s *Server) redirectCalendar(w http.ResponseWriter, r *http.Request, calendarName, msg string) {
	s.redirectCalendarFrom(w, r, calendarName, "", msg)
}

func (s *Server) redirectCalendarFrom(w http.ResponseWriter, r *http.Request, calendarName, from, msg string) {
	values := url.Values{}
	if calendarName != "" {
		values.Set("calendar", calendarName)
	}
	if from != "" {
		if _, err := parseCalendarDate(from); err == nil {
			values.Set("from", from)
		}
	}
	values.Set("msg", msg)
	http.Redirect(w, r, s.path("/calendar?"+values.Encode()), http.StatusSeeOther)
}
