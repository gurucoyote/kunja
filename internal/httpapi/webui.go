package httpapi

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gurucoyote/kronach/internal/tracker"
)

//go:embed web/*.html web/app.css web/app.js web/sw.js
var webAssets embed.FS

//go:embed web/sw.js
var webSWJS string

var webTemplates = template.Must(template.ParseFS(webAssets, "web/*.html"))

const projectCookie = "kronach_project"

func renderTemplate(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := webTemplates.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

// currentWebUser resolves the browser session; on failure it redirects to the
// login page and reports false.
func (s *Server) currentWebUser(w http.ResponseWriter, r *http.Request) (tracker.User, bool) {
	user, err := s.currentUser(r)
	if err != nil {
		http.Redirect(w, r, s.path("/login"), http.StatusSeeOther)
		return tracker.User{}, false
	}
	return user, true
}

// ---------------------------------------------------------------- login ---

type loginPage struct {
	AppTitle string
	BasePath string
	Error    string
	NoUsers  bool
}

func (s *Server) webLoginPage(w http.ResponseWriter, r *http.Request) {
	if _, err := s.currentUser(r); err == nil {
		http.Redirect(w, r, s.path("/"), http.StatusSeeOther)
		return
	}
	n, _ := s.Store.CountUsers(r.Context())
	renderTemplate(w, "login.html", loginPage{AppTitle: s.appTitle(), BasePath: s.webBase(), NoUsers: n == 0})
}

func (s *Server) webLoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		renderTemplate(w, "login.html", loginPage{AppTitle: s.appTitle(), BasePath: s.webBase(), Error: "Ungültige Eingabe."})
		return
	}
	user, err := s.Store.Authenticate(r.Context(), r.FormValue("email"), r.FormValue("password"))
	if err != nil {
		renderTemplate(w, "login.html", loginPage{AppTitle: s.appTitle(), BasePath: s.webBase(), Error: "E-Mail oder Passwort stimmt nicht."})
		return
	}
	if _, err := s.issueSession(r.Context(), w, user); err != nil {
		renderTemplate(w, "login.html", loginPage{AppTitle: s.appTitle(), BasePath: s.webBase(), Error: "Anmeldung fehlgeschlagen."})
		return
	}
	http.Redirect(w, r, s.path("/"), http.StatusSeeOther)
}

func (s *Server) webLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		_ = s.Store.DeleteSession(r.Context(), cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookieName, Value: "", Path: s.cookiePath(), MaxAge: -1, HttpOnly: true,
	})
	http.Redirect(w, r, s.path("/login"), http.StatusSeeOther)
}

// ------------------------------------------------------------ dashboard ---

type tabView struct {
	ID      int64
	Title   string
	Count   int
	Current bool
}

type rowView struct {
	ID             int64
	Title          string
	AriaLabel      string
	Project        string
	StateDone      bool
	Waiting        string
	Assignees      string
	DueLabel       string
	RemindLabel    string
	PriorityLabel  string
	HasDescription bool
}

type dashboardPage struct {
	AppTitle       string
	BasePath       string
	Context        string
	AllCurrent     bool
	TotalCount     int
	Tabs           []tabView
	QuickProjectID int64
	Tasks          []rowView
	Message        string
	Next           string
}

func (s *Server) webDashboard(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	today := s.Now().Format(tracker.DateLayout)

	projects, err := s.Store.ListProjects(ctx, false)
	if err != nil {
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}
	tasks, err := s.Store.ListTasks(ctx, tracker.Filter{View: "open", Today: today})
	if err != nil {
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}
	names, err := s.userNames(ctx)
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

	counts := make(map[int64]int)
	for _, t := range tasks {
		counts[t.ProjectID]++
	}
	page := dashboardPage{
		AppTitle:   s.appTitle(),
		BasePath:   s.webBase(),
		Context:    "Alle Projekte",
		AllCurrent: projectID == 0,
		TotalCount: len(tasks),
		Message:    r.URL.Query().Get("msg"),
	}
	if projectID != 0 {
		page.Context = projectTitles[projectID]
		page.Next = s.path("/?project=" + strconv.FormatInt(projectID, 10))
	} else {
		page.Next = s.path("/")
	}
	for _, p := range projects {
		page.Tabs = append(page.Tabs, tabView{
			ID: p.ID, Title: p.Title, Count: counts[p.ID], Current: p.ID == projectID,
		})
	}

	page.QuickProjectID = projectID
	if page.QuickProjectID == 0 {
		if cookie, err := r.Cookie(projectCookie); err == nil {
			if id, err := strconv.ParseInt(cookie.Value, 10, 64); err == nil {
				if _, exists := projectTitles[id]; exists {
					page.QuickProjectID = id
				}
			}
		}
	}
	if page.QuickProjectID == 0 && len(projects) == 1 {
		page.QuickProjectID = projects[0].ID
	}
	if page.QuickProjectID == 0 && len(projects) > 0 {
		page.QuickProjectID = projects[0].ID
	}

	todayDate, _ := time.Parse(tracker.DateLayout, today)
	for _, t := range tasks {
		if projectID != 0 && t.ProjectID != projectID {
			continue
		}
		page.Tasks = append(page.Tasks, s.rowView(t, today, todayDate, names, projectID == 0, projectTitles[t.ProjectID]))
	}
	_ = user
	renderTemplate(w, "dashboard.html", page)
}

