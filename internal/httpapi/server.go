// Package httpapi exposes the tracker over HTTP. All clients - web UI, CLI
// and MCP - speak this one API.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gurucoyote/kronach/internal/tracker"
)

// SessionCookieName is the cookie carrying the browser session.
const SessionCookieName = "kronach_session"

// Server wires the store to HTTP handlers.
type Server struct {
	Store         *tracker.Store
	SecureCookies bool
	SessionTTL    time.Duration
	// Title is the instance name shown in the browser title and on the
	// home screen (manifest and Apple meta tags). Empty means "Aufgaben".
	Title string
	// BasePath mounts the instance under a URL prefix such as
	// "/tasks/gc_und_bird". Empty or "/" keeps the root.
	BasePath string
	// Now lets tests control the date used for views and sorting.
	Now func() time.Time
	// Calendar is nil when CalDAV is not configured; the calendar
	// endpoints then answer with an explicit not-configured state.
	Calendar CalendarBackend
}

// New returns a server with production defaults.
func New(store *tracker.Store) *Server {
	return &Server{
		Store:      store,
		SessionTTL: 30 * 24 * time.Hour,
		Title:      "Aufgaben",
		Now:        time.Now,
	}
}

func (s *Server) appTitle() string {
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	return "Aufgaben"
}

