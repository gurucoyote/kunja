package core

import (
	"testing"
	"time"
)

func TestDueDateScore(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		due  time.Time
		want int
	}{
		{"unset", time.Time{}, 0},
		{"overdue", now.Add(-time.Hour), 6},
		{"today", now.Add(2 * time.Hour), 5},
		{"tomorrow", now.Add(24 * time.Hour), 4},
		{"two days", now.Add(48 * time.Hour), 3},
		{"five days", now.Add(5 * 24 * time.Hour), 2},
		{"ten days", now.Add(10 * 24 * time.Hour), 1},
		{"twelve days", now.Add(12 * 24 * time.Hour), 0},
		{"someday", now.Add(15 * 24 * time.Hour), -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := dueDateScore(tc.due, now); got != tc.want {
				t.Fatalf("dueDateScore = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCalculateUrgency(t *testing.T) {
	done := &Task{Done: true, Priority: 3, IsFavorite: true}
	done.CalculateUrgency()
	if done.Urgency != 0 {
		t.Fatalf("done task urgency = %v, want 0", done.Urgency)
	}

	plain := &Task{Priority: 2}
	plain.CalculateUrgency()
	if plain.Urgency != 3 {
		t.Fatalf("plain task urgency = %v, want 3 (1 base + 2 priority)", plain.Urgency)
	}

	favorite := &Task{Priority: 1, IsFavorite: true}
	favorite.CalculateUrgency()
	if favorite.Urgency != 3 {
		t.Fatalf("favorite task urgency = %v, want 3 (1 base + 1 priority + 1 favorite)", favorite.Urgency)
	}

	overdue := &Task{Priority: 0, DueDate: time.Now().Add(-48 * time.Hour)}
	overdue.CalculateUrgency()
	if overdue.Urgency != 7 {
		t.Fatalf("overdue task urgency = %v, want 7 (1 base + 6 overdue)", overdue.Urgency)
	}
}
