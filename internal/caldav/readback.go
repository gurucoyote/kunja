package caldav

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// EventICS fetches the stored iCalendar text of one event. Creating is not the
// same as storing: a server may normalise dates, and only the raw text shows
// whether an all-day event stayed a day.
func (c *Client) EventICS(ctx context.Context, calendarID, uid string) (string, error) {
	cal, err := c.ResolveCalendar(ctx, calendarID)
	if err != nil {
		return "", err
	}
	calURL, err := c.ensureURL(strings.TrimSuffix(cal.URL, "/") + "/" + uid + ".ics")
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, calURL, nil)
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(c.config.Username, c.config.Password)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET event returned %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}
