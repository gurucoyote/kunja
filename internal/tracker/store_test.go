package tracker

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func newStore(t *testing.T) (*Store, int64, int64, int64) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	ctx := context.Background()
	martin, err := s.CreateUser(ctx, "Martin", "martin@example.org", "")
	if err != nil {
		t.Fatalf("CreateUser martin: %v", err)
	}
	pe, err := s.CreateUser(ctx, "Pe", "pe@example.org", "")
	if err != nil {
		t.Fatalf("CreateUser pe: %v", err)
	}
	p, err := s.CreateProject(ctx, "Haushalt", "")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	return s, martin, pe, p.ID
}

//go:fix inline
func TestCreateAndStart(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()

	task, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "Müll rausbringen",
		OwnerID: martin, AssigneeIDs: []int64{pe}, DueDate: "2026-12-15",
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if task.State != StateNew || task.Priority != PriorityNormal {
		t.Fatalf("new task state=%s priority=%d", task.State, task.Priority)
	}

	started, err := s.Start(ctx, task.ID, pe)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if started.State != StateInProgress || started.StartedAt == "" {
		t.Fatalf("after start state=%s started=%q", started.State, started.StartedAt)
	}

	// start is idempotent
	again, err := s.Start(ctx, task.ID, pe)
	if err != nil || again.State != StateInProgress {
		t.Fatalf("second Start: %v state=%s", err, again.State)
	}
}

func TestFinishNeedsBothApprovals(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()

	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Wasserfilter", OwnerID: martin, AssigneeIDs: []int64{martin, pe}})
	if err != nil {
		t.Fatal(err)
	}

	first, err := s.Finish(ctx, task.ID, martin)
	if err != nil {
		t.Fatalf("Finish martin: %v", err)
	}
	if first.State != StateDone {
		t.Fatalf("after one approval state=%s, want done", first.State)
	}

	second, err := s.Finish(ctx, task.ID, pe)
	if err != nil {
		t.Fatalf("Finish pe: %v", err)
	}
	if second.State != StateAccepted {
		t.Fatalf("after both approvals state=%s, want accepted", second.State)
	}

	events, err := s.Events(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	var accepted bool
	for _, e := range events {
		if e.Kind == "accepted" {
			accepted = true
		}
	}
	if !accepted {
		t.Fatal("no accepted event recorded")
	}
}

func TestFinishTwiceBySameUser(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()

	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Regal", OwnerID: martin, AssigneeIDs: []int64{martin, pe}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, pe); err != nil {
		t.Fatal(err)
	}
	again, err := s.Finish(ctx, task.ID, pe)
	if err != nil {
		t.Fatalf("second finish by same user: %v", err)
	}
	if again.State != StateDone || len(again.Approvals) != 1 {
		t.Fatalf("state=%s approvals=%d", again.State, len(again.Approvals))
	}
}

func TestFinishWithoutAssignee(t *testing.T) {
	s, martin, _, project := newStore(t)
	ctx := context.Background()

	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Allein", OwnerID: martin})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); !errors.Is(err, ErrNoAssignee) {
		t.Fatalf("Finish without assignee err=%v, want ErrNoAssignee", err)
	}
}

func TestFinishByStranger(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	stranger, err := s.CreateUser(ctx, "Fremd", "fremd@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Fremd", OwnerID: martin, AssigneeIDs: []int64{pe}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, stranger); !errors.Is(err, ErrNotApprover) {
		t.Fatalf("Finish by stranger err=%v, want ErrNotApprover", err)
	}
}

func TestRejectClearsApprovals(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Steuer", OwnerID: martin, AssigneeIDs: []int64{pe}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, pe); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reject(ctx, task.ID, martin, ""); !errors.Is(err, ErrReasonRequired) {
		t.Fatalf("reject without reason err=%v", err)
	}
	after, err := s.Reject(ctx, task.ID, martin, "Beleg fehlt")
	if err != nil {
		t.Fatalf("Reject: %v", err)
	}
	if after.State != StateInProgress || len(after.Approvals) != 0 {
		t.Fatalf("after reject state=%s approvals=%d", after.State, len(after.Approvals))
	}
}

func TestReopenFromAccepted(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Keller", OwnerID: martin, AssigneeIDs: []int64{martin, pe}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, pe); err != nil {
		t.Fatal(err)
	}
	after, err := s.Reopen(ctx, task.ID, martin)
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if after.State != StateInProgress || len(after.Approvals) != 0 {
		t.Fatalf("after reopen state=%s approvals=%d", after.State, len(after.Approvals))
	}
}

