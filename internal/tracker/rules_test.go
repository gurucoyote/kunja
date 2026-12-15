package tracker

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRequiredApprovers(t *testing.T) {
	tests := []struct {
		name      string
		assignees []int64
		want      []int64
	}{
		{"two assignees", []int64{1, 2}, []int64{1, 2}},
		{"same person counted once", []int64{1, 1}, []int64{1}},
		{"duplicates and order normalized", []int64{2, 1, 2}, []int64{1, 2}},
		{"no assignee is empty", nil, []int64{}},
		{"zero is ignored", []int64{0, 2}, []int64{2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RequiredApprovers(tc.assignees)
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
	task := Task{OwnerID: 1, AssigneeIDs: []int64{1, 2}}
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
		ProjectID: project, Title: "meins", OwnerID: martin, AssigneeIDs: []int64{pe},
		DueDate: "2026-12-10",
	})
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "fremd", OwnerID: stranger, AssigneeIDs: []int64{stranger},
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
	parent, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "P", OwnerID: martin, AssigneeIDs: []int64{pe}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "C", OwnerID: martin, AssigneeIDs: []int64{pe}, ParentID: &parent.ID,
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
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Alt", OwnerID: martin, AssigneeIDs: []int64{pe}})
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
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Fertig", OwnerID: martin, AssigneeIDs: []int64{martin, pe}})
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
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Notiz", OwnerID: martin, AssigneeIDs: []int64{pe}})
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

func TestSingleAssigneeClosesAlone(t *testing.T) {
	s, martin, _, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "Eigene Todo", OwnerID: martin, AssigneeIDs: []int64{martin},
	})
	if err != nil {
		t.Fatal(err)
	}
	after, err := s.Finish(ctx, task.ID, martin)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != StateAccepted {
		t.Fatalf("single assignee finish = %s, want accepted", after.State)
	}
}

func TestOwnerIsNotApproverUnlessAssigned(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "Nur Pe", OwnerID: martin, AssigneeIDs: []int64{pe},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); !errors.Is(err, ErrNotApprover) {
		t.Fatalf("owner who is not assignee err=%v, want ErrNotApprover", err)
	}
	after, err := s.Finish(ctx, task.ID, pe)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != StateAccepted {
		t.Fatalf("after assignee finish = %s, want accepted", after.State)
	}
}

func TestAssigneeChangeKeepsRemainingApprovals(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	stranger, err := s.CreateUser(ctx, "Fremd", "fremd@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "Wechsel", OwnerID: martin, AssigneeIDs: []int64{martin, pe},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); err != nil {
		t.Fatal(err)
	}
	// Remove Pe before Pe approved: Martin's sign-off alone now accepts it.
	one, err := s.UpdateTask(ctx, task.ID, TaskPatch{AssigneeIDs: &[]int64{martin}}, martin)
	if err != nil {
		t.Fatal(err)
	}
	if one.State != StateAccepted {
		t.Fatalf("after removing unapproved assignee = %s, want accepted", one.State)
	}
	// Add a stranger: Martin's sign-off stays, stranger must still sign off.
	added, err := s.UpdateTask(ctx, task.ID, TaskPatch{AssigneeIDs: &[]int64{martin, stranger}}, martin)
	if err != nil {
		t.Fatal(err)
	}
	if added.State != StateDone {
		t.Fatalf("after adding assignee = %s, want done", added.State)
	}
	if got := CountedApprovers(added, added.Approvals); len(got) != 1 || got[0] != martin {
		t.Fatalf("counted approvals = %v, want [%d]", got, martin)
	}
	final, err := s.Finish(ctx, task.ID, stranger)
	if err != nil {
		t.Fatal(err)
	}
	if final.State != StateAccepted {
		t.Fatalf("after new assignee finishes = %s, want accepted", final.State)
	}
}

