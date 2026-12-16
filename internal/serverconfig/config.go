// Package serverconfig reads the YAML configuration file for the HTTP server.
package serverconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const DefaultTitle = "Aufgaben"

type SMTPConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
	From     string `yaml:"from"`
}

type CalDAVConfig struct {
	BaseURL  string `yaml:"base_url"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

func (c CalDAVConfig) Configured() bool {
	return strings.TrimSpace(c.BaseURL) != "" &&
		strings.TrimSpace(c.Username) != "" &&
		strings.TrimSpace(c.Password) != ""
}

type Config struct {
	Title         string       `yaml:"title"`
	BasePath      string       `yaml:"base_path"`
	Listen        string       `yaml:"listen"`
	Database      string       `yaml:"database"`
	SecureCookies bool         `yaml:"secure_cookies"`
	SMTP          SMTPConfig   `yaml:"smtp"`
	CalDAV        CalDAVConfig `yaml:"caldav"`
}

// NormalizeBasePath returns the canonical URL prefix without a trailing
// slash, or "" for the root. It rejects values that are not plain absolute
// ASCII path segments, so the prefix can be embedded safely in routes,
// templates, cookies and the service worker.
func NormalizeBasePath(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if v == "/" {
		return "", nil
	}
	if !strings.HasPrefix(v, "/") {
		return "", errors.New("base_path must start with /")
	}
	if strings.Contains(v, "//") {
		return "", errors.New("base_path must not contain empty segments")
	}
	v = strings.TrimRight(v, "/")
	for segment := range strings.SplitSeq(v[1:], "/") {
		if segment == "." || segment == ".." {
			return "", errors.New("base_path must not contain . or .. segments")
		}
		for _, r := range segment {
			allowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
				(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' || r == '~'
			if !allowed {
				return "", errors.New("base_path contains an invalid character")
			}
		}
	}
	return v, nil
}

// DefaultPath returns the shared per-user configuration file used by the CLI
// and the server.
func DefaultPath() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "kronach", "config.yaml")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".config", "kronach", "config.yaml")
	}
	return filepath.Join(".", ".kronach", "config.yaml")
}

// LoadFile reads the YAML file. Unknown keys (for example CLI keys such as
// baseUrl and token) are ignored; found is false when the file does not exist.
func LoadFile(path string) (Config, bool, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, false, nil
		}
		return Config{}, false, err
	}
	var cfg Config
	if err := yaml.Unmarshal(body, &cfg); err != nil {
		return Config{}, false, err
	}
	return cfg, true, nil
}

// Resolve builds the effective server settings. Defaults are overridden by
// legacy SMTP_*/CALDAV_* environment variables, then by values in the config
// file, so an instance file is authoritative.
func Resolve(file Config, getenv func(string) string) Config {
	cfg := Config{
		Title:    DefaultTitle,
		Listen:   ":8080",
		Database: "kronach.db",
		SMTP:     SMTPConfig{Port: 587},
	}
	if v := strings.TrimSpace(getenv("SMTP_HOST")); v != "" {
		cfg.SMTP.Host = v
	}
	if port, err := strconv.Atoi(strings.TrimSpace(getenv("SMTP_PORT"))); err == nil && port > 0 {
		cfg.SMTP.Port = port
	}
	if v := strings.TrimSpace(getenv("SMTP_USERNAME")); v != "" {
		cfg.SMTP.Username = v
	}
	if v := strings.TrimSpace(getenv("SMTP_PASSWORD")); v != "" {
		cfg.SMTP.Password = v
	}
	if v := strings.TrimSpace(getenv("SMTP_FROM")); v != "" {
		cfg.SMTP.From = v
	}
	if v := strings.TrimRight(strings.TrimSpace(getenv("CALDAV_BASE_URL")), "/"); v != "" {
		cfg.CalDAV.BaseURL = v
	}
	if v := strings.TrimSpace(getenv("CALDAV_USERNAME")); v != "" {
		cfg.CalDAV.Username = v
	}
	if v := strings.TrimSpace(getenv("CALDAV_PASSWORD")); v != "" {
		cfg.CalDAV.Password = v
	}

	if v := strings.TrimSpace(file.Title); v != "" {
		cfg.Title = v
	}
	if v := strings.TrimSpace(file.BasePath); v != "" {
		cfg.BasePath = v
	}
	if v := strings.TrimSpace(file.Listen); v != "" {
		cfg.Listen = v
	}
	if v := strings.TrimSpace(file.Database); v != "" {
		cfg.Database = v
	}
	if file.SecureCookies {
		cfg.SecureCookies = true
	}
	if v := strings.TrimSpace(file.SMTP.Host); v != "" {
		cfg.SMTP.Host = v
	}
	if file.SMTP.Port > 0 {
		cfg.SMTP.Port = file.SMTP.Port
	}
	if v := strings.TrimSpace(file.SMTP.Username); v != "" {
		cfg.SMTP.Username = v
	}
	if v := strings.TrimSpace(file.SMTP.Password); v != "" {
		cfg.SMTP.Password = v
	}
	if v := strings.TrimSpace(file.SMTP.From); v != "" {
		cfg.SMTP.From = v
	}
	if v := strings.TrimRight(strings.TrimSpace(file.CalDAV.BaseURL), "/"); v != "" {
		cfg.CalDAV.BaseURL = v
	}
	if v := strings.TrimSpace(file.CalDAV.Username); v != "" {
		cfg.CalDAV.Username = v
	}
	if v := strings.TrimSpace(file.CalDAV.Password); v != "" {
		cfg.CalDAV.Password = v
	}
	return cfg
}
