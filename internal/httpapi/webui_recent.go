package httpapi

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gurucoyote/kronach/internal/tracker"
)

type recentRow struct {
	ID        int64
	Title     string
	AriaLabel string
	StateWord string
	Waiting   string
	Date      string
	Project   string
}

type recentPage struct {
	AppTitle    string
	BasePath    string
	Context     string
	AllCurrent  bool
	TotalCount  int
	Tabs        []tabView
	WaitingRows []recentRow
	ClosedRows  []recentRow
	Message     string
}

func (s *Server) webRecent(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentWebUser(w, r); !ok {
		return
	}
	ctx := r.Context()
	today := s.Now().Format(tracker.DateLayout)

	projects, err := s.Store.ListProjects(ctx, false)
	if err != nil {
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}
	projectTitles := make(map[int64]string, len(projects))
	for _, p := range projects {
		projectTitles[p.ID] = p.Title
	}
	var projectID int64
	if raw := r.URL.Query().Get("project"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			http.Error(w, "Unbekanntes Projekt", http.StatusNotFound)
			return
		}
		if _, exists := projectTitles[id]; !exists {
			http.Error(w, "Unbekanntes Projekt", http.StatusNotFound)
			return
		}
		projectID = id
	}

	openTasks, err := s.Store.ListTasks(ctx, tracker.Filter{View: "open", Today: today})
	if err != nil {
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}
	counts := make(map[int64]int)
	for _, t := range openTasks {
		counts[t.ProjectID]++
	}

	names, err := s.userNames(ctx)
	if err != nil {
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}

	filter := tracker.Filter{View: "recent", Today: today, Now: s.Now()}
	if projectID != 0 {
		filter.ProjectID = &projectID
	}
	recent, err := s.Store.ListTasks(ctx, filter)
	if err != nil {
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}

	page := recentPage{
		AppTitle:   s.appTitle(),
		BasePath:   s.webBase(),
		Context:    "Alle Projekte",
		AllCurrent: projectID == 0,
		TotalCount: len(openTasks),
		Message:    r.URL.Query().Get("msg"),
	}
	if projectID != 0 {
		page.Context = projectTitles[projectID]
	}
	for _, p := range projects {
		page.Tabs = append(page.Tabs, tabView{
			ID: p.ID, Title: p.Title, Count: counts[p.ID], Current: p.ID == projectID,
		})
	}

	for _, t := range recent {
		row := recentRow{ID: t.ID, Title: t.Title}
		if projectID == 0 {
			row.Project = projectTitles[t.ProjectID]
		}
		if t.State == tracker.StateDone {
			row.StateWord = "fertig"
			row.Waiting = joinNames(missingApprovers(t), names)
			row.Date = stampDate(latestApprovalStamp(t))
			row.AriaLabel = "fertig: " + t.Title
			if row.Waiting != "" {
				row.AriaLabel += ", wartet auf " + row.Waiting
			}
			if row.Date != "" {
				row.AriaLabel += ", " + row.Date
			}
			page.WaitingRows = append(page.WaitingRows, row)
			continue
		}
		row.StateWord = stateWord(t.State)
		row.Date = stampDate(closingStamp(t))
		row.AriaLabel = row.StateWord + ": " + t.Title
		if row.Date != "" {
			row.AriaLabel += ", " + row.Date
		}
		page.ClosedRows = append(page.ClosedRows, row)
	}
	renderTemplate(w, "recent.html", page)
}

func latestApprovalStamp(t tracker.Task) string {
	counted := tracker.CountedApprovers(t, t.Approvals)
	var latest string
	var latestTime time.Time
	for _, a := range t.Approvals {
		if !slices.Contains(counted, a.UserID) {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, a.CreatedAt)
		if err != nil {
			continue
		}
		if parsed.After(latestTime) {
			latestTime = parsed
			latest = a.CreatedAt
		}
	}
	return latest
}

func closingStamp(t tracker.Task) string {
	switch t.State {
	case tracker.StateAccepted:
		return latestApprovalStamp(t)
	case tracker.StateDiscarded:
		return t.DiscardedAt
	}
	return ""
}

func stampDate(stamp string) string {
	if stamp == "" {
		return ""
	}
	if parsed, err := time.Parse(time.RFC3339, stamp); err == nil {
		return parsed.Format(tracker.DateLayout)
	}
	if len(stamp) >= 10 {
		return stamp[:10]
	}
	return stamp
}
