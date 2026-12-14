package tracker

import "testing"

func TestDeriveState(t *testing.T) {
	pe := int64(2)
	tests := []struct {
		name      string
		task      Task
		approvals []Approval
		want      State
	}{
		{
			name: "fresh task is new",
			task: Task{OwnerID: 1, AssigneeID: &pe},
			want: StateNew,
		},
		{
			name: "started task is in progress",
			task: Task{OwnerID: 1, AssigneeID: &pe, StartedAt: "2026-12-14T10:00:00Z"},
			want: StateInProgress,
		},
		{
			name:      "one approval means done, not accepted",
			task:      Task{OwnerID: 1, AssigneeID: &pe, StartedAt: "x"},
			approvals: []Approval{{TaskID: 1, UserID: 1}},
			want:      StateDone,
		},
		{
			name:      "both approvals mean accepted",
			task:      Task{OwnerID: 1, AssigneeID: &pe, StartedAt: "x"},
			approvals: []Approval{{TaskID: 1, UserID: 1}, {TaskID: 1, UserID: 2}},
			want:      StateAccepted,
		},
		{
			name:      "same person needs one approval only",
			task:      Task{OwnerID: 1, AssigneeID: func() *int64 { v := int64(1); return &v }()},
			approvals: []Approval{{TaskID: 1, UserID: 1}},
			want:      StateAccepted,
		},
		{
			name:      "approval of a foreign user does not count",
			task:      Task{OwnerID: 1, AssigneeID: &pe},
			approvals: []Approval{{TaskID: 1, UserID: 3}},
			want:      StateNew,
		},
		{
			name:      "no assignee cannot be accepted",
			task:      Task{OwnerID: 1},
			approvals: []Approval{{TaskID: 1, UserID: 1}},
			want:      StateNew,
		},
		{
			name:      "discarded wins over approvals",
			task:      Task{OwnerID: 1, AssigneeID: &pe, DiscardedAt: "x"},
			approvals: []Approval{{TaskID: 1, UserID: 1}, {TaskID: 1, UserID: 2}},
			want:      StateDiscarded,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := DeriveState(tc.task, tc.approvals); got != tc.want {
				t.Fatalf("DeriveState = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestParseDueDate(t *testing.T) {
	if got, err := ParseDueDate("2026-12-14"); err != nil || got != "2026-12-14" {
		t.Fatalf("ParseDueDate valid = %q, %v", got, err)
	}
	if got, err := ParseDueDate(""); err != nil || got != "" {
		t.Fatalf("ParseDueDate empty = %q, %v", got, err)
	}
	if _, err := ParseDueDate("14.12.2026"); err == nil {
		t.Fatal("ParseDueDate accepted a German date format")
	}
}
