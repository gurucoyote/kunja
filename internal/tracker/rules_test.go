package tracker

import (
	"context"
	"errors"
	"testing"
)

func TestRequiredApprovers(t *testing.T) {
	pe := int64(2)
	tests := []struct {
		name     string
		owner    int64
		assignee *int64
		want     []int64
	}{
		{"different people", 1, &pe, []int64{1, 2}},
		{"same person counted once", 1, func() *int64 { v := int64(1); return &v }(), []int64{1}},
		{"no assignee leaves owner", 1, nil, []int64{1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RequiredApprovers(tc.owner, tc.assignee)
			if len(got) != len(tc.want) {
				t.Fatalf("RequiredApprovers = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("RequiredApprovers = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestCountedApproversIgnoresFormerMembers(t *testing.T) {
	pe := int64(2)
	task := Task{OwnerID: 1, AssigneeID: &pe}
	got := CountedApprovers(task, []Approval{
		{TaskID: 1, UserID: 1},
		{TaskID: 1, UserID: 3},
	})
	want := []int64{1}
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("CountedApprovers = %v, want %v", got, want)
	}
}

func TestStateIsOpen(t *testing.T) {
	tests := []struct {
		state State
		want  bool
	}{
		{StateNew, true},
		{StateInProgress, true},
		{StateDone, true},
		{StateAccepted, false},
		{StateDiscarded, false},
	}
	for _, tc := range tests {
		if got := tc.state.IsOpen(); got != tc.want {
			t.Fatalf("%s.IsOpen() = %v, want %v", tc.state, got, tc.want)
		}
	}
}

func TestListTaskViews(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	stranger, err := s.CreateUser(ctx, "Fremd", "fremd@example.org", "")
	if err != nil {
		t.Fatal(err)
	}

	mine, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "meins", OwnerID: martin, AssigneeID: &pe,
		DueDate: "2026-12-10",
	})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "fremd", OwnerID: stranger, AssigneeID: &stranger,
		RemindAt: "2026-12-14",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Discard(ctx, foreign.ID, stranger, "erledigt"); err != nil {
		t.Fatal(err)
	}

	titles := func(tasks []Task) []string {
		out := make([]string, len(tasks))
		for i, task := range tasks {
			out[i] = task.Title
		}
		return out
	}

	all, err := s.ListTasks(ctx, Filter{View: "all", Today: "2026-12-14"})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(all); len(got) != 2 {
		t.Fatalf("view=all got %v, want both tasks", got)
	}

	open, err := s.ListTasks(ctx, Filter{View: "open", Today: "2026-12-14"})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(open); len(got) != 1 || got[0] != mine.Title {
		t.Fatalf("view=open got %v, want only %q", got, mine.Title)
	}

	mineView, err := s.ListTasks(ctx, Filter{View: "mine", UserID: martin, Today: "2026-12-14"})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(mineView); len(got) != 1 || got[0] != mine.Title {
		t.Fatalf("view=mine got %v, want only %q", got, mine.Title)
	}

	today, err := s.ListTasks(ctx, Filter{View: "today", Today: "2026-12-14"})
	if err != nil {
		t.Fatal(err)
	}
	if got := titles(today); len(got) != 1 || got[0] != mine.Title {
		t.Fatalf("view=today got %v, want only overdue %q", got, mine.Title)
	}

	if _, err := s.ListTasks(ctx, Filter{View: "bogus"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown view err=%v, want ErrInvalid", err)
	}
}

func TestDeleteTaskCascadesToChildren(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	parent, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "P", OwnerID: martin, AssigneeID: &pe})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "C", OwnerID: martin, AssigneeID: &pe, ParentID: &parent.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTask(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTask(ctx, child.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("child after parent delete err=%v, want ErrNotFound", err)
	}
}

func TestReopenDiscardedClearsDiscardedAt(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Alt", OwnerID: martin, AssigneeID: &pe})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Discard(ctx, task.ID, martin, "nicht nötig"); err != nil {
		t.Fatal(err)
	}
	reopened, err := s.Reopen(ctx, task.ID, martin)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.State != StateInProgress || reopened.DiscardedAt != "" {
		t.Fatalf("after reopen state=%s discarded_at=%q", reopened.State, reopened.DiscardedAt)
	}
}

func TestDiscardAcceptedForbidden(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Fertig", OwnerID: martin, AssigneeID: &pe})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, pe); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Discard(ctx, task.ID, martin, "zu spät"); !errors.Is(err, ErrBadTransition) {
		t.Fatalf("discard accepted err=%v, want ErrBadTransition", err)
	}
}

func TestCommentsAndEvents(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Notiz", OwnerID: martin, AssigneeID: &pe})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddComment(ctx, task.ID, martin, "  "); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty comment err=%v, want ErrInvalid", err)
	}
	if err := s.AddComment(ctx, task.ID, martin, "erster Kommentar"); err != nil {
		t.Fatal(err)
	}
	events, err := s.Events(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Kind != "created" || events[1].Kind != "comment" {
		t.Fatalf("events = %+v, want created then comment", events)
	}
	if events[1].Reason != "erster Kommentar" {
		t.Fatalf("comment body = %q", events[1].Reason)
	}
}

func TestListProjectsHidesArchived(t *testing.T) {
	s, _, _, project := newStore(t)
	ctx := context.Background()
	if err := s.SetProjectArchived(ctx, project, true); err != nil {
		t.Fatal(err)
	}
	visible, err := s.ListProjects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 0 {
		t.Fatalf("visible projects = %+v, want none", visible)
	}
	all, err := s.ListProjects(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || !all[0].Archived {
		t.Fatalf("all projects = %+v, want the archived one", all)
	}
}
