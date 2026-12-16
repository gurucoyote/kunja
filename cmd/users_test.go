package cmd

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTrackerClientUserAdmin(t *testing.T) {
	type request struct {
		method string
		path   string
		body   map[string]any
	}
	var requests []request
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("auth header = %q", got)
		}
		var body map[string]any
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
			}
		}
		requests = append(requests, request{method: r.Method, path: r.URL.Path, body: body})
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/users":
			if body["name"] == "Neue Admin" {
				if body["email"] != "neu@example.org" || body["password"] != "erst-passwort-1" || body["is_admin"] != true {
					t.Errorf("admin create body = %#v", body)
				}
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":7,"name":"Neue Admin","email":"neu@example.org","is_admin":true}`))
				return
			}
			if body["email"] != "pe-cli@example.org" || body["password"] != "pe-passwort-1" || body["is_admin"] != false {
				t.Errorf("regular create body = %#v", body)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":8,"name":"Pe CLI","email":"pe-cli@example.org","is_admin":false}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/users/7/password":
			if body["password"] != "neues-passwort-1" {
				t.Errorf("password body = %#v", body)
			}
			_, _ = w.Write([]byte(`{"status":"password changed"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newTrackerClient(srv.URL, "tok")
	ctx := t.Context()

	admin, err := c.createUser(ctx, "Neue Admin", "neu@example.org", "erst-passwort-1", true)
	if err != nil || admin.ID != 7 || admin.Name != "Neue Admin" || !admin.IsAdmin {
		t.Fatalf("create admin user = %+v, %v", admin, err)
	}
	regular, err := c.createUser(ctx, "Pe CLI", "pe-cli@example.org", "pe-passwort-1", false)
	if err != nil || regular.ID != 8 || regular.IsAdmin {
		t.Fatalf("create regular user = %+v, %v", regular, err)
	}
	if err := c.setUserPassword(ctx, 7, "neues-passwort-1"); err != nil {
		t.Fatalf("set user password: %v", err)
	}

	want := []request{
		{method: http.MethodPost, path: "/api/users"},
		{method: http.MethodPost, path: "/api/users"},
		{method: http.MethodPost, path: "/api/users/7/password"},
	}
	if len(requests) != len(want) {
		t.Fatalf("requests = %#v, want %d calls", requests, len(want))
	}
	for i, w := range want {
		if requests[i].method != w.method || requests[i].path != w.path {
			t.Errorf("request %d = %s %s, want %s %s", i, requests[i].method, requests[i].path, w.method, w.path)
		}
	}
}

func TestTrackerClientUpdateUser(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch || r.URL.Path != "/api/users/8" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("auth header = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		bodies = append(bodies, body)
		if len(bodies) == 1 {
			_, _ = w.Write([]byte(`{"id":8,"name":"Pe Neu","email":"pe-neu@example.org","is_admin":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"id":8,"name":"Pe Neu","email":"pe-neu@example.org","is_admin":false}`))
	}))
	defer srv.Close()

	c := newTrackerClient(srv.URL, "tok")
	ctx := t.Context()
	name := "Pe Neu"
	admin := true
	user, err := c.updateUser(ctx, 8, &name, nil, &admin)
	if err != nil || user.ID != 8 || user.Name != "Pe Neu" || !user.IsAdmin {
		t.Fatalf("update name/admin = %+v, %v", user, err)
	}
	email := "pe-neu@example.org"
	admin = false
	if _, err := c.updateUser(ctx, 8, nil, &email, &admin); err != nil {
		t.Fatalf("update email/admin: %v", err)
	}
	if len(bodies) != 2 {
		t.Fatalf("PATCH requests = %d, want 2", len(bodies))
	}
	if bodies[0]["name"] != "Pe Neu" || bodies[0]["is_admin"] != true {
		t.Errorf("first payload = %#v", bodies[0])
	}
	if _, ok := bodies[0]["email"]; ok {
		t.Errorf("first payload unexpectedly contains email: %#v", bodies[0])
	}
	if bodies[1]["email"] != "pe-neu@example.org" || bodies[1]["is_admin"] != false {
		t.Errorf("second payload = %#v", bodies[1])
	}
	if _, ok := bodies[1]["name"]; ok {
		t.Errorf("second payload unexpectedly contains name: %#v", bodies[1])
	}
}

func TestCommandPassword(t *testing.T) {
	got, err := commandPassword("direkt-passwort", "", func() ([]byte, error) {
		t.Fatal("reader called when a password argument was given")
		return nil, nil
	})
	if err != nil || got != "direkt-passwort" {
		t.Fatalf("argument password = %q, %v", got, err)
	}

	got, err = commandPassword("", "", func() ([]byte, error) {
		return []byte("terminal-passwort"), nil
	})
	if err != nil || got != "terminal-passwort" {
		t.Fatalf("prompted password = %q, %v", got, err)
	}

	if _, err := commandPassword("", "", func() ([]byte, error) {
		return nil, errors.New("not a terminal")
	}); err == nil || !strings.Contains(err.Error(), "not a terminal") {
		t.Fatalf("reader error = %v", err)
	}

	if _, err := commandPassword("", "", func() ([]byte, error) {
		return []byte{}, nil
	}); err == nil || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("empty password error = %v", err)
	}
}
