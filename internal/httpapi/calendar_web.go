package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/gurucoyote/kronach/internal/caldav"
	"github.com/gurucoyote/kronach/internal/tracker"
)

type calendarTabView struct {
	Name    string
	Current bool
}

type calendarEventRow struct {
	UID       string
	Calendar  string
	Summary   string
	AriaLabel string
	TimeLabel string
	Location  string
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
	if _, ok := s.currentWebUser(w, r); !ok {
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
	page.Calendar = selected
	page.SharedView = selected == ""
	if page.SharedView {
		page.Context = "Alle geteilten"
	} else {
		page.Context = selected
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

	eventsByCalendar := make(map[string][]caldav.EventSummary, len(cals))
	hasEvents := make(map[string]bool, len(cals))
	for _, cal := range cals {
		events, err := backend.ListEvents(ctx, cal.Name, from, end)
		if err != nil {
			page.Error = "Kalender nicht erreichbar: " + err.Error()
			renderTemplate(w, "calendar.html", page)
			return
		}
		eventsByCalendar[cal.Name] = events
		if len(events) > 0 {
			hasEvents[cal.Name] = true
		}
	}
	for _, cal := range cals {
		tab := calendarTabView{Name: cal.Name, Current: !page.SharedView && cal.Name == selected}
		if hasEvents[cal.Name] {
			page.Calendars = append(page.Calendars, tab)
		} else {
			page.MoreCalendars = append(page.MoreCalendars, tab)
		}
	}
	formCalendar := selected
	if formCalendar == "" {
		for _, cal := range cals {
			if calendarIsShared(cal) {
				formCalendar = cal.Name
				break
			}
		}
	}
	if formCalendar == "" && len(cals) > 0 {
		formCalendar = cals[0].Name
	}
	for _, cal := range cals {
		page.FormCalendars = append(page.FormCalendars, calendarTabView{
			Name: cal.Name, Current: cal.Name == formCalendar,
		})
	}

	page.ShowCalendar = page.SharedView
	byDay := map[string][]calendarEventRow{}
	for _, cal := range cals {
		if page.SharedView {
			if !calendarIsShared(cal) {
				continue
			}
		} else if cal.Name != selected {
			continue
		}
		for _, ev := range eventsByCalendar[cal.Name] {
			date := eventDate(ev.Start)
			if date == "" {
				continue
			}
			row := calendarEventRow{
				UID: ev.UID, Calendar: cal.Name, Summary: ev.Summary,
				TimeLabel: eventTimeLabel(ev), Location: ev.Location,
			}
			row.AriaLabel = row.TimeLabel + ": " + ev.Summary
			if page.ShowCalendar && cal.Name != "" {
				row.AriaLabel += ", " + cal.Name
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
	summary := strings.TrimSpace(r.FormValue("summary"))
	start, end, allDay, err := formEventTimes(r)
	if err != nil || summary == "" {
		s.redirectCalendar(w, r, calendarName, "Fehler: Titel und gueltige Zeitangaben noetig.")
		return
	}
	if _, err := backend.CreateEvent(r.Context(), calendarName, caldav.CreateParams{
		Summary: summary, Description: r.FormValue("description"),
		Location: r.FormValue("location"), Start: start, End: end, AllDay: allDay,
	}); err != nil {
		s.redirectCalendar(w, r, calendarName, "Fehler: "+err.Error())
		return
	}
	s.redirectCalendar(w, r, calendarName, "Termin gespeichert")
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
	values := url.Values{}
	if calendarName != "" {
		values.Set("calendar", calendarName)
	}
	values.Set("msg", msg)
	http.Redirect(w, r, s.path("/calendar?"+values.Encode()), http.StatusSeeOther)
}
