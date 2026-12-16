package caldav

import (
	"context"
	"sync"
	"time"
)

// LazyClient creates the underlying CalDAV client on first use, so a khd
// start does not depend on the calendar server being reachable. A failed
// discovery is retried on the next call.
type LazyClient struct {
	cfg    Config
	mu     sync.Mutex
	client *Client
}

// NewLazyClient wraps a configuration without contacting the server yet.
func NewLazyClient(cfg Config) *LazyClient {
	return &LazyClient{cfg: cfg}
}

func (l *LazyClient) get() (*Client, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.client != nil {
		return l.client, nil
	}
	client, err := NewClient(l.cfg)
	if err != nil {
		return nil, err
	}
	l.client = client
	return client, nil
}

func (l *LazyClient) ListCalendars(ctx context.Context) ([]Calendar, error) {
	client, err := l.get()
	if err != nil {
		return nil, err
	}
	return client.ListCalendars(ctx)
}

func (l *LazyClient) ListCalendarsWithSharing(ctx context.Context) ([]Calendar, error) {
	client, err := l.get()
	if err != nil {
		return nil, err
	}
	return client.ListCalendarsWithSharing(ctx)
}

func (l *LazyClient) ListEvents(ctx context.Context, calendarID string, start, end time.Time) ([]EventSummary, error) {
	client, err := l.get()
	if err != nil {
		return nil, err
	}
	return client.ListEvents(ctx, calendarID, start, end)
}

func (l *LazyClient) CreateEvent(ctx context.Context, calendarID string, params CreateParams) (string, error) {
	client, err := l.get()
	if err != nil {
		return "", err
	}
	return client.CreateEvent(ctx, calendarID, params)
}

func (l *LazyClient) UpdateEvent(ctx context.Context, calendarID, uid string, params UpdateParams) error {
	client, err := l.get()
	if err != nil {
		return err
	}
	return client.UpdateEvent(ctx, calendarID, uid, params)
}

func (l *LazyClient) DeleteEvent(ctx context.Context, calendarID, uid string) error {
	client, err := l.get()
	if err != nil {
		return err
	}
	return client.DeleteEvent(ctx, calendarID, uid)
}

func (l *LazyClient) FindEventCalendar(ctx context.Context, uidPrefix string) (string, string, error) {
	client, err := l.get()
	if err != nil {
		return "", "", err
	}
	return client.FindEventCalendar(ctx, uidPrefix)
}
