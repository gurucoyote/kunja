package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrackerClientExportImport(t *testing.T) {
	var gotMethod, gotPath, gotAuth, gotContentType string
	var gotBody []byte
	dump := `{"format_version":1,"exported_at":"2026-12-15T10:00:00Z","users":[],"sessions":[],"projects":[],"tasks":[],"task_assignees":[],"approvals":[],"events":[],"task_notifications":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		gotBody, _ = io.ReadAll(r.Body)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/export":
			_, _ = w.Write([]byte(dump))
		case r.Method == http.MethodPost && r.URL.Path == "/api/import":
			_, _ = w.Write([]byte(`{"status":"imported","counts":{"users":2,"projects":1,"tasks":3,"events":4}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newTrackerClient(srv.URL, "tok")
	ctx := context.Background()
	raw, err := c.exportDump(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != dump || gotMethod != http.MethodGet || gotPath != "/api/export" || gotAuth != "Bearer tok" {
		t.Fatalf("export got method=%s path=%s auth=%q body=%s", gotMethod, gotPath, gotAuth, raw)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}

	res, err := c.importDump(ctx, []byte(dump))
	if err != nil {
		t.Fatal(err)
	}
	if res.Counts.Users != 2 || res.Counts.Tasks != 3 || res.Counts.Events != 4 || res.Status != "imported" {
		t.Fatalf("import result = %+v", res)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/import" || gotAuth != "Bearer tok" ||
		gotContentType != "application/json" || !bytes.Equal(gotBody, []byte(dump)) {
		t.Fatalf("import got method=%s path=%s auth=%q ct=%q body=%s", gotMethod, gotPath, gotAuth, gotContentType, gotBody)
	}
}

func TestTrackerClientImportErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid input: export: unsupported format_version 2"}`))
	}))
	defer srv.Close()
	c := newTrackerClient(srv.URL, "tok")
	if _, err := c.importDump(context.Background(), []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "unsupported format_version") {
		t.Fatalf("err = %v", err)
	}
}
