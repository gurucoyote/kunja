package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// trackerClient talks to the kronach HTTP API. The CLI, the calendar
// commands and the MCP tools share it; no client talks to CalDAV or SQLite
// directly.
type trackerClient struct {
	base  string
	token string
	http  *http.Client
}

type apiUser struct {
	ID      int64  `json:"id"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	IsAdmin bool   `json:"is_admin"`
}

type apiProject struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Archived    bool   `json:"archived"`
}

type apiTask struct {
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

type apiEvent struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id"`
	ActorID   int64  `json:"actor_id"`
	Kind      string `json:"kind"`
	Reason    string `json:"reason"`
	CreatedAt string `json:"created_at"`
}

func newTrackerClient(base, token string) *trackerClient {
	return &trackerClient{
		base:  strings.TrimRight(base, "/"),
		token: token,
		http:  &http.Client{Timeout: 30 * time.Second},
	}
}

func configBaseURL() string {
	if base := viper.GetString("baseUrl"); base != "" {
		return base
	}
	return viper.GetString("baseurl")
}

func currentTrackerClient() (*trackerClient, error) {
	base := configBaseURL()
	token := viper.GetString("token")
	if base == "" || token == "" {
		return nil, fmt.Errorf("missing baseurl or token; run kh login first")
	}
	return newTrackerClient(base, token), nil
}

func (c *trackerClient) request(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(raw, &payload); err == nil && payload.Error != "" {
			return fmt.Errorf("status %d: %s", resp.StatusCode, payload.Error)
		}
		return fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return err
		}
	}
	return nil
}

func (c *trackerClient) login(ctx context.Context, email, password string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	err := c.request(ctx, http.MethodPost, "/api/login", map[string]string{
		"email": email, "password": password,
	}, &out)
	if err != nil {
		return "", err
	}
	if out.Token == "" {
		return "", fmt.Errorf("login response has no token")
	}
	return out.Token, nil
}

func (c *trackerClient) me(ctx context.Context) (apiUser, error) {
	var out apiUser
	err := c.request(ctx, http.MethodGet, "/api/me", nil, &out)
	return out, err
}

func (c *trackerClient) users(ctx context.Context) ([]apiUser, error) {
	var out []apiUser
	err := c.request(ctx, http.MethodGet, "/api/users", nil, &out)
	return out, err
}

func (c *trackerClient) createUser(ctx context.Context, name, email, password string, admin bool) (apiUser, error) {
	var out apiUser
	err := c.request(ctx, http.MethodPost, "/api/users", map[string]any{
		"name": name, "email": email, "password": password, "is_admin": admin,
	}, &out)
	return out, err
}

func (c *trackerClient) updateUser(ctx context.Context, id int64, name, email *string, admin *bool) (apiUser, error) {
	payload := map[string]any{}
	if name != nil {
		payload["name"] = *name
	}
	if email != nil {
		payload["email"] = *email
	}
	if admin != nil {
		payload["is_admin"] = *admin
	}
	var out apiUser
	err := c.request(ctx, http.MethodPatch, fmt.Sprintf("/api/users/%d", id), payload, &out)
	return out, err
}

func (c *trackerClient) setUserPassword(ctx context.Context, id int64, password string) error {
	return c.request(ctx, http.MethodPost, fmt.Sprintf("/api/users/%d/password", id),
		map[string]string{"password": password}, nil)
}

func (c *trackerClient) projects(ctx context.Context, archived bool) ([]apiProject, error) {
	path := "/api/projects"
	if archived {
		path += "?archived=1"
	}
	var out []apiProject
	err := c.request(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

func (c *trackerClient) createProject(ctx context.Context, title, description string) (apiProject, error) {
	var out apiProject
	err := c.request(ctx, http.MethodPost, "/api/projects", map[string]string{
		"title": title, "description": description,
	}, &out)
	return out, err
}

func (c *trackerClient) setProjectArchived(ctx context.Context, id int64, archived bool) error {
	return c.request(ctx, http.MethodPatch, fmt.Sprintf("/api/projects/%d", id), map[string]bool{"archived": archived}, nil)
}

func (c *trackerClient) tasks(ctx context.Context, params map[string]string) ([]apiTask, error) {
	values := url.Values{}
	for key, value := range params {
		if value != "" {
			values.Set(key, value)
		}
	}
	path := "/api/tasks"
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	var out []apiTask
	err := c.request(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

func (c *trackerClient) task(ctx context.Context, id int64) (apiTask, error) {
	var out apiTask
	err := c.request(ctx, http.MethodGet, fmt.Sprintf("/api/tasks/%d", id), nil, &out)
	return out, err
}

func (c *trackerClient) createTask(ctx context.Context, payload map[string]any) (apiTask, error) {
	var out apiTask
	err := c.request(ctx, http.MethodPost, "/api/tasks", payload, &out)
	return out, err
}

func (c *trackerClient) patchTask(ctx context.Context, id int64, payload map[string]any) (apiTask, error) {
	var out apiTask
	err := c.request(ctx, http.MethodPatch, fmt.Sprintf("/api/tasks/%d", id), payload, &out)
	return out, err
}

func (c *trackerClient) deleteTask(ctx context.Context, id int64) error {
	return c.request(ctx, http.MethodDelete, fmt.Sprintf("/api/tasks/%d", id), nil, nil)
}

func (c *trackerClient) action(ctx context.Context, id int64, action, reason string) (apiTask, error) {
	payload := map[string]any{}
	if reason != "" {
		payload["reason"] = reason
	}
	var out apiTask
	err := c.request(ctx, http.MethodPost, fmt.Sprintf("/api/tasks/%d/%s", id, action), payload, &out)
	return out, err
}

func (c *trackerClient) taskEvents(ctx context.Context, id int64) ([]apiEvent, error) {
	var out []apiEvent
	err := c.request(ctx, http.MethodGet, fmt.Sprintf("/api/tasks/%d/events", id), nil, &out)
	return out, err
}

func (c *trackerClient) addComment(ctx context.Context, id int64, body string) error {
	return c.request(ctx, http.MethodPost, fmt.Sprintf("/api/tasks/%d/comments", id), map[string]string{"body": body}, nil)
}