func (s *Server) basePrefix() string {
	p := strings.TrimRight(strings.TrimSpace(s.BasePath), "/")
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

// webBase is the trailing-slash prefix used by templates and the manifest.
func (s *Server) webBase() string {
	if p := s.basePrefix(); p != "" {
		return p + "/"
	}
	return "/"
}

// path prefixes a server-generated root-relative path.
func (s *Server) path(p string) string {
	base := s.basePrefix()
	if base == "" {
		return p
	}
	if p == "/" {
		return base + "/"
	}
	return base + p
}

func (s *Server) cookiePath() string {
	if p := s.basePrefix(); p != "" {
		return p
	}
	return "/"
}

// Handler returns the fully routed handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("POST /api/setup", s.handleSetup)
	mux.HandleFunc("POST /api/login", s.handleLogin)

	mux.Handle("POST /api/logout", s.authed(s.handleLogout))
	mux.Handle("GET /api/me", s.authed(s.handleMe))
	mux.Handle("GET /api/users", s.authed(s.handleListUsers))
	mux.Handle("POST /api/users", s.authed(s.handleCreateUser))
	mux.Handle("PATCH /api/users/{id}", s.authed(s.handlePatchUser))
	mux.Handle("POST /api/users/{id}/password", s.authed(s.handleSetPassword))
	mux.Handle("POST /api/token", s.authed(s.handleIssueToken))
	mux.Handle("POST /api/password", s.authed(s.handleChangeOwnPassword))
	mux.Handle("GET /api/export", s.authed(s.handleExport))
	mux.Handle("POST /api/import", s.authed(s.handleImport))

	mux.Handle("GET /api/projects", s.authed(s.handleListProjects))
	mux.Handle("POST /api/projects", s.authed(s.handleCreateProject))
	mux.Handle("PATCH /api/projects/{id}", s.authed(s.handlePatchProject))

	mux.Handle("GET /api/tasks", s.authed(s.handleListTasks))
	mux.Handle("POST /api/tasks", s.authed(s.handleCreateTask))
	mux.Handle("GET /api/tasks/{id}", s.authed(s.handleGetTask))
	mux.Handle("PATCH /api/tasks/{id}", s.authed(s.handlePatchTask))
	mux.Handle("DELETE /api/tasks/{id}", s.authed(s.handleDeleteTask))
	mux.Handle("GET /api/tasks/{id}/events", s.authed(s.handleEvents))
	mux.Handle("POST /api/tasks/{id}/comments", s.authed(s.handleComment))

	mux.Handle("POST /api/tasks/{id}/start", s.authed(s.action("start")))
	mux.Handle("POST /api/tasks/{id}/finish", s.authed(s.action("finish")))
	mux.Handle("POST /api/tasks/{id}/reject", s.authed(s.action("reject")))
	mux.Handle("POST /api/tasks/{id}/reopen", s.authed(s.action("reopen")))
	mux.Handle("POST /api/tasks/{id}/discard", s.authed(s.action("discard")))

	mux.Handle("GET /api/calendar/calendars", s.authed(s.handleCalendarList))
	mux.Handle("GET /api/calendar/events", s.authed(s.handleCalendarEvents))
	mux.Handle("POST /api/calendar/events", s.authed(s.handleCalendarCreate))
	mux.Handle("PATCH /api/calendar/events/{uid}", s.authed(s.handleCalendarUpdate))
	mux.Handle("DELETE /api/calendar/events/{uid}", s.authed(s.handleCalendarDelete))

	static, err := webStatic()
	if err != nil {
		log.Printf("web assets: %v", err)
		static = http.NotFoundHandler()
	}
	mux.Handle("GET /static/", static)
	mux.HandleFunc("GET /manifest.webmanifest", s.webManifest)
	mux.HandleFunc("GET /sw.js", s.webServiceWorker)
	mux.HandleFunc("GET /app-icon-192.png", s.webAppIcon)
	mux.HandleFunc("GET /app-icon-512.png", s.webAppIcon)
	mux.HandleFunc("GET /apple-touch-icon.png", s.webAppIcon)
	mux.HandleFunc("GET /login", s.webLoginPage)
	mux.HandleFunc("POST /login", s.webLoginSubmit)
	mux.HandleFunc("POST /logout", s.webLogout)
	mux.HandleFunc("GET /{$}", s.webDashboard)
	mux.HandleFunc("GET /recent", s.webRecent)
	mux.HandleFunc("GET /calendar", s.webCalendar)
	mux.HandleFunc("POST /calendar/events", s.webCalendarCreate)
	mux.HandleFunc("GET /calendar/event", s.webCalendarEvent)
	mux.HandleFunc("POST /calendar/event", s.webCalendarUpdate)
	mux.HandleFunc("POST /calendar/event/delete", s.webCalendarDelete)
	mux.HandleFunc("POST /projects", s.webCreateProject)
	mux.HandleFunc("POST /tasks", s.webQuickAdd)
	mux.HandleFunc("GET /tasks/{id}/menu", s.webMenu)
	mux.HandleFunc("GET /tasks/{id}/edit", s.webEditPage)
	mux.HandleFunc("POST /tasks/{id}/edit", s.webEditSubmit)
	mux.HandleFunc("GET /tasks/{id}", s.webDetail)
	mux.HandleFunc("POST /tasks/{id}/comments", s.webComment)
	mux.HandleFunc("POST /tasks/{id}/{action}", s.webAction)

	var handler http.Handler = mux
	if base := s.basePrefix(); base != "" {
		stripped := http.StripPrefix(base, mux)
		handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == base:
				target := base + "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusPermanentRedirect)
			case strings.HasPrefix(r.URL.Path, base+"/"):
				stripped.ServeHTTP(w, r)
			default:
				http.NotFound(w, r)
			}
		})
	}
	return withLogging(handler)
}

type authedFunc func(http.ResponseWriter, *http.Request, tracker.User)

func (s *Server) authed(fn authedFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := s.currentUser(r)
		if err != nil {
			writeError(w, tracker.ErrUnauthorized)
			return
		}
		fn(w, r, user)
	})
}

// currentUser resolves the caller from a bearer token or the session cookie.
// A session token works in both places, so the CLI can log in the same way.
func (s *Server) currentUser(r *http.Request) (tracker.User, error) {
	ctx := r.Context()
	if header := r.Header.Get("Authorization"); header != "" {
		token, ok := strings.CutPrefix(header, "Bearer ")
		token = strings.TrimSpace(token)
		if !ok || token == "" {
			return tracker.User{}, tracker.ErrUnauthorized
		}
		if u, err := s.Store.UserByAPIToken(ctx, token); err == nil {
			return u, nil
		}
		return s.Store.UserBySession(ctx, token)
	}
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		return s.Store.UserBySession(ctx, cookie.Value)
	}
	return tracker.User{}, tracker.ErrUnauthorized
}

