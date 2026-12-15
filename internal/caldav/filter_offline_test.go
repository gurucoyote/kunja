package caldav

import (
	"strings"
	"testing"
	"time"
)

// Claim: filterFrom keeps an event that starts exactly at the boundary
// and drops the one before it. Otherwise the first event of the day
// disappears or the last one of the previous day shows up.
func TestFilterFromKeepsBoundaryEvent(t *testing.T) {
	from := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	events := []EventSummary{
		{UID: "vorher", Start: "2026-12-09T23:59:00Z"},
		{UID: "grenze", Start: "2026-12-10T00:00:00Z"},
		{UID: "spaeter", Start: "2026-12-10T15:00:00Z"},
	}
	got := filterFrom(events, from)
	var ids []string
	for _, e := range got {
		ids = append(ids, e.UID)
	}
	if strings.Join(ids, ",") != "grenze,spaeter" {
		t.Errorf("gefiltert = %v, want grenze,spaeter", ids)
	}
}