func (s *Server) webCreateProject(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentWebUser(w, r); !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, s.path("/?msg=")+url.QueryEscape("Fehler: Ungültige Eingabe."), http.StatusSeeOther)
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		http.Redirect(w, r, s.path("/?msg=")+url.QueryEscape("Fehler: Projekttitel fehlt."), http.StatusSeeOther)
		return
	}
	p, err := s.Store.CreateProject(r.Context(), title, strings.TrimSpace(r.FormValue("description")))
	if err != nil {
		http.Redirect(w, r, s.path("/?msg=")+url.QueryEscape("Fehler: "+err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, s.path("/?project=")+strconv.FormatInt(p.ID, 10)+"&msg="+url.QueryEscape("Projekt angelegt"), http.StatusSeeOther)
}

func (s *Server) rowView(t tracker.Task, today string, todayDate time.Time, names map[int64]string, showProject bool, projectTitle string) rowView {
	row := rowView{
		ID:             t.ID,
		Title:          t.Title,
		HasDescription: strings.TrimSpace(t.Description) != "",
		Assignees:      joinNames(t.AssigneeIDs, names),
		PriorityLabel:  priorityWord(t.Priority),
	}
	if t.Priority == tracker.PriorityNormal {
		row.PriorityLabel = ""
	}
	if showProject {
		row.Project = projectTitle
	}
	overdue := t.DueDate != "" && t.DueDate < today
	reminded := t.RemindAt != "" && t.RemindAt <= today && !overdue
	if t.DueDate != "" {
		row.DueLabel = relativeDay(t.DueDate, today, todayDate) + " (" + t.DueDate + ")"
	}
	if t.RemindAt != "" {
		if reminded {
			row.RemindLabel = "Erinnerung erreicht (" + t.RemindAt + ")"
		} else {
			row.RemindLabel = "Erinnerung " + t.RemindAt
		}
	}
	if t.State == tracker.StateDone {
		row.StateDone = true
		row.Waiting = joinNames(missingApprovers(t), names)
	}

	prefix := ""
	switch {
	case overdue:
		prefix = "Überfällig: "
	case reminded:
		prefix = "Erinnerung: "
	}
	label := prefix + t.Title
	if row.HasDescription {
		label += ", Details"
	}
	if row.Waiting != "" {
		label += ", wartet auf " + row.Waiting
	}
	row.AriaLabel = label
	return row
}

func relativeDay(date, today string, todayDate time.Time) string {
	switch date {
	case today:
		return "heute"
	case todayDate.AddDate(0, 0, 1).Format(tracker.DateLayout):
		return "morgen"
	}
	if date < today {
		return "überfällig"
	}
	return date
}

func missingApprovers(t tracker.Task) []int64 {
	approved := make(map[int64]bool, len(t.Approvals))
	for _, a := range t.Approvals {
		approved[a.UserID] = true
	}
	var out []int64
	for _, id := range tracker.RequiredApprovers(t.AssigneeIDs) {
		if !approved[id] {
			out = append(out, id)
		}
	}
	return out
}

func (s *Server) userNames(ctx context.Context) (map[int64]string, error) {
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(users))
	for _, u := range users {
		out[u.ID] = u.Name
	}
	return out, nil
}

func joinNames(ids []int64, names map[int64]string) string {
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		name := names[id]
		if name == "" {
			name = strconv.FormatInt(id, 10)
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, ", ")
}

func parentIDValue(t tracker.Task) int64 {
	if t.ParentID != nil {
		return *t.ParentID
	}
	return 0
}

