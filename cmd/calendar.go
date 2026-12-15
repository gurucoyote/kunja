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

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type calendarInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type calendarEvent struct {
	UID      string `json:"uid"`
	Summary  string `json:"summary"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Location string `json:"location"`
	AllDay   bool   `json:"all_day"`
	Calendar string `json:"calendar"`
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
		http:  &http.Client{Timeout: 30 * time.Second},
	}
}

func currentCalendarClient() (*calendarAPIClient, error) {
	base := viper.GetString("baseurl")
	if base == "" {
		base = viper.GetString("baseUrl")
	}
	token := viper.GetString("token")
	if base == "" || token == "" {
		return nil, fmt.Errorf("missing baseurl or token; run kronach login first")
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
		for _, cal := range cals {
			fmt.Println(cal.Name)
		}
		return nil
	},
}

var calendarEventsCmd = &cobra.Command{
	Use:   "events",
	Short: "List events in a date range",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		calendar, _ := cmd.Flags().GetString("calendar")
		from, _ := cmd.Flags().GetString("from")
		to, _ := cmd.Flags().GetString("to")
		events, err := c.events(cmd.Context(), calendar, from, to)
		if err != nil {
			return err
		}
		for _, ev := range events {
			fmt.Printf("%s\t%s\t%s\t%s\n", ev.Start, ev.Summary, ev.Location, ev.UID)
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
		payload := map[string]any{}
		for _, flag := range []string{"calendar", "summary", "start", "end", "description", "location"} {
			if v, _ := cmd.Flags().GetString(flag); v != "" {
				payload[flag] = v
			}
		}
		if allDay, _ := cmd.Flags().GetBool("all-day"); allDay {
			payload["all_day"] = true
		}
		uid, err := c.create(cmd.Context(), payload)
		if err != nil {
			return err
		}
		fmt.Println("Created event", uid)
		return nil
	},
}

var calendarUpdateCmd = &cobra.Command{
	Use:   "update <uid>",
	Short: "Update an event",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		patch := map[string]any{}
		for _, flag := range []string{"calendar", "summary", "start", "end", "description", "location"} {
			if cmd.Flags().Changed(flag) {
				v, _ := cmd.Flags().GetString(flag)
				patch[flag] = v
			}
		}
		if cmd.Flags().Changed("all-day") {
			allDay, _ := cmd.Flags().GetBool("all-day")
			patch["all_day"] = allDay
		}
		if err := c.update(cmd.Context(), args[0], patch); err != nil {
			return err
		}
		fmt.Println("Updated event", args[0])
		return nil
	},
}

var calendarDeleteCmd = &cobra.Command{
	Use:   "delete <uid>",
	Short: "Delete an event",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentCalendarClient()
		if err != nil {
			return err
		}
		calendar, _ := cmd.Flags().GetString("calendar")
		if err := c.delete(cmd.Context(), calendar, args[0]); err != nil {
			return err
		}
		fmt.Println("Deleted event", args[0])
		return nil
	},
}

func init() {
	calendarEventsCmd.Flags().String("calendar", "", "calendar name")
	calendarEventsCmd.Flags().String("from", "", "start date YYYY-MM-DD")
	calendarEventsCmd.Flags().String("to", "", "end date YYYY-MM-DD")

	calendarNewCmd.Flags().String("calendar", "", "calendar name")
	calendarNewCmd.Flags().String("summary", "", "event title")
	calendarNewCmd.Flags().String("start", "", "start time (RFC3339 or YYYY-MM-DD for all-day)")
	calendarNewCmd.Flags().String("end", "", "end time (RFC3339 or YYYY-MM-DD for all-day)")
	calendarNewCmd.Flags().String("description", "", "event description")
	calendarNewCmd.Flags().String("location", "", "event location")
	calendarNewCmd.Flags().Bool("all-day", false, "all-day event")

	calendarUpdateCmd.Flags().String("calendar", "", "calendar name")
	calendarUpdateCmd.Flags().String("summary", "", "event title")
	calendarUpdateCmd.Flags().String("start", "", "start time (RFC3339 or YYYY-MM-DD for all-day)")
	calendarUpdateCmd.Flags().String("end", "", "end time (RFC3339 or YYYY-MM-DD for all-day)")
	calendarUpdateCmd.Flags().String("description", "", "event description")
	calendarUpdateCmd.Flags().String("location", "", "event location")
	calendarUpdateCmd.Flags().Bool("all-day", false, "all-day event")

	calendarDeleteCmd.Flags().String("calendar", "", "calendar name")

	calendarCmd.AddCommand(calendarCalendarsCmd, calendarEventsCmd, calendarNewCmd, calendarUpdateCmd, calendarDeleteCmd)
	rootCmd.AddCommand(calendarCmd)
}
