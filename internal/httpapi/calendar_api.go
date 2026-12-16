package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gurucoyote/kronach/internal/caldav"
	"github.com/gurucoyote/kronach/internal/tracker"
)

// CalendarBackend is the part of the CalDAV client the HTTP layer uses.
type CalendarBackend interface {
	ListCalendars(ctx context.Context) ([]caldav.Calendar, error)
	ListCalendarsWithSharing(ctx context.Context) ([]caldav.Calendar, error)
	ListEvents(ctx context.Context, calendarID string, start, end time.Time) ([]caldav.EventSummary, error)
	CreateEvent(ctx context.Context, calendarID string, params caldav.CreateParams) (string, error)
	UpdateEvent(ctx context.Context, calendarID, uid string, params caldav.UpdateParams) error
	DeleteEvent(ctx context.Context, calendarID, uid string) error
	FindEventCalendar(ctx context.Context, uidPrefix string) (string, string, error)
}

var errCalendarNotConfigured = errors.New("calendar is not configured")

func (s *Server) calendar() (CalendarBackend, error) {
	if s.Calendar == nil {
		return nil, errCalendarNotConfigured
	}
	return s.Calendar, nil
}

func writeCalendarError(w http.ResponseWriter, err error) {
	if errors.Is(err, errCalendarNotConfigured) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}

func parseCalendarDate(raw string) (time.Time, error) {
	parsed, err := time.ParseInLocation(tracker.DateLayout, raw, time.Local)
	if err != nil {
		return time.Time{}, errors.New("date must be YYYY-MM-DD")
	}
	return parsed, nil
}

// parseCalendarMoment accepts a bare date or a local date-time; the bool
// reports a bare date (which keeps the inclusive end-of-day behaviour).
func parseCalendarMoment(raw string) (time.Time, bool, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04", "2006-01-02T15:04"} {
		if parsed, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return parsed, false, nil
		}
	}
	parsed, err := time.ParseInLocation(tracker.DateLayout, raw, time.Local)
	if err != nil {
		return time.Time{}, false, errors.New("date must be YYYY-MM-DD or YYYY-MM-DD HH:MM")
	}
	return parsed, true, nil
}

func (s *Server) defaultCalendarName(ctx context.Context, backend CalendarBackend) (string, error) {
	cals, err := backend.ListCalendars(ctx)
	if err != nil {
		return "", err
	}
	if len(cals) == 0 {
		return "", errors.New("no calendar available")
	}
	return cals[0].Name, nil
}

// ---------------------------------------------------------------- API ---

func (s *Server) handleCalendarList(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	backend, err := s.calendar()
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	cals, err := backend.ListCalendarsWithSharing(r.Context())
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	if cals == nil {
		cals = []caldav.Calendar{}
	}
	writeJSON(w, http.StatusOK, cals)
}