func priorityWord(p int) string {
	switch p {
	case tracker.PriorityHigh:
		return "Hoch"
	case tracker.PriorityLow:
		return "Niedrig"
	default:
		return "Normal"
	}
}

func stateWord(state tracker.State) string {
	switch state {
	case tracker.StateNew:
		return "neu"
	case tracker.StateInProgress:
		return "in Arbeit"
	case tracker.StateDone:
		return "fertig"
	case tracker.StateAccepted:
		return "abgenommen"
	case tracker.StateDiscarded:
		return "verworfen"
	default:
		return string(state)
	}
}

// --------------------------------------------------------------- actions ---

func (s *Server) webQuickAdd(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültige Eingabe", http.StatusBadRequest)
		return
	}
	priority, _ := strconv.Atoi(r.FormValue("priority"))
	projectID, _ := strconv.ParseInt(r.FormValue("project_id"), 10, 64)
	task, err := s.Store.CreateTask(r.Context(), tracker.Task{
		ProjectID: projectID, Title: r.FormValue("title"), Priority: priority,
		OwnerID: user.ID, AssigneeIDs: []int64{user.ID},
	})
	if err != nil {
		s.redirectWithMessage(w, r, s.path("/"), r.FormValue("next"), "Fehler: "+err.Error())
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: projectCookie, Value: strconv.FormatInt(projectID, 10), Path: s.cookiePath(),
		MaxAge: 365 * 24 * 3600, SameSite: http.SameSiteLaxMode, HttpOnly: true,
	})
	s.redirectWithMessage(w, r, s.path("/"), r.FormValue("next"), "Angelegt: "+task.Title)
}

func (s *Server) webAction(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	ctx := r.Context()
	action := r.PathValue("action")

	var task tracker.Task
	var msg string
	next := r.FormValue("next")

	switch action {
	case "start":
		task, err = s.Store.Start(ctx, id, user.ID)
		msg = "Gestartet: " + task.Title
	case "finish":
		task, err = s.Store.Finish(ctx, id, user.ID)
		if err == nil {
			msg = s.finishMessage(ctx, task)
		}
	case "reopen":
		task, err = s.Store.Reopen(ctx, id, user.ID)
		msg = "Wieder geöffnet: " + task.Title
	case "reject":
		task, err = s.Store.Reject(ctx, id, user.ID, r.FormValue("reason"))
		msg = "Abgelehnt: " + task.Title
	case "discard":
		task, err = s.Store.Discard(ctx, id, user.ID, r.FormValue("reason"))
		msg = "Verworfen: " + task.Title
	case "delete":
		task, err = s.Store.GetTask(ctx, id)
		if err == nil {
			msg = "Gelöscht: " + task.Title
			err = s.Store.DeleteTask(ctx, id)
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		s.redirectWithMessage(w, r, s.path("/"), next, "Fehler: "+err.Error())
		return
	}
	s.redirectWithMessage(w, r, s.path("/"), next, msg)
}

func (s *Server) finishMessage(ctx context.Context, task tracker.Task) string {
	if task.State == tracker.StateDone {
		names, err := s.userNames(ctx)
		if err == nil {
			if waiting := joinNames(missingApprovers(task), names); waiting != "" {
				return "Wartet auf " + waiting + ": " + task.Title
			}
		}
	}
	return "Fertig: " + task.Title
}

func (s *Server) webComment(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	_ = r.ParseForm()
	detail := s.path("/tasks/" + strconv.FormatInt(id, 10))
	if err := s.Store.AddComment(r.Context(), id, user.ID, r.FormValue("body")); err != nil {
		s.redirectWithMessage(w, r, detail, "", "Fehler: "+err.Error())
		return
	}
	s.redirectWithMessage(w, r, detail, "", "Kommentar gespeichert")
}

func (s *Server) redirectWithMessage(w http.ResponseWriter, r *http.Request, fallback, next, msg string) {
	target := fallback
	if s.isLocalPath(next) {
		target = next
	}
	u, err := url.Parse(target)
	if err != nil {
		u = &url.URL{Path: fallback}
	}
	q := u.Query()
	q.Set("msg", msg)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Server) isLocalPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") {
		return false
	}
	base := s.basePrefix()
	if base == "" {
		return true
	}
	return p == base || strings.HasPrefix(p, base+"/")
}

// ---------------------------------------------------------------- detail ---

