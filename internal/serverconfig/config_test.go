package serverconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveDefaults(t *testing.T) {
	cfg := Resolve(Config{}, func(string) string { return "" })
	if cfg.Listen != ":8080" || cfg.Database != "kronach.db" || cfg.Title != "Aufgaben" {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.SMTP.Port != 587 || cfg.SecureCookies {
		t.Fatalf("default protocol flags = %+v", cfg)
	}
	if cfg.CalDAV.Configured() {
		t.Fatalf("default caldav should not be configured")
	}
}

func TestLoadFileAndResolveInstance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `
# client keys may share this file and must be ignored by the server
baseUrl: http://127.0.0.1:8080
token: secret-client-token
listen: 127.0.0.1:9090
database: /var/lib/kh/kh.db
title: "GC & Bird Aufgaben"
secure_cookies: true
smtp:
  host: smtp.example.org
  port: 2525
  username: mailer
  password: mail-secret
  from: tasks@example.org
caldav:
  base_url: https://caldav.example.org/
  username: cal-user
  password: cal-secret
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	file, found, err := LoadFile(path)
	if err != nil || !found {
		t.Fatalf("LoadFile found=%v err=%v", found, err)
	}
	cfg := Resolve(file, func(string) string { return "" })
	if cfg.Listen != "127.0.0.1:9090" || cfg.Database != "/var/lib/kh/kh.db" || cfg.Title != "GC & Bird Aufgaben" || !cfg.SecureCookies {
		t.Fatalf("server config = %+v", cfg)
	}
	if cfg.SMTP.Host != "smtp.example.org" || cfg.SMTP.Port != 2525 || cfg.SMTP.Username != "mailer" || cfg.SMTP.Password != "mail-secret" || cfg.SMTP.From != "tasks@example.org" {
		t.Fatalf("smtp = %+v", cfg.SMTP)
	}
	if cfg.CalDAV.BaseURL != "https://caldav.example.org" || cfg.CalDAV.Username != "cal-user" || cfg.CalDAV.Password != "cal-secret" {
		t.Fatalf("caldav = %+v", cfg.CalDAV)
	}
	if !cfg.CalDAV.Configured() {
		t.Fatalf("caldav should be configured")
	}
}

func TestResolveEnvFallbackAndFilePrecedence(t *testing.T) {
	env := map[string]string{
		"SMTP_HOST":       "env-smtp.example.org",
		"SMTP_PORT":       "2465",
		"SMTP_USERNAME":   "env-user",
		"SMTP_PASSWORD":   "env-secret",
		"SMTP_FROM":       "env@example.org",
		"CALDAV_BASE_URL": "https://env-caldav.example.org/",
		"CALDAV_USERNAME": "env-cal",
		"CALDAV_PASSWORD": "env-cal-secret",
	}
	getenv := func(key string) string { return env[key] }

	cfg := Resolve(Config{}, getenv)
	if cfg.SMTP.Host != "env-smtp.example.org" || cfg.SMTP.Port != 2465 || cfg.SMTP.From != "env@example.org" {
		t.Fatalf("env smtp = %+v", cfg.SMTP)
	}
	if cfg.CalDAV.BaseURL != "https://env-caldav.example.org" || cfg.CalDAV.Username != "env-cal" || cfg.CalDAV.Password != "env-cal-secret" {
		t.Fatalf("env caldav = %+v", cfg.CalDAV)
	}

	// Values in the file win over legacy environment variables.
	cfg = Resolve(Config{
		Title: "Datei Titel",
		SMTP:  SMTPConfig{Host: "file-smtp.example.org", Port: 2587, From: "file@example.org"},
		CalDAV: CalDAVConfig{
			BaseURL: "https://file-caldav.example.org/", Username: "file-cal", Password: "file-secret",
		},
	}, getenv)
	if cfg.Title != "Datei Titel" || cfg.SMTP.Host != "file-smtp.example.org" || cfg.SMTP.Port != 2587 || cfg.SMTP.Username != "env-user" {
		t.Fatalf("file precedence smtp = %+v title=%q", cfg.SMTP, cfg.Title)
	}
	if cfg.CalDAV.BaseURL != "https://file-caldav.example.org" || cfg.CalDAV.Username != "file-cal" || cfg.CalDAV.Password != "file-secret" {
		t.Fatalf("file precedence caldav = %+v", cfg.CalDAV)
	}
}

func TestLoadFileMissingAndBroken(t *testing.T) {
	_, found, err := LoadFile(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil || found {
		t.Fatalf("missing file found=%v err=%v", found, err)
	}
	path := filepath.Join(t.TempDir(), "broken.yaml")
	if err := os.WriteFile(path, []byte("title: [unclosed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadFile(path); err == nil {
		t.Fatalf("broken yaml should fail")
	}
}

func TestDefaultPathUsesConfigDir(t *testing.T) {
	path := DefaultPath()
	if filepath.Base(path) != "config.yaml" || filepath.Base(filepath.Dir(path)) != "kronach" {
		t.Fatalf("DefaultPath = %q", path)
	}
}

func TestLoadFileBasePath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "base_path: \"/tasks/gc_und_bird/\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	file, found, err := LoadFile(path)
	if err != nil || !found {
		t.Fatalf("LoadFile found=%v err=%v", found, err)
	}
	if file.BasePath != "/tasks/gc_und_bird/" {
		t.Fatalf("file BasePath = %q", file.BasePath)
	}
	cfg := Resolve(file, func(string) string { return "" })
	if cfg.BasePath != "/tasks/gc_und_bird/" {
		t.Fatalf("resolved BasePath = %q", cfg.BasePath)
	}
	got, err := NormalizeBasePath(cfg.BasePath)
	if err != nil || got != "/tasks/gc_und_bird" {
		t.Fatalf("NormalizeBasePath = %q, %v", got, err)
	}
}

func TestNormalizeBasePath(t *testing.T) {
	valid := map[string]string{
		"":                      "",
		"/":                     "",
		"  /  ":                 "",
		"/tasks/gc_und_bird":    "/tasks/gc_und_bird",
		"/tasks/gc_und_bird/":   "/tasks/gc_und_bird",
		" /tasks/gc_und_bird/ ": "/tasks/gc_und_bird",
		"/a/b-c_d.e~f":          "/a/b-c_d.e~f",
	}
	for raw, want := range valid {
		got, err := NormalizeBasePath(raw)
		if err != nil || got != want {
			t.Errorf("NormalizeBasePath(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	invalid := []string{
		"tasks/x",
		"//tasks/x",
		"/tasks//x",
		"/tasks/x//",
		"/tasks/../x",
		"/tasks/./x",
		"/tasks/x?y=1",
		"/tasks/x#frag",
		"/tasks/x y",
		"/tasks/%2e",
		"/tasks/ü",
		"/tasks\\x",
		"/tasks/\x00x",
	}
	for _, raw := range invalid {
		if got, err := NormalizeBasePath(raw); err == nil {
			t.Errorf("NormalizeBasePath(%q) = %q, want error", raw, got)
		}
	}
}