func (s *Server) issueSession(ctx context.Context, w http.ResponseWriter, user tracker.User) (string, error) {
	token, err := s.Store.CreateSession(ctx, user.ID, s.SessionTTL)
	if err != nil {
		return "", err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     s.cookiePath(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.SecureCookies,
		MaxAge:   int(s.SessionTTL.Seconds()),
	})
	return token, nil
}

// ------------------------------------------------------------------ auth ---

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	n, err := s.Store.CountUsers(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	if n > 0 {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "setup already done, sign in and create users from there",
		})
		return
	}
	hash, err := tracker.HashPassword(req.Password)
	if err != nil {
		writeError(w, err)
		return
	}
	id, err := s.Store.CreateUser(r.Context(), req.Name, req.Email, hash)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.Store.SetUserAdmin(r.Context(), id, true); err != nil {
		writeError(w, err)
		return
	}
	user, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	token, err := s.issueSession(r.Context(), w, user)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": user, "token": token})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	user, err := s.Store.Authenticate(r.Context(), req.Email, req.Password)
	if err != nil {
		writeError(w, err)
		return
	}
	token, err := s.issueSession(r.Context(), w, user)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": user, "token": token})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, user tracker.User) {
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		_ = s.Store.DeleteSession(r.Context(), cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookieName, Value: "", Path: s.cookiePath(), MaxAge: -1, HttpOnly: true,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "logged out"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, user tracker.User) {
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	users, err := s.Store.ListUsers(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, users)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request, actor tracker.User) {
	if !actor.IsAdmin {
		writeError(w, tracker.ErrForbidden)
		return
	}
	var req struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Admin    bool   `json:"is_admin"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	hash, err := tracker.HashPassword(req.Password)
	if err != nil {
		writeError(w, err)
		return
	}
	id, err := s.Store.CreateUser(r.Context(), req.Name, req.Email, hash)
	if err != nil {
		writeError(w, err)
		return
	}
	if req.Admin {
		if err := s.Store.SetUserAdmin(r.Context(), id, true); err != nil {
			writeError(w, err)
			return
		}
	}
	user, err := s.Store.GetUser(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func (s *Server) handlePatchUser(w http.ResponseWriter, r *http.Request, actor tracker.User) {
	if !actor.IsAdmin {
		writeError(w, tracker.ErrForbidden)
		return
	}
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Name  *string `json:"name"`
		Email *string `json:"email"`
		Admin *bool   `json:"is_admin"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if req.Name == nil && req.Email == nil && req.Admin == nil {
		writeError(w, fmt.Errorf("%w: name, email or is_admin is required", tracker.ErrInvalid))
		return
	}
	user, err := s.Store.UpdateUser(r.Context(), id, tracker.UserPatch{
		Name: req.Name, Email: req.Email, IsAdmin: req.Admin,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) handleSetPassword(w http.ResponseWriter, r *http.Request, actor tracker.User) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if actor.ID != id && !actor.IsAdmin {
		writeError(w, tracker.ErrForbidden)
		return
	}
	s.changePassword(w, r, id)
}

func (s *Server) handleChangeOwnPassword(w http.ResponseWriter, r *http.Request, actor tracker.User) {
	s.changePassword(w, r, actor.ID)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, id int64) {
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	hash, err := tracker.HashPassword(req.Password)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.Store.SetUserPassword(r.Context(), id, hash); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "password changed"})
}