type commentView struct {
	Actor     string
	Body      string
	CreatedAt string
}

type historyView struct {
	Actor     string
	Kind      string
	Reason    string
	CreatedAt string
}

type detailPage struct {
	AppTitle      string
	BasePath      string
	Task          tracker.Task
	Context       string
	BackHref      string
	Message       string
	StateLabel    string
	Waiting       string
	ApprovedNames string
	ProjectTitle  string
	OwnerName     string
	AssigneeNames string
	PriorityLabel string
	ParentTitle   string
	ParentID      int64
	Comments      []commentView
	History       []historyView
	CanStart      bool
	CanFinish     bool
	CanReopen     bool
	CanEdit       bool
	CanReject     bool
	CanDiscard    bool
}

func (s *Server) webDetail(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	page, err := s.detailData(r, user, id)
	if err != nil {
		if errors.Is(err, tracker.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}
	page.Message = r.URL.Query().Get("msg")
	renderTemplate(w, "detail.html", page)
}

func (s *Server) detailData(r *http.Request, user tracker.User, id int64) (detailPage, error) {
	ctx := r.Context()
	task, err := s.Store.GetTask(ctx, id)
	if err != nil {
		return detailPage{}, err
	}
	names, err := s.userNames(ctx)
	if err != nil {
		return detailPage{}, err
	}
	projects, err := s.Store.ListProjects(ctx, true)
	if err != nil {
		return detailPage{}, err
	}
	events, err := s.Store.Events(ctx, id)
	if err != nil {
		return detailPage{}, err
	}
	page := detailPage{
		AppTitle:      s.appTitle(),
		BasePath:      s.webBase(),
		Task:          task,
		StateLabel:    stateWord(task.State),
		ApprovedNames: joinNames(tracker.CountedApprovers(task, task.Approvals), names),
		OwnerName:     names[task.OwnerID],
		AssigneeNames: joinNames(task.AssigneeIDs, names),
		PriorityLabel: priorityWord(task.Priority),
		BackHref:      s.path("/?project=" + strconv.FormatInt(task.ProjectID, 10)),
		ParentID:      parentIDValue(task),
	}
	for _, p := range projects {
		if p.ID == task.ProjectID {
			page.ProjectTitle = p.Title
			page.Context = p.Title
		}
	}
	if task.ParentID != nil {
		if parent, err := s.Store.GetTask(ctx, *task.ParentID); err == nil {
			page.ParentTitle = parent.Title
		}
	}
	if task.State == tracker.StateDone {
		page.Waiting = joinNames(missingApprovers(task), names)
	}

	isAssignee := false
	for _, uid := range task.AssigneeIDs {
		if uid == user.ID {
			isAssignee = true
		}
	}
	alreadyApproved := false
	for _, uid := range tracker.CountedApprovers(task, task.Approvals) {
		if uid == user.ID {
			alreadyApproved = true
		}
	}
	page.CanStart = task.State == tracker.StateNew
	page.CanFinish = isAssignee && !alreadyApproved &&
		(task.State == tracker.StateNew || task.State == tracker.StateInProgress || task.State == tracker.StateDone)
	page.CanReopen = task.State == tracker.StateDone || task.State == tracker.StateAccepted || task.State == tracker.StateDiscarded
	page.CanEdit = task.State != tracker.StateDiscarded
	page.CanReject = task.State == tracker.StateDone || task.State == tracker.StateAccepted
	page.CanDiscard = task.State == tracker.StateNew || task.State == tracker.StateInProgress || task.State == tracker.StateDone

	for _, e := range events {
		actor := names[e.ActorID]
		if e.Kind == "comment" {
			page.Comments = append(page.Comments, commentView{Actor: actor, Body: e.Reason, CreatedAt: e.CreatedAt})
		} else {
			page.History = append(page.History, historyView{Actor: actor, Kind: e.Kind, Reason: e.Reason, CreatedAt: e.CreatedAt})
		}
	}
	return page, nil
}

// ----------------------------------------------------------- edit & menu ---

type assigneeOption struct {
	ID      int64
	Name    string
	Checked bool
}

type parentOption struct {
	ID    int64
	Title string
}

type editPage struct {
	AppTitle  string
	BasePath  string
	Task      tracker.Task
	Projects  []tracker.Project
	Users     []tracker.User
	Assignees []assigneeOption
	Parents   []parentOption
	ParentID  int64
	Error     string
}

func (s *Server) webEditPage(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	_ = user
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	page, err := s.editData(r, id, "")
	if err != nil {
		if errors.Is(err, tracker.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}
	renderTemplate(w, "edit.html", page)
}

func (s *Server) editData(r *http.Request, id int64, errMsg string) (editPage, error) {
	ctx := r.Context()
	task, err := s.Store.GetTask(ctx, id)
	if err != nil {
		return editPage{}, err
	}
	projects, err := s.Store.ListProjects(ctx, true)
	if err != nil {
		return editPage{}, err
	}
	users, err := s.Store.ListUsers(ctx)
	if err != nil {
		return editPage{}, err
	}
	assigned := make(map[int64]bool, len(task.AssigneeIDs))
	for _, uid := range task.AssigneeIDs {
		assigned[uid] = true
	}
	page := editPage{
		AppTitle: s.appTitle(),
		BasePath: s.webBase(),
		Task:     task,
		Projects: projects,
		Users:    users,
		ParentID: parentIDValue(task),
		Error:    errMsg,
	}
	for _, u := range users {
		page.Assignees = append(page.Assignees, assigneeOption{ID: u.ID, Name: u.Name, Checked: assigned[u.ID]})
	}
	pid := task.ProjectID
	siblings, err := s.Store.ListTasks(ctx, tracker.Filter{View: "all", ProjectID: &pid})
	if err != nil {
		return editPage{}, err
	}
	for _, t := range siblings {
		if t.ID != task.ID {
			page.Parents = append(page.Parents, parentOption{ID: t.ID, Title: t.Title})
		}
	}
	return page, nil
}

func (s *Server) webEditSubmit(w http.ResponseWriter, r *http.Request) {
	user, ok := s.currentWebUser(w, r)
	if !ok {
		return
	}
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Ungültige Eingabe", http.StatusBadRequest)
		return
	}
	priority, _ := strconv.Atoi(r.FormValue("priority"))
	projectID, _ := strconv.ParseInt(r.FormValue("project_id"), 10, 64)
	ownerID, _ := strconv.ParseInt(r.FormValue("owner_id"), 10, 64)
	parentID, _ := strconv.ParseInt(r.FormValue("parent_id"), 10, 64)
	var assignees []int64
	for _, raw := range r.Form["assignee_ids"] {
		if uid, err := strconv.ParseInt(raw, 10, 64); err == nil {
			assignees = append(assignees, uid)
		}
	}
	title := r.FormValue("title")
	description := r.FormValue("description")
	due := r.FormValue("due")
	remind := r.FormValue("remind")
	notify := r.FormValue("notify_email") == "1"
	task, err := s.Store.UpdateTask(r.Context(), id, tracker.TaskPatch{
		Title: &title, Description: &description, Priority: &priority,
		DueDate: &due, RemindAt: &remind, ProjectID: &projectID,
		OwnerID: &ownerID, ParentID: &parentID, AssigneeIDs: &assignees,
		NotifyEmail: &notify,
	}, user.ID)
	if err != nil {
		page, dataErr := s.editData(r, id, err.Error())
		if dataErr != nil {
			http.Error(w, "Serverfehler", http.StatusInternalServerError)
			return
		}
		renderTemplate(w, "edit.html", page)
		return
	}
	s.redirectWithMessage(w, r, s.path("/tasks/"+strconv.FormatInt(id, 10)), "", "Gespeichert")
	_ = task
}

type menuPage struct {
	AppTitle string
	BasePath string
	Task     tracker.Task
	BackHref string
	Message  string
	Error    string
}

func (s *Server) webMenu(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.currentWebUser(w, r); !ok {
		return
	}
	id, err := pathID(r)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	task, err := s.Store.GetTask(r.Context(), id)
	if err != nil {
		if errors.Is(err, tracker.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "Serverfehler", http.StatusInternalServerError)
		return
	}
	renderTemplate(w, "menu.html", menuPage{
		AppTitle: s.appTitle(),
		BasePath: s.webBase(),
		Task:     task,
		BackHref: s.path("/?project=" + strconv.FormatInt(task.ProjectID, 10)),
		Message:  r.URL.Query().Get("msg"),
	})
}

// webStatic serves the embedded CSS and JavaScript.
func webStatic() (http.Handler, error) {
	sub, err := fs.Sub(webAssets, "web")
	if err != nil {
		return nil, fmt.Errorf("web assets: %w", err)
	}
	return http.StripPrefix("/static/", http.FileServer(http.FS(sub))), nil
}
