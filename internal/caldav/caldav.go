// Package caldav is the CalDAV client taken over from lait's internal/caldav.

package caldav

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
)

// Config holds CalDAV connection settings; they come from the server config
// (or the legacy CALDAV_* environment fallback), never from the repository.
type Config struct {
	BaseURL  string
	Username string
	Password string
}

// FromEnv builds the configuration from CALDAV_BASE_URL, CALDAV_USERNAME and
// CALDAV_PASSWORD. Empty fields mean "not configured", not "empty password".
func FromEnv(getenv func(string) string) (Config, error) {
	cfg := Config{
		BaseURL:  strings.TrimRight(strings.TrimSpace(getenv("CALDAV_BASE_URL")), "/"),
		Username: strings.TrimSpace(getenv("CALDAV_USERNAME")),
		Password: strings.TrimSpace(getenv("CALDAV_PASSWORD")),
	}
	var missing []string
	if cfg.BaseURL == "" {
		missing = append(missing, "CALDAV_BASE_URL")
	}
	if cfg.Username == "" {
		missing = append(missing, "CALDAV_USERNAME")
	}
	if cfg.Password == "" {
		missing = append(missing, "CALDAV_PASSWORD")
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("calendar is not configured: %s %s missing",
			strings.Join(missing, ", "), pluralVerb(len(missing)))
	}
	return cfg, nil
}

func pluralVerb(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// Client wraps a CalDAV client with cached discovery paths.
type Client struct {
	client        *caldav.Client
	config        Config
	principalPath string
	calendarHome  string
	http          *http.Client
}

// httpClient returns the bounded client every request goes through: a CalDAV
// server that hangs must not hang the agent.
func (c *Client) httpClient() *http.Client {
	if c.http == nil {
		c.http = &http.Client{Timeout: 30 * time.Second}
	}
	return c.http
}

// NewClient creates and initializes a CalDAV client by discovering
// the current user principal and calendar home set.
func NewClient(cfg Config) (*Client, error) {
	httpClient := &http.Client{Timeout: 30 * time.Second}

	authClient := webdav.HTTPClientWithBasicAuth(httpClient, cfg.Username, cfg.Password)

	calClient, err := caldav.NewClient(authClient, cfg.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("creating caldav client: %w", err)
	}

	ctx := context.Background()

	principalPath, err := calClient.FindCurrentUserPrincipal(ctx)
	if err != nil {
		return nil, fmt.Errorf("discovering principal: %w", err)
	}

	calendarHome, err := calClient.FindCalendarHomeSet(ctx, principalPath)
	if err != nil {
		return nil, fmt.Errorf("discovering calendar home set: %w", err)
	}

	return &Client{
		client:        calClient,
		config:        cfg,
		principalPath: principalPath,
		calendarHome:  calendarHome,
		http:          httpClient,
	}, nil
}

// PrincipalPath returns the discovered current-user-principal path.
func (c *Client) PrincipalPath() string {
	return c.principalPath
}

// CalendarHome returns the discovered calendar-home-set path.
func (c *Client) CalendarHome() string {
	return c.calendarHome
}

// CalDAVClient returns the underlying caldav.Client for direct API access.
func (c *Client) CalDAVClient() *caldav.Client {
	return c.client
}

// ensureURL parses a relative path against the base URL.
func (c *Client) ensureURL(path string) (string, error) {
	base, err := url.Parse(c.config.BaseURL)
	if err != nil {
		return "", fmt.Errorf("parsing base URL: %w", err)
	}
	ref, err := url.Parse(path)
	if err != nil {
		return "", fmt.Errorf("parsing path: %w", err)
	}
	return base.ResolveReference(ref).String(), nil
}

// ListCalendars discovers all calendars and returns them as our Calendar type.
func (c *Client) ListCalendars(ctx context.Context) ([]Calendar, error) {
	calendars, err := c.client.FindCalendars(ctx, c.calendarHome)
	if err != nil {
		return nil, fmt.Errorf("finding calendars: %w", err)
	}

	result := make([]Calendar, len(calendars))
	for i, cal := range calendars {
		result[i] = Calendar{
			ID:    cal.Name,
			Name:  cal.Name,
			URL:   cal.Path,
			Color: "",
		}
	}
	return result, nil
}

// ListCalendarsWithSharing lists the calendars and reads their sharing state:
// who owns them and whom they are shared with. It costs one request per
// calendar, so the plain list stays free of it.
func (c *Client) ListCalendarsWithSharing(ctx context.Context) ([]Calendar, error) {
	cals, err := c.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	own := c.principalInfo(ctx, c.principalPath)
	if email := normalizeEmail(c.config.Username); email != "" {
		own.Addresses = append(own.Addresses, email)
	}
	ownerCache := map[string]principalInfo{normalizePath(c.principalPath): own}
	for i := range cals {
		url, err := c.ensureURL(cals[i].URL)
		if err != nil {
			continue
		}
		answer, err := c.calendarSharing(ctx, url)
		if err != nil {
			continue // a server without sharing answers keeps the calendar
		}
		owner := own
		if key := normalizePath(answer.Owner); key != "" && key != normalizePath(c.principalPath) {
			if cached, ok := ownerCache[key]; ok {
				owner = cached
			} else {
				owner = c.principalInfo(ctx, answer.Owner)
				ownerCache[key] = owner
			}
		}
		foreign, ownerName, shares := resolveSharing(answer, c.principalPath, own, owner)
		cals[i].Foreign = foreign
		cals[i].Owner = ownerName
		cals[i].Shares = shares
	}
	return cals, nil
}

// ResolveCalendar finds a calendar by exact Name match, then by substring
// match on URL (for UUID-based lookup). Returns an error listing available
// names if no match is found.
func (c *Client) ResolveCalendar(ctx context.Context, id string) (*Calendar, error) {
	calendars, err := c.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}

	// Exact match on Name
	for i := range calendars {
		if strings.EqualFold(calendars[i].Name, id) {
			return &calendars[i], nil
		}
	}

	// Substring match on URL
	for i := range calendars {
		if strings.Contains(calendars[i].URL, id) {
			return &calendars[i], nil
		}
	}

	names := make([]string, len(calendars))
	for i, cal := range calendars {
		names[i] = cal.Name
	}

	return nil, fmt.Errorf("calendar not found: %s. Available: %v", id, names)
}