func (s *Server) handleIssueToken(w http.ResponseWriter, r *http.Request, actor tracker.User) {
	token, err := s.Store.IssueAPIToken(r.Context(), actor.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

// -------------------------------------------------------------- projects ---

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	includeArchived := r.URL.Query().Get("archived") == "1"
	projects, err := s.Store.ListProjects(r.Context(), includeArchived)
	if err != nil {
		writeError(w, err)
		return
	}
	if projects == nil {
		projects = []tracker.Project{}
	}
	writeJSON(w, http.StatusOK, projects)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	p, err := s.Store.CreateProject(r.Context(), req.Title, req.Description)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handlePatchProject(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Archived *bool `json:"archived"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if req.Archived != nil {
		if err := s.Store.SetProjectArchived(r.Context(), id, *req.Archived); err != nil {
			writeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

// ----------------------------------------------------------------- tasks ---

type taskJSON struct {
	ID              int64   `json:"id"`
	ProjectID       int64   `json:"project_id"`
	ParentID        *int64  `json:"parent_id"`
	Title           string  `json:"title"`
	Description     string  `json:"description"`
	Priority        int     `json:"priority"`
	OwnerID         int64   `json:"owner_id"`
	AssigneeIDs     []int64 `json:"assignee_ids"`
	State           string  `json:"state"`
	Due             string  `json:"due"`
	Remind          string  `json:"remind"`
	NotifyEmail     bool    `json:"notify_email"`
	StartedAt       string  `json:"started_at"`
	DiscardedAt     string  `json:"discarded_at"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`
	ApprovedBy      []int64 `json:"approved_by"`
	ApprovalsNeeded []int64 `json:"approvals_needed"`
}

func toJSON(t tracker.Task) taskJSON {
	approved := tracker.CountedApprovers(t, t.Approvals)
	if approved == nil {
		approved = []int64{}
	}
	return taskJSON{
		ID: t.ID, ProjectID: t.ProjectID, ParentID: t.ParentID, Title: t.Title,
		Description: t.Description, Priority: t.Priority, OwnerID: t.OwnerID,
		AssigneeIDs: assigneesOrEmpty(t.AssigneeIDs), State: string(t.State), Due: t.DueDate,
		Remind: t.RemindAt, NotifyEmail: t.NotifyEmail, StartedAt: t.StartedAt, DiscardedAt: t.DiscardedAt,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		ApprovedBy:      approved,
		ApprovalsNeeded: tracker.RequiredApprovers(t.AssigneeIDs),
	}
}

func assigneesOrEmpty(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}

func toJSONList(tasks []tracker.Task) []taskJSON {
	out := make([]taskJSON, 0, len(tasks))
	for _, t := range tasks {
		out = append(out, toJSON(t))
	}
	return out
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request, user tracker.User) {
	q := r.URL.Query()
	filter := tracker.Filter{
		View:   q.Get("view"),
		UserID: user.ID,
		Today:  s.Now().Format(tracker.DateLayout),
		Now:    s.Now(),
	}
	if raw := q.Get("project"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, fmt.Errorf("%w: project must be a number", tracker.ErrInvalid))
			return
		}
		filter.ProjectID = &id
	}
	if raw := q.Get("parent"); raw != "" {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, fmt.Errorf("%w: parent must be a number", tracker.ErrInvalid))
			return
		}
		filter.ParentID = &id
	}
	tasks, err := s.Store.ListTasks(r.Context(), filter)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSONList(tasks))
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request, user tracker.User) {
	var req struct {
		ProjectID   int64    `json:"project_id"`
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Priority    int      `json:"priority"`
		Due         string   `json:"due"`
		Remind      string   `json:"remind"`
		NotifyEmail bool     `json:"notify_email"`
		OwnerID     *int64   `json:"owner_id"`
		AssigneeIDs *[]int64 `json:"assignee_ids"`
		ParentID    *int64   `json:"parent_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	owner := user.ID
	if req.OwnerID != nil {
		owner = *req.OwnerID
	}
	assignees := []int64{user.ID}
	if req.AssigneeIDs != nil {
		assignees = *req.AssigneeIDs
	}
	task, err := s.Store.CreateTask(r.Context(), tracker.Task{
		ProjectID: req.ProjectID, Title: req.Title, Description: req.Description,
		Priority: req.Priority, DueDate: req.Due, RemindAt: req.Remind,
		NotifyEmail: req.NotifyEmail,
		OwnerID:     owner, AssigneeIDs: assignees, ParentID: req.ParentID,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toJSON(task))
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	task, err := s.Store.GetTask(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(task))
}

func (s *Server) handlePatchTask(w http.ResponseWriter, r *http.Request, user tracker.User) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Title       *string  `json:"title"`
		Description *string  `json:"description"`
		Priority    *int     `json:"priority"`
		Due         *string  `json:"due"`
		Remind      *string  `json:"remind"`
		NotifyEmail *bool    `json:"notify_email"`
		ProjectID   *int64   `json:"project_id"`
		ParentID    *int64   `json:"parent_id"`
		OwnerID     *int64   `json:"owner_id"`
		AssigneeIDs *[]int64 `json:"assignee_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	task, err := s.Store.UpdateTask(r.Context(), id, tracker.TaskPatch{
		Title: req.Title, Description: req.Description, Priority: req.Priority,
		DueDate: req.Due, RemindAt: req.Remind, NotifyEmail: req.NotifyEmail, ProjectID: req.ProjectID,
		ParentID: req.ParentID, OwnerID: req.OwnerID, AssigneeIDs: req.AssigneeIDs,
	}, user.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toJSON(task))
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.Store.DeleteTask(r.Context(), id); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// action builds the handler for a state transition endpoint.
func (s *Server) action(kind string) authedFunc {
	return func(w http.ResponseWriter, r *http.Request, user tracker.User) {
		id, err := pathID(r)
		if err != nil {
			writeError(w, err)
			return
		}
		var req struct {
			Reason string `json:"reason"`
		}
		if r.ContentLength > 0 {
			if err := decodeJSON(r, &req); err != nil {
				writeError(w, err)
				return
			}
		}
		ctx := r.Context()
		var task tracker.Task
		switch kind {
		case "start":
			task, err = s.Store.Start(ctx, id, user.ID)
		case "finish":
			task, err = s.Store.Finish(ctx, id, user.ID)
		case "reject":
			task, err = s.Store.Reject(ctx, id, user.ID, req.Reason)
		case "reopen":
			task, err = s.Store.Reopen(ctx, id, user.ID)
		case "discard":
			task, err = s.Store.Discard(ctx, id, user.ID, req.Reason)
		default:
			err = fmt.Errorf("%w: unknown action", tracker.ErrInvalid)
		}
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, toJSON(task))
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, _ tracker.User) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	events, err := s.Store.Events(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	if events == nil {
		events = []tracker.Event{}
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleComment(w http.ResponseWriter, r *http.Request, user tracker.User) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var req struct {
		Body string `json:"body"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, err)
		return
	}
	if err := s.Store.AddComment(r.Context(), id, user.ID, req.Body); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "comment added"})
}

// ---------------------------------------------------------------- helpers ---

func pathID(r *http.Request) (int64, error) {
	raw := r.PathValue("id")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("%w: id must be a positive number", tracker.ErrInvalid)
	}
	return id, nil
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", tracker.ErrInvalid, err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write json: %v", err)
	}
}

func writeError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, tracker.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, tracker.ErrInvalid), errors.Is(err, tracker.ErrReasonRequired):
		status = http.StatusBadRequest
	case errors.Is(err, tracker.ErrUnauthorized):
		status = http.StatusUnauthorized
	case errors.Is(err, tracker.ErrForbidden), errors.Is(err, tracker.ErrNotApprover):
		status = http.StatusForbidden
	case errors.Is(err, tracker.ErrBadTransition), errors.Is(err, tracker.ErrNoAssignee),
		errors.Is(err, tracker.ErrOpenSubtasks):
		status = http.StatusConflict
	}
	if status == http.StatusInternalServerError {
		log.Printf("http error: %v", err)
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}