func (s *Server) handleCalendarEvents(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	backend, err := s.calendar()
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	q := r.URL.Query()
	now := s.Now().In(time.Local)
	from := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, 8)
	if raw := q.Get("from"); raw != "" {
		from, _, err = parseCalendarMoment(raw)
		if err != nil {
			writeError(w, tracker.ErrInvalid)
			return
		}
		day := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.Local)
		end = day.AddDate(0, 0, 8)
	}
	if raw := q.Get("to"); raw != "" {
		toDate, dateOnly, err := parseCalendarMoment(raw)
		if err != nil {
			writeError(w, tracker.ErrInvalid)
			return
		}
		if dateOnly {
			end = toDate.AddDate(0, 0, 1)
		} else {
			end = toDate
		}
	}
	if end.Before(from) {
		writeError(w, tracker.ErrInvalid)
		return
	}

	calendarName := q.Get("calendar")
	if calendarName == "" {
		calendarName, err = s.defaultCalendarName(r.Context(), backend)
		if err != nil {
			writeCalendarError(w, err)
			return
		}
	}
	events, err := backend.ListEvents(r.Context(), calendarName, from, end)
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	if events == nil {
		events = []caldav.EventSummary{}
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleCalendarCreate(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	backend, err := s.calendar()
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	var req struct {
		Calendar     string `json:"calendar"`
		Summary      string `json:"summary"`
		Description  string `json:"description"`
		Location     string `json:"location"`
		Start        string `json:"start"`
		End          string `json:"end"`
		AllDay       bool   `json:"all_day"`
		AlarmMinutes *int   `json:"alarm_minutes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if strings.TrimSpace(req.Summary) == "" {
		writeError(w, tracker.ErrInvalid)
		return
	}
	start, err := parseEventMoment(req.Start, req.AllDay)
	if err != nil || req.Start == "" {
		writeError(w, tracker.ErrInvalid)
		return
	}
	end, err := parseEventMoment(req.End, req.AllDay)
	if err != nil || req.End == "" {
		writeError(w, tracker.ErrInvalid)
		return
	}
	calendarName := req.Calendar
	if calendarName == "" {
		calendarName, err = s.defaultCalendarName(r.Context(), backend)
		if err != nil {
			writeCalendarError(w, err)
			return
		}
	}
	uid, err := backend.CreateEvent(r.Context(), calendarName, caldav.CreateParams{
		Summary: req.Summary, Description: req.Description, Location: req.Location,
		Start: start, End: end, AllDay: req.AllDay, AlarmMinutes: req.AlarmMinutes,
	})
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"uid": uid})
}

func (s *Server) handleCalendarUpdate(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	backend, err := s.calendar()
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	uid := r.PathValue("uid")
	if uid == "" {
		writeError(w, tracker.ErrInvalid)
		return
	}
	var req struct {
		Calendar    string  `json:"calendar"`
		Summary     *string `json:"summary"`
		Description *string `json:"description"`
		Location    *string `json:"location"`
		Start       *string `json:"start"`
		End         *string `json:"end"`
		AllDay      *bool   `json:"all_day"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	params := caldav.UpdateParams{
		Summary: req.Summary, Description: req.Description, Location: req.Location,
		AllDay: req.AllDay,
	}
	allDay := req.AllDay != nil && *req.AllDay
	if req.AllDay == nil && ((req.Start != nil && isDateOnly(*req.Start)) || (req.End != nil && isDateOnly(*req.End))) {
		allDay = true
		params.AllDay = &allDay
	}
	if req.Start != nil {
		start, err := parseEventMoment(*req.Start, allDay)
		if err != nil {
			writeError(w, tracker.ErrInvalid)
			return
		}
		params.Start = &start
	}
	if req.End != nil {
		end, err := parseEventMoment(*req.End, allDay)
		if err != nil {
			writeError(w, tracker.ErrInvalid)
			return
		}
		params.End = &end
	}
	calendarName, fullUID, err := s.resolveEventCalendar(r, backend, uid, req.Calendar)
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	if err := backend.UpdateEvent(r.Context(), calendarName, fullUID, params); err != nil {
		writeCalendarError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"updated"}` + "\n"))
}

func (s *Server) handleCalendarDelete(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	backend, err := s.calendar()
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	uid := r.PathValue("uid")
	if uid == "" {
		writeError(w, tracker.ErrInvalid)
		return
	}
	calendarName, fullUID, err := s.resolveEventCalendar(r, backend, uid, r.URL.Query().Get("calendar"))
	if err != nil {
		writeCalendarError(w, err)
		return
	}
	if err := backend.DeleteEvent(r.Context(), calendarName, fullUID); err != nil {
		writeCalendarError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resolveEventCalendar(r *http.Request, backend CalendarBackend, uid, calendarName string) (string, string, error) {
	if calendarName != "" {
		return calendarName, uid, nil
	}
	foundCalendar, fullUID, err := backend.FindEventCalendar(r.Context(), uid)
	if err != nil {
		return "", "", err
	}
	return foundCalendar, fullUID, nil
}

func isDateOnly(raw string) bool {
	if len(raw) != len(tracker.DateLayout) {
		return false
	}
	_, err := time.ParseInLocation(tracker.DateLayout, raw, time.Local)
	return err == nil
}

func parseEventMoment(raw string, allDay bool) (time.Time, error) {
	if allDay {
		return parseCalendarDate(raw)
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, errors.New("time must be RFC3339")
	}
	return parsed, nil
}

// parseHourMinute combines a local date and a HH:MM time into one instant.
func parseHourMinute(date time.Time, clock string) (time.Time, error) {
	parts := strings.Split(clock, ":")
	if len(parts) != 2 {
		return time.Time{}, errors.New("time must be HH:MM")
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return time.Time{}, errors.New("time must be HH:MM")
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return time.Time{}, errors.New("time must be HH:MM")
	}
	return time.Date(date.Year(), date.Month(), date.Day(), hour, minute, 0, 0, time.Local), nil
}
