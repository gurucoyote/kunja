package tracker

import (
	"context"
	"testing"
)

func TestPendingEmailNotifications(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	today := "2026-12-15"

	create := func(title string, notify bool, due, remind string, assignees []int64) Task {
		t.Helper()
		task, err := s.CreateTask(ctx, Task{
			ProjectID: project, Title: title, OwnerID: martin, AssigneeIDs: assignees,
			DueDate: due, RemindAt: remind, NotifyEmail: notify,
		})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}

	overdue := create("überfällig", true, "2026-12-10", "", []int64{pe})
	create("ohne opt-in", false, "2026-12-10", "", []int64{pe})
	reminded := create("erinnert", true, "", "2026-12-15", []int64{martin, pe})
	both := create("beides", true, "2026-12-01", "2026-12-14", []int64{pe})
	create("ohne assignees", true, "2026-12-10", "", nil)
	accepted := create("abgenommen", true, "2026-12-10", "", []int64{pe})
	if _, err := s.Finish(ctx, accepted.ID, pe); err != nil {
		t.Fatal(err)
	}

	pending, err := s.PendingNotifications(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	type key struct {
		id      int64
		trigger string
	}
	got := map[key][]string{}
	for _, n := range pending {
		var emails []string
		for _, u := range n.Recipients {
			emails = append(emails, u.Email)
		}
		got[key{n.Task.ID, n.Trigger}] = emails
	}
	want := map[key][]string{
		{overdue.ID, "overdue"}:   {"pe@example.org"},
		{reminded.ID, "reminder"}: {"martin@example.org", "pe@example.org"},
		{both.ID, "overdue"}:      {"pe@example.org"},
		{both.ID, "reminder"}:     {"pe@example.org"},
	}
	if len(got) != len(want) {
		t.Fatalf("pending = %v, want %d entries", got, len(want))
	}
	for k, emails := range want {
		if len(got[k]) != len(emails) {
			t.Fatalf("trigger %v recipients = %v, want %v", k, got[k], emails)
		}
		for i, e := range emails {
			if got[k][i] != e {
				t.Fatalf("trigger %v recipients = %v, want %v", k, got[k], emails)
			}
		}
	}

	if err := s.MarkNotified(ctx, overdue.ID, "overdue"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkNotified(ctx, overdue.ID, "overdue"); err != nil {
		t.Fatalf("second mark: %v", err)
	}
	if err := s.MarkNotified(ctx, reminded.ID, "reminder"); err != nil {
		t.Fatal(err)
	}
	after, err := s.PendingNotifications(ctx, today)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range after {
		if n.Task.ID == overdue.ID || (n.Task.ID == reminded.ID && n.Trigger == "reminder") {
			t.Fatalf("already notified task returned: %+v", n)
		}
	}
	if len(after) != 2 {
		t.Fatalf("after marking there are %d pending, want 2", len(after))
	}
}

func TestNotifyEmailDefaultsFalseAndPersists(t *testing.T) {
	s, martin, pe, project := newStore(t)
	ctx := context.Background()
	task, err := s.CreateTask(ctx, Task{
		ProjectID: project, Title: "ohne Flag", OwnerID: martin, AssigneeIDs: []int64{pe},
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.NotifyEmail {
		t.Fatal("notify_email should default to false")
	}
	flag := true
	updated, err := s.UpdateTask(ctx, task.ID, TaskPatch{NotifyEmail: &flag}, martin)
	if err != nil {
		t.Fatal(err)
	}
	if !updated.NotifyEmail {
		t.Fatal("notify_email did not persist")
	}
}
