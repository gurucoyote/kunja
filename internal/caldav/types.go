package caldav

import (
	"time"
)

// Calendar represents a CalDAV calendar.
type Calendar struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	URL   string `json:"url"`
	Color string `json:"color"`
	// Foreign is true when the calendar belongs to another account.
	Foreign bool `json:"foreign,omitempty"`
	// Owner is the display name of the calendar owner's principal.
	Owner string `json:"owner,omitempty"`
	// Shares lists the other people this calendar is shared with.
	Shares []Share `json:"shares,omitempty"`
}

// EventSummary is a lightweight event representation for listings.
type EventSummary struct {
	UID         string `json:"uid"`
	Summary     string `json:"summary"`
	Description string `json:"description"`
	Start       string `json:"start"`
	End         string `json:"end"`
	Location    string `json:"location"`
	AllDay      bool   `json:"all_day"`
	Calendar    string `json:"calendar,omitempty"`
}

// EventDetail holds the full detail of a single calendar event.
type EventDetail struct {
	UID         string     `json:"uid"`
	Summary     string     `json:"summary"`
	Description string     `json:"description"`
	Start       string     `json:"start"`
	End         string     `json:"end"`
	Location    string     `json:"location"`
	AllDay      bool       `json:"all_day"`
	Attendees   []Attendee `json:"attendees"`
	Alarms      []Alarm    `json:"alarms"`
	Recurrence  string     `json:"recurrence"`
	RawICAL     string     `json:"raw_ical"`
}

// Attendee represents an event participant.
type Attendee struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Alarm represents an event alarm.
type Alarm struct {
	Trigger string `json:"trigger"`
}

// BusyBlock represents a free/busy time block.
type BusyBlock struct {
	Start   string `json:"start"`
	End     string `json:"end"`
	Type    string `json:"type"`
	Summary string `json:"summary"`
}

// CreateParams holds parameters for creating a new event.
type CreateParams struct {
	Summary      string
	Start        time.Time
	End          time.Time
	Description  string
	Location     string
	AlarmMinutes *int
	// AllDay writes VALUE=DATE instead of a UTC timestamp: the day, not a
	// time slot. End stays exclusive, as everywhere in iCal.
	AllDay bool
}

// UpdateParams holds parameters for updating an existing event.
type UpdateParams struct {
	Summary     *string
	Description *string
	Location    *string
	Start       *time.Time
	End         *time.Time
	// AllDay switches the stored DTSTART/DTEND between VALUE=DATE and
	// UTC date-times. When true, Start and End are required.
	AllDay *bool
}

// SearchOptions holds parameters for searching events.
type SearchOptions struct {
	CalendarID string
	Start      time.Time
	End        time.Time
}
