package caldav

import (
	"testing"
	"time"

	"github.com/emersion/go-ical"
)

func TestSetDateProp(t *testing.T) {
	ev := ical.NewEvent()
	setDateProp(*ev, ical.PropDateTimeStart, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))
	prop := ev.Props.Get(ical.PropDateTimeStart)
	if prop == nil {
		t.Fatal("DTSTART missing")
	}
	if prop.ValueType() != ical.ValueDate {
		t.Fatalf("value type = %q, want DATE", prop.ValueType())
	}
	if prop.Value != "20261218" {
		t.Fatalf("value = %q, want 20261218", prop.Value)
	}
}