func TestDiscard(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Alt", OwnerID: martin, AssigneeIDs: []int64{pe}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Discard(ctx, task.ID, martin, ""); !errors.Is(err, ErrReasonRequired) {
		t.Fatalf("discard without reason err=%v", err)
	}
	d, err := s.Discard(ctx, task.ID, martin, "nicht mehr nötig")
	if err != nil {
		t.Fatalf("Discard: %v", err)
	}
	if d.State != StateDiscarded {
		t.Fatalf("state=%s", d.State)
	}
	if _, err := s.Finish(ctx, task.ID, martin); !errors.Is(err, ErrBadTransition) {
		t.Fatalf("finish on discarded err=%v", err)
	}
	if _, err := s.Start(ctx, task.ID, martin); !errors.Is(err, ErrBadTransition) {
		t.Fatalf("start on discarded err=%v", err)
	}
}

func TestEditAcceptedReturnsToWork(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Dach", OwnerID: martin, AssigneeIDs: []int64{martin, pe}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, pe); err != nil {
		t.Fatal(err)
	}
	edited, err := s.UpdateTask(ctx, task.ID, TaskPatch{DueDate: new("2027-01-10")}, martin)
	if err != nil {
		t.Fatalf("UpdateTask: %v", err)
	}
	if edited.State != StateInProgress || len(edited.Approvals) != 0 {
		t.Fatalf("after edit state=%s approvals=%d", edited.State, len(edited.Approvals))
	}
	if edited.DueDate != "2027-01-10" {
		t.Fatalf("due=%q", edited.DueDate)
	}
}

func TestUpdateWithoutChangeKeepsApprovals(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Same", OwnerID: martin, AssigneeIDs: []int64{martin, pe}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, task.ID, martin); err != nil {
		t.Fatal(err)
	}
	same, err := s.UpdateTask(ctx, task.ID, TaskPatch{Title: new("Same")}, martin)
	if err != nil {
		t.Fatal(err)
	}
	if same.State != StateDone || len(same.Approvals) != 1 {
		t.Fatalf("state=%s approvals=%d", same.State, len(same.Approvals))
	}
}

func TestParentBlocksAcceptance(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	parent, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Umzug", OwnerID: martin, AssigneeIDs: []int64{martin, pe}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "Kisten", OwnerID: martin, AssigneeIDs: []int64{martin, pe}, ParentID: &parent.ID})
	if err != nil {
		t.Fatalf("CreateTask child: %v", err)
	}

	if _, err := s.Finish(ctx, parent.ID, martin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, parent.ID, pe); !errors.Is(err, ErrOpenSubtasks) {
		t.Fatalf("parent with open child err=%v, want ErrOpenSubtasks", err)
	}

	if _, err := s.Finish(ctx, child.ID, martin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, child.ID, pe); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, parent.ID, pe); err != nil {
		t.Fatalf("parent after child accepted: %v", err)
	}
}

func TestListOrdering(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()

	create := func(title, due, remind string, prio int) {
		t.Helper()
		if _, err := s.CreateTask(ctx, Task{
			ProjectID: project, Title: title, OwnerID: martin, AssigneeIDs: []int64{pe},
			DueDate: due, RemindAt: remind, Priority: prio,
		}); err != nil {
			t.Fatal(err)
		}
	}
	create("overdue", "2026-12-01", "", PriorityLow)
	create("reminded", "", "2026-12-14", PriorityLow)
	create("high dated", "2026-12-20", "", PriorityHigh)
	create("high undated", "", "", PriorityHigh)
	create("normal dated", "2026-12-16", "", PriorityNormal)

	list, err := s.ListTasks(ctx, Filter{View: "open", Today: "2026-12-14"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"overdue", "reminded", "high dated", "high undated", "normal dated"}
	if len(list) != len(want) {
		t.Fatalf("got %d tasks, want %d", len(list), len(want))
	}
	for i, title := range want {
		if list[i].Title != title {
			t.Fatalf("position %d = %q, want %q", i, list[i].Title, title)
		}
	}
}

func TestPriorityValidation(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	if _, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "x", OwnerID: martin, AssigneeIDs: []int64{pe}, Priority: 5}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("priority 5 err=%v, want ErrInvalid", err)
	}
}

func TestCyclicParentRejected(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	a, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "A", OwnerID: martin, AssigneeIDs: []int64{pe}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateTask(ctx, Task{ProjectID: project, Title: "B", OwnerID: martin, AssigneeIDs: []int64{pe}, ParentID: &a.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateTask(ctx, a.ID, TaskPatch{ParentID: &b.ID}, martin); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cycle err=%v, want ErrInvalid", err)
	}
}
