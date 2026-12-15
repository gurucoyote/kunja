package cmd

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerCalendarTools exposes the calendar API to agents. The tools call the
// kronach HTTP API like every other client; no CalDAV credentials live here.
func registerCalendarTools(s *server.MCPServer) {
	list := mcp.NewTool(
		"calendar_list",
		mcp.WithDescription("List calendars available on the kronach server."),
	)
	s.AddTool(list, func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		c, err := currentCalendarClient()
		if err != nil {
			return nil, err
		}
		cals, err := c.calendars(ctx)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(cals)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, list)

	events := mcp.NewTool(
		"calendar_events",
		mcp.WithDescription("List calendar events in a date range (default today to seven days ahead)."),
		mcp.WithString("calendar", mcp.Description("calendar name")),
		mcp.WithString("from", mcp.Description("start date YYYY-MM-DD")),
		mcp.WithString("to", mcp.Description("end date YYYY-MM-DD")),
	)
	s.AddTool(events, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		calendar, _ := args["calendar"].(string)
		from, _ := args["from"].(string)
		to, _ := args["to"].(string)
		c, err := currentCalendarClient()
		if err != nil {
			return nil, err
		}
		list, err := c.events(ctx, calendar, from, to)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(list)
		return mcp.NewToolResultText(string(raw)), nil
	})
	BuiltinTools = append(BuiltinTools, events)

	create := mcp.NewTool(
		"calendar_create",
		mcp.WithDescription("Create a calendar event."),
		mcp.WithString("calendar", mcp.Description("calendar name")),
		mcp.WithString("summary", mcp.Required(), mcp.Description("event title")),
		mcp.WithString("start", mcp.Description("start time (RFC3339, or YYYY-MM-DD for all-day)")),
		mcp.WithString("end", mcp.Description("end time (RFC3339, or YYYY-MM-DD for all-day)")),
		mcp.WithString("description", mcp.Description("event description")),
		mcp.WithString("location", mcp.Description("event location")),
		mcp.WithBoolean("all_day", mcp.Description("all-day event")),
	)
	s.AddTool(create, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		payload := calendarPayloadFromArgs(args)
		if payload["summary"] == nil || payload["summary"] == "" {
			return nil, fmt.Errorf("summary is required")
		}
		c, err := currentCalendarClient()
		if err != nil {
			return nil, err
		}
		uid, err := c.create(ctx, payload)
		if err != nil {
			return nil, err
		}
		return mcp.NewToolResultText("Created event " + uid), nil
	})
	BuiltinTools = append(BuiltinTools, create)

	update := mcp.NewTool(
		"calendar_update",
		mcp.WithDescription("Update a calendar event."),
		mcp.WithString("uid", mcp.Required(), mcp.Description("event UID")),
		mcp.WithString("calendar", mcp.Description("calendar name")),
		mcp.WithString("summary", mcp.Description("event title")),
		mcp.WithString("start", mcp.Description("start time (RFC3339, or YYYY-MM-DD for all-day)")),
		mcp.WithString("end", mcp.Description("end time (RFC3339, or YYYY-MM-DD for all-day)")),
		mcp.WithString("description", mcp.Description("event description")),
		mcp.WithString("location", mcp.Description("event location")),
		mcp.WithBoolean("all_day", mcp.Description("all-day event")),
	)
	s.AddTool(update, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		uid, _ := args["uid"].(string)
		if uid == "" {
			return nil, fmt.Errorf("uid is required")
		}
		payload := calendarPayloadFromArgs(args)
		delete(payload, "uid")
		c, err := currentCalendarClient()
		if err != nil {
			return nil, err
		}
		if err := c.update(ctx, uid, payload); err != nil {
			return nil, err
		}
		return mcp.NewToolResultText("Updated event " + uid), nil
	})
	BuiltinTools = append(BuiltinTools, update)

	del := mcp.NewTool(
		"calendar_delete",
		mcp.WithDescription("Delete a calendar event."),
		mcp.WithString("uid", mcp.Required(), mcp.Description("event UID")),
		mcp.WithString("calendar", mcp.Description("calendar name")),
	)
	s.AddTool(del, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, _ := req.Params.Arguments.(map[string]any)
		uid, _ := args["uid"].(string)
		if uid == "" {
			return nil, fmt.Errorf("uid is required")
		}
		calendar, _ := args["calendar"].(string)
		c, err := currentCalendarClient()
		if err != nil {
			return nil, err
		}
		if err := c.delete(ctx, calendar, uid); err != nil {
			return nil, err
		}
		return mcp.NewToolResultText("Deleted event " + uid), nil
	})
	BuiltinTools = append(BuiltinTools, del)
}

func calendarPayloadFromArgs(args map[string]any) map[string]any {
	payload := map[string]any{}
	for _, key := range []string{"calendar", "summary", "start", "end", "description", "location"} {
		if v, ok := args[key].(string); ok && v != "" {
			payload[key] = v
		}
	}
	if v, ok := args["all_day"].(bool); ok {
		payload["all_day"] = v
	}
	return payload
}
