package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func (c *trackerClient) resolveUserID(ctx context.Context, ref string) (int64, error) {
	ref = strings.TrimSpace(ref)
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	users, err := c.users(ctx)
	if err != nil {
		return 0, err
	}
	for _, u := range users {
		if strings.EqualFold(u.Email, ref) || strings.EqualFold(u.Name, ref) {
			return u.ID, nil
		}
	}
	return 0, fmt.Errorf("user %q not found (use ID, email or name)", ref)
}

func registerTaskTools(s *server.MCPServer) {
	list := mcp.NewTool(
		"tasks",
		mcp.WithDescription("List tasks. view: open (default), mine, today, all or recent."),
		mcp.WithString("view", mcp.Description("open, mine, today, all or recent")),
		mcp.WithNumber("project", mcp.Description("project ID filter")),
		mcp.WithNumber("limit", mcp.Description("maximum number of tasks")),
	)
	s.AddTool(list, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		view := pickArg(args, "view")
		if view == "" {
			view = "open"
		}
		params := map[string]string{"view": view}
		if project := numArg(args, "project"); project > 0 {
			params["project"] = strconv.Itoa(int(project))
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		tasks, err := c.tasks(ctx, params)
		if err != nil {
			return nil, err
		}
		if limit := numArg(args, "limit"); limit > 0 && len(tasks) > int(limit) {
			tasks = tasks[:int(limit)]
		}
		raw, _ := json.Marshal(tasks)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, list)

	show := mcp.NewTool(
		"task_show",
		mcp.WithDescription("Show one task with description, approvals and state."),
		mcp.WithNumber("id", mcp.Required(), mcp.Description("task ID")),
	)
	s.AddTool(show, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		id := int64(numArg(args, "id"))
		if id <= 0 {
			return nil, fmt.Errorf("id is required")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		task, err := c.task(ctx, id)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(task)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, show)

	create := mcp.NewTool(
		"task_create",
		mcp.WithDescription("Create a task in a project. Defaults to the current user as owner and assignee."),
		mcp.WithNumber("project_id", mcp.Required(), mcp.Description("project ID")),
		mcp.WithString("title", mcp.Required(), mcp.Description("task title")),
		mcp.WithString("description", mcp.Description("task description")),
		mcp.WithString("due", mcp.Description("due date YYYY-MM-DD")),
		mcp.WithString("remind", mcp.Description("reminder date YYYY-MM-DD")),
		mcp.WithString("priority", mcp.Description("high, normal, low or 1-3")),
		mcp.WithString("assignees", mcp.Description("comma-separated user IDs, emails or names")),
		mcp.WithString("owner", mcp.Description("owner ID, email or name")),
		mcp.WithNumber("parent_id", mcp.Description("parent task ID")),
		mcp.WithBoolean("notify_email", mcp.Description("notify assignees by email")),
	)
	s.AddTool(create, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		title := strings.TrimSpace(pickArg(args, "title"))
		project := int64(numArg(args, "project_id"))
		if title == "" || project <= 0 {
			return nil, fmt.Errorf("project_id and title are required")
		}
		payload := map[string]any{"project_id": project, "title": title}
		for _, key := range []string{"description", "due", "remind"} {
			if v, ok := args[key].(string); ok && v != "" {
				payload[key] = v
			}
		}
		if raw := pickArg(args, "priority"); raw != "" {
			p, err := priorityValue(raw)
			if err != nil {
				return nil, err
			}
			payload["priority"] = p
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		if raw := pickArg(args, "owner"); raw != "" {
			id, err := c.resolveUserID(ctx, raw)
			if err != nil {
				return nil, err
			}
			payload["owner_id"] = id
		}
		if raw := pickArg(args, "assignees"); raw != "" {
			var ids []int64
			if !strings.EqualFold(strings.TrimSpace(raw), "none") {
				for part := range strings.SplitSeq(raw, ",") {
					part = strings.TrimSpace(part)
					if part == "" {
						continue
					}
					id, err := c.resolveUserID(ctx, part)
					if err != nil {
						return nil, err
					}
					ids = append(ids, id)
				}
			}
			payload["assignee_ids"] = ids
		}
		if parent := int64(numArg(args, "parent_id")); parent > 0 {
			payload["parent_id"] = parent
		}
		if v, ok := args["notify_email"].(bool); ok {
			payload["notify_email"] = v
		}
		created, err := c.createTask(ctx, payload)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(created)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, create)

	edit := mcp.NewTool(
		"task_edit",
		mcp.WithDescription("Change task content. Use task_action for state transitions."),
		mcp.WithNumber("id", mcp.Required(), mcp.Description("task ID")),
		mcp.WithString("title", mcp.Description("new title")),
		mcp.WithString("description", mcp.Description("new description")),
		mcp.WithString("due", mcp.Description("due date YYYY-MM-DD (empty clears)")),
		mcp.WithString("remind", mcp.Description("reminder date YYYY-MM-DD (empty clears)")),
		mcp.WithString("priority", mcp.Description("high, normal, low or 1-3")),
		mcp.WithString("assignees", mcp.Description("comma-separated user IDs, emails or names; none clears")),
		mcp.WithString("owner", mcp.Description("owner ID, email or name")),
		mcp.WithNumber("project_id", mcp.Description("new project ID")),
		mcp.WithNumber("parent_id", mcp.Description("new parent task ID (0 clears)")),
		mcp.WithBoolean("notify_email", mcp.Description("notify assignees by email")),
	)
	s.AddTool(edit, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		id := int64(numArg(args, "id"))
		if id <= 0 {
			return nil, fmt.Errorf("id is required")
		}
		payload := map[string]any{}
		for _, key := range []string{"title", "description", "due", "remind"} {
			if v, ok := args[key].(string); ok {
				payload[key] = v
			}
		}
		if v, ok := args["priority"].(string); ok {
			p, err := priorityValue(v)
			if err != nil {
				return nil, err
			}
			payload["priority"] = p
		}
		if v, ok := args["notify_email"].(bool); ok {
			payload["notify_email"] = v
		}
		if v, ok := args["project_id"].(float64); ok {
			payload["project_id"] = int64(v)
		}
		if v, ok := args["parent_id"].(float64); ok {
			payload["parent_id"] = int64(v)
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		if raw, ok := args["owner"].(string); ok {
			uid, err := c.resolveUserID(ctx, raw)
			if err != nil {
				return nil, err
			}
			payload["owner_id"] = uid
		}
		if raw, ok := args["assignees"].(string); ok {
			var ids []int64
			if !strings.EqualFold(strings.TrimSpace(raw), "none") {
				for part := range strings.SplitSeq(raw, ",") {
					part = strings.TrimSpace(part)
					if part == "" {
						continue
					}
					uid, err := c.resolveUserID(ctx, part)
					if err != nil {
						return nil, err
					}
					ids = append(ids, uid)
				}
			}
			payload["assignee_ids"] = ids
		}
		if len(payload) == 0 {
			return nil, fmt.Errorf("no changed field supplied")
		}
		updated, err := c.patchTask(ctx, id, payload)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(updated)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, edit)

	action := mcp.NewTool(
		"task_action",
		mcp.WithDescription("Move a task through its lifecycle: start, finish, reject, reopen or discard."),
		mcp.WithNumber("id", mcp.Required(), mcp.Description("task ID")),
		mcp.WithString("action", mcp.Required(), mcp.Description("start, finish, reject, reopen or discard")),
		mcp.WithString("reason", mcp.Description("required for reject and discard")),
	)
	s.AddTool(action, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		id := int64(numArg(args, "id"))
		kind := strings.ToLower(strings.TrimSpace(pickArg(args, "action")))
		if id <= 0 || kind == "" {
			return nil, fmt.Errorf("id and action are required")
		}
		reason := pickArg(args, "reason")
		if (kind == "reject" || kind == "discard") && strings.TrimSpace(reason) == "" {
			return nil, fmt.Errorf("reason is required for %s", kind)
		}
		switch kind {
		case "start", "finish", "reject", "reopen", "discard":
		default:
			return nil, fmt.Errorf("unknown action %q", kind)
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		task, err := c.action(ctx, id, kind, reason)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(task)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, action)

	comment := mcp.NewTool(
		"task_comment",
		mcp.WithDescription("Add a comment to a task's history."),
		mcp.WithNumber("id", mcp.Required(), mcp.Description("task ID")),
		mcp.WithString("body", mcp.Required(), mcp.Description("comment text")),
	)
	s.AddTool(comment, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		id := int64(numArg(args, "id"))
		body := strings.TrimSpace(pickArg(args, "body"))
		if id <= 0 || body == "" {
			return nil, fmt.Errorf("id and body are required")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		if err := c.addComment(ctx, id, body); err != nil {
			return nil, err
		}
		return mcp.NewToolResultText("comment added"), nil
	})
	BuiltinTools = append(BuiltinTools, comment)

	events := mcp.NewTool(
		"task_events",
		mcp.WithDescription("Show the history of a task."),
		mcp.WithNumber("id", mcp.Required(), mcp.Description("task ID")),
	)
	s.AddTool(events, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		id := int64(numArg(args, "id"))
		if id <= 0 {
			return nil, fmt.Errorf("id is required")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		list, err := c.taskEvents(ctx, id)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(list)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, events)

	projects := mcp.NewTool(
		"projects",
		mcp.WithDescription("List projects."),
		mcp.WithBoolean("archived", mcp.Description("include archived projects")),
	)
	s.AddTool(projects, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		archived, _ := args["archived"].(bool)
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		list, err := c.projects(ctx, archived)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(list)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, projects)

	projectCreate := mcp.NewTool(
		"project_create",
		mcp.WithDescription("Create a project."),
		mcp.WithString("title", mcp.Required(), mcp.Description("project title")),
		mcp.WithString("description", mcp.Description("project description")),
	)
	s.AddTool(projectCreate, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		title := strings.TrimSpace(pickArg(args, "title"))
		if title == "" {
			return nil, fmt.Errorf("title is required")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return nil, err
		}
		p, err := c.createProject(ctx, title, pickArg(args, "description"))
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(p)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, projectCreate)
}
