package notify

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gurucoyote/kronach/internal/tracker"
)

type sentMail struct {
	to      []string
	subject string
	body    string
}

type fakeSender struct {
	mu     sync.Mutex
	sent   []sentMail
	failOn string
}

func (f *fakeSender) Send(to []string, subject, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failOn != "" && strings.Contains(subject, f.failOn) {
		return fmt.Errorf("smtp down")
	}
	f.sent = append(f.sent, sentMail{to: append([]string(nil), to...), subject: subject, body: body})
	return nil
}

func newTestStore(t *testing.T) (*tracker.Store, int64, int64, int64) {
	t.Helper()
	s, err := tracker.Open(filepath.Join(t.TempDir(), "notify.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()
	martin, err := s.CreateUser(ctx, "Martin", "martin@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	pe, err := s.CreateUser(ctx, "Pe", "pe@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.CreateProject(ctx, "Haushalt", "")
	if err != nil {
		t.Fatal(err)
	}
	return s, martin, pe, p.ID
}

func TestRunnerSendsOncePerTrigger(t *testing.T) {
	s, martin, pe, project := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)

	overdue, err := s.CreateTask(ctx, tracker.Task{
		ProjectID: project, Title: "Miete", OwnerID: martin, AssigneeIDs: []int64{pe},
		DueDate: "2026-12-10", NotifyEmail: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, tracker.Task{
		ProjectID: project, Title: "Ohne Mail", OwnerID: martin, AssigneeIDs: []int64{pe},
		DueDate: "2026-12-10",
	}); err != nil {
		t.Fatal(err)
	}
	reminded, err := s.CreateTask(ctx, tracker.Task{
		ProjectID: project, Title: "Termin", OwnerID: martin, AssigneeIDs: []int64{martin, pe},
		RemindAt: "2026-12-15", NotifyEmail: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{}
	runner := Runner{Store: s, Sender: sender, Now: func() time.Time { return now }}
	count, err := runner.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 || len(sender.sent) != 2 {
		t.Fatalf("sent %d, mails %d, want 2", count, len(sender.sent))
	}
	if sender.sent[0].subject == "" || !strings.Contains(sender.sent[0].subject, "Miete") {
		t.Fatalf("overdue subject = %q", sender.sent[0].subject)
	}
	if len(sender.sent[0].to) != 1 || sender.sent[0].to[0] != "pe@example.org" {
		t.Fatalf("overdue recipients = %v", sender.sent[0].to)
	}
	if !strings.Contains(sender.sent[0].body, "Miete") || !strings.Contains(sender.sent[0].body, "2026-12-10") {
		t.Fatalf("overdue body = %q", sender.sent[0].body)
	}
	if !strings.Contains(sender.sent[1].subject, "Termin") {
		t.Fatalf("reminder subject = %q", sender.sent[1].subject)
	}
	if len(sender.sent[1].to) != 2 {
		t.Fatalf("reminder recipients = %v", sender.sent[1].to)
	}

	// Second run on the same day sends nothing new.
	again, err := runner.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if again != 0 || len(sender.sent) != 2 {
		t.Fatalf("second run sent %d (total %d), want 0", again, len(sender.sent))
	}

	// A new task later can still notify.
	if _, err := s.CreateTask(ctx, tracker.Task{
		ProjectID: project, Title: "Später", OwnerID: martin, AssigneeIDs: []int64{pe},
		DueDate: "2026-12-01", NotifyEmail: true,
	}); err != nil {
		t.Fatal(err)
	}
	third, err := runner.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if third != 1 {
		t.Fatalf("third run sent %d, want 1", third)
	}
	_ = overdue
	_ = reminded
}

func TestRunnerRetriesFailedMail(t *testing.T) {
	s, martin, pe, project := newTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)
	if _, err := s.CreateTask(ctx, tracker.Task{
		ProjectID: project, Title: "Kaputt", OwnerID: martin, AssigneeIDs: []int64{pe},
		DueDate: "2026-12-10", NotifyEmail: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateTask(ctx, tracker.Task{
		ProjectID: project, Title: "Gut", OwnerID: martin, AssigneeIDs: []int64{pe},
		DueDate: "2026-12-11", NotifyEmail: true,
	}); err != nil {
		t.Fatal(err)
	}

	sender := &fakeSender{failOn: "Kaputt"}
	runner := Runner{Store: s, Sender: sender, Now: func() time.Time { return now }}
	count, err := runner.Run(ctx)
	if err == nil {
		t.Fatal("expected an error for the failed mail")
	}
	if count != 1 {
		t.Fatalf("sent %d, want 1", count)
	}
	if len(sender.sent) != 1 || !strings.Contains(sender.sent[0].subject, "Gut") {
		t.Fatalf("sent mails = %v", sender.sent)
	}

	// Retry succeeds for the failed one and does not resend the good one.
	sender.failOn = ""
	count, err = runner.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("retry sent %d, want 1", count)
	}
	if len(sender.sent) != 2 || !strings.Contains(sender.sent[1].subject, "Kaputt") {
		t.Fatalf("retry mails = %v", sender.sent)
	}
}
