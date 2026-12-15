package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func exportFixture(t *testing.T) (*Store, Dump) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "source.db")
	s, err := Open(src)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ctx := context.Background()

	martin, err := s.CreateUser(ctx, "Martin", "martin@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	hash, err := HashPassword("altes-passwort-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserPassword(ctx, martin, hash); err != nil {
		t.Fatal(err)
	}
	if err := s.SetUserAdmin(ctx, martin, true); err != nil {
		t.Fatal(err)
	}
	pe, err := s.CreateUser(ctx, "Pe", "pe@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.IssueAPIToken(ctx, martin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSession(ctx, martin, 24*time.Hour); err != nil {
		t.Fatal(err)
	}

	archived, err := s.CreateProject(ctx, "Alt", "abgeschlossen")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetProjectArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}
	project, err := s.CreateProject(ctx, "Haushalt", "Alltag")
	if err != nil {
		t.Fatal(err)
	}
	parent, err := s.CreateTask(ctx, Task{
		ProjectID: project.ID, Title: "Umzug", Description: "Alles", Priority: PriorityHigh,
		OwnerID: martin, AssigneeIDs: []int64{martin, pe}, DueDate: "2026-12-20",
		RemindAt: "2026-12-18", NotifyEmail: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, parent.ID, pe); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(ctx, parent.ID, pe); err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateTask(ctx, Task{
		ProjectID: project.ID, ParentID: &parent.ID, Title: "Kisten", OwnerID: martin,
		AssigneeIDs: []int64{pe},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddComment(ctx, child.ID, martin, "siehe Liste"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Discard(ctx, child.ID, martin, "erledigt sich anders"); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkNotified(ctx, parent.ID, "overdue"); err != nil {
		t.Fatal(err)
	}

	dump, err := s.ExportDump(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return s, dump
}

func TestDumpRoundTrip(t *testing.T) {
	src, dump := exportFixture(t)
	raw, err := json.Marshal(dump)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Dump
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}

	target, err := Open(filepath.Join(t.TempDir(), "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { target.Close() })
	ctx := context.Background()
	if err := target.ImportDump(ctx, decoded); err != nil {
		t.Fatalf("ImportDump: %v", err)
	}
	got, err := target.ExportDump(ctx)
	if err != nil {
		t.Fatal(err)
	}

	got.ExportedAt = dump.ExportedAt
	if !reflect.DeepEqual(got, dump) {
		t.Fatalf("round trip changed data\n got: %+v\nwant: %+v", got, dump)
	}
	if len(got.Users) != 2 || len(got.Projects) != 2 || len(got.Tasks) != 2 ||
		len(got.TaskAssignees) != 3 || len(got.Approvals) != 1 ||
		len(got.Sessions) != 1 || len(got.Events) == 0 || len(got.TaskNotifications) != 1 {
		t.Fatalf("dump is incomplete: %+v", got.Counts())
	}

	// The restored database behaves like the source: login, token, task and
	// history still work.
	if _, err := target.Authenticate(ctx, "martin@example.org", "altes-passwort-1"); err != nil {
		t.Fatalf("restored login: %v", err)
	}
	if _, err := target.GetTask(ctx, 2); err != nil {
		t.Fatalf("restored task: %v", err)
	}
	if _, err := src.ExportDump(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestDumpImportIsAtomicOnInvalidInput(t *testing.T) {
	target, err := Open(filepath.Join(t.TempDir(), "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { target.Close() })
	ctx := context.Background()
	userID, err := target.CreateUser(ctx, "Alt", "alt@example.org", "")
	if err != nil {
		t.Fatal(err)
	}
	project, err := target.CreateProject(ctx, "Bleibt", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.CreateTask(ctx, Task{
		ProjectID: project.ID, Title: "Bestehend", OwnerID: userID, AssigneeIDs: []int64{userID},
	}); err != nil {
		t.Fatal(err)
	}
	before, err := target.ExportDump(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, valid := exportFixture(t)
	bad := valid
	bad.Tasks = append([]DumpTask(nil), valid.Tasks...)
	bad.Tasks[0].OwnerID = 999
	bad.ExportedAt = valid.ExportedAt

	if err := target.ImportDump(ctx, bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid import err = %v, want ErrInvalid", err)
	}
	after, err := target.ExportDump(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before.ExportedAt, after.ExportedAt = "", ""
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("invalid import changed the target database")
	}
}

func TestDumpValidationRejectsBrokenReferencesAndStates(t *testing.T) {
	_, valid := exportFixture(t)
	cases := []struct {
		name   string
		mutate func(*Dump)
	}{
		{"format version", func(d *Dump) { d.FormatVersion = 2 }},
		{"duplicate user", func(d *Dump) { d.Users = append(d.Users, d.Users[0]) }},
		{"session unknown user", func(d *Dump) { d.Sessions[0].UserID = 999 }},
		{"project empty title", func(d *Dump) { d.Projects[0].Title = "  " }},
		{"task unknown project", func(d *Dump) { d.Tasks[0].ProjectID = 999 }},
		{"task unknown owner", func(d *Dump) { d.Tasks[0].OwnerID = 999 }},
		{"task bad priority", func(d *Dump) { d.Tasks[0].Priority = 9 }},
		{"task bad due date", func(d *Dump) { d.Tasks[0].DueDate = "morgen" }},
		{"task unknown parent", func(d *Dump) {
			p := int64(999)
			d.Tasks[0].ParentID = &p
		}},
		{"parent cycle", func(d *Dump) {
			first, second := int64(1), int64(2)
			d.Tasks[0].ParentID = &second
			d.Tasks[1].ParentID = &first
		}},
		{"state mismatch", func(d *Dump) { d.Tasks[0].State = "accepted" }},
		{"assignee unknown task", func(d *Dump) { d.TaskAssignees[0].TaskID = 999 }},
		{"assignee unknown user", func(d *Dump) { d.TaskAssignees[0].UserID = 999 }},
		{"approval duplicate", func(d *Dump) { d.Approvals = append(d.Approvals, d.Approvals[0]) }},
		{"event unknown actor", func(d *Dump) { d.Events[0].ActorID = 999 }},
		{"event bad timestamp", func(d *Dump) { d.Events[0].CreatedAt = "gestern" }},
		{"notification unknown task", func(d *Dump) { d.TaskNotifications[0].TaskID = 999 }},
		{"notification bad trigger", func(d *Dump) { d.TaskNotifications[0].Trigger = "daily" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := valid
			d.Users = append([]DumpUser(nil), valid.Users...)
			d.Sessions = append([]DumpSession(nil), valid.Sessions...)
			d.Projects = append([]DumpProject(nil), valid.Projects...)
			d.Tasks = append([]DumpTask(nil), valid.Tasks...)
			d.TaskAssignees = append([]DumpTaskAssignee(nil), valid.TaskAssignees...)
			d.Approvals = append([]DumpApproval(nil), valid.Approvals...)
			d.Events = append([]DumpEvent(nil), valid.Events...)
			d.TaskNotifications = append([]DumpTaskNotification(nil), valid.TaskNotifications...)
			tc.mutate(&d)
			if err := validateDump(d); !errors.Is(err, ErrInvalid) {
				t.Fatalf("validateDump err = %v, want ErrInvalid", err)
			}
		})
	}
}