func TestOwnerChangeDoesNotWithdrawApprovals(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "Owner", OwnerID: martin, AssigneeIDs: []int64{martin, pe},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, pe); err != nil {
		t.Fatal(err)
	}
	edited, err := s.UpdateTask(ctx, task.ID, TaskPatch{OwnerID: &pe}, martin)
	if err != nil {
		t.Fatal(err)
	}
	if edited.State != StateAccepted || len(edited.Approvals) != 2 {
		t.Fatalf("after owner change state=%s approvals=%d, want accepted with 2", edited.State, len(edited.Approvals))
	}
}

func TestRecentView(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()

	create := func(title string, assignees []int64) Task {
		t.Helper()
		task, err := s.CreateTask(ctx, Task{
			ProjectID: project, Title: title, OwnerID: martin, AssigneeIDs: assignees,
		})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	// Two tasks waiting for Pe's sign-off, with controlled approval times.
	waitOld := create("wartet alt", []int64{martin, pe})
	if _, err := s.Finish(ctx, waitOld.ID, martin); err != nil {
		t.Fatal(err)
	}
	waitNew := create("wartet neu", []int64{martin, pe})
	if _, err := s.Finish(ctx, waitNew.ID, martin); err != nil {
		t.Fatal(err)
	}
	setApproval := func(taskID int64, stamp string) {
		t.Helper()
		if _, err := s.DB().Exec(`UPDATE approvals SET created_at = ? WHERE task_id = ?`, stamp, taskID); err != nil {
			t.Fatal(err)
		}
	}
	setApproval(waitOld.ID, "2026-12-14T10:00:00+01:00")
	setApproval(waitNew.ID, "2026-12-15T09:00:00+01:00")

	accepted := create("abgenommen neu", []int64{pe})
	if _, err := s.Finish(ctx, accepted.ID, pe); err != nil {
		t.Fatal(err)
	}
	setApproval(accepted.ID, "2026-12-13T12:00:00+01:00")

	discarded := create("verworfen neu", []int64{pe})
	if _, err := s.Discard(ctx, discarded.ID, martin, "nicht mehr nötig"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE tasks SET discarded_at = ? WHERE id = ?`,
		"2026-12-14T08:00:00+01:00", discarded.ID); err != nil {
		t.Fatal(err)
	}

	acceptedOld := create("abgenommen alt", []int64{pe})
	if _, err := s.Finish(ctx, acceptedOld.ID, pe); err != nil {
		t.Fatal(err)
	}
	setApproval(acceptedOld.ID, "2026-12-01T12:00:00+01:00")

	discardedOld := create("verworfen alt", []int64{pe})
	if _, err := s.Discard(ctx, discardedOld.ID, martin, "zu spät"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE tasks SET discarded_at = ? WHERE id = ?`,
		"2026-12-01T08:00:00+01:00", discardedOld.ID); err != nil {
		t.Fatal(err)
	}

	if _, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "offen", OwnerID: martin, AssigneeIDs: []int64{pe},
	}); err != nil {
		t.Fatal(err)
	}

	// A recent accepted task in another project for the project filter.
	other, err := s.CreateProject(ctx, "Garten", "")
	if err != nil {
		t.Fatal(err)
	}
	otherTask, err := s.CreateTask(ctx, Task{
		ProjectID: other.ID, Title: "anderes Projekt", OwnerID: martin, AssigneeIDs: []int64{martin},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, otherTask.ID, martin); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	list, err := s.ListTasks(ctx, Filter{View: "recent", Now: now})
	if err != nil {
		t.Fatalf("recent view: %v", err)
	}
	want := []string{"wartet neu", "wartet alt", "anderes Projekt", "verworfen neu", "abgenommen neu"}
	if len(list) != len(want) {
		got := make([]string, len(list))
		for i, task := range list {
			got[i] = task.Title
		}
		t.Fatalf("recent = %v, want %v", got, want)
	}
	for i, title := range want {
		if list[i].Title != title {
			t.Fatalf("position %d = %q, want %q", i, list[i].Title, title)
		}
	}

	filtered, err := s.ListTasks(ctx, Filter{View: "recent", ProjectID: &other.ID, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered) != 1 || filtered[0].Title != "anderes Projekt" {
		t.Fatalf("recent project filter = %v", filtered)
	}
}
