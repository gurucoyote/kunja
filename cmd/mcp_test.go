package cmd

import (
	"testing"
	"time"
)

func TestParseTSWithFrom(t *testing.T) {
	got, err := parseTS("2026-12-14")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
	if !got.Equal(want) {
		t.Fatalf("parseTS(date) = %v, want %v", got, want)
	}

	got, err = parseTSWithFrom("2026-12-14T10:30:00", "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	want = time.Date(2026, 12, 14, 10, 30, 0, 0, berlin)
	if !got.Equal(want) {
		t.Fatalf("naive datetime = %v, want %v", got, want)
	}

	if _, err := parseTS("nonsense"); err == nil {
		t.Fatal("parseTS accepted nonsense")
	}
}

func TestParseDur(t *testing.T) {
	tests := []struct {
		name string
		args map[string]any
		want time.Duration
	}{
		{"structured fields", map[string]any{"hours": float64(2), "minutes": float64(30)}, 150 * time.Minute},
		{"go duration", map[string]any{"dur": "1h15m"}, 75 * time.Minute},
		{"iso duration", map[string]any{"dur": "P1DT2H"}, 26 * time.Hour},
		{"human phrase", map[string]any{"dur": "2 hours 30 min"}, 150 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseDur(tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("parseDur = %v, want %v", got, tc.want)
			}
		})
	}
	if _, err := parseDur(map[string]any{}); err == nil {
		t.Fatal("parseDur accepted empty args")
	}
}
