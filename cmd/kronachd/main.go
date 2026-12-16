// Command khd serves the tracker over HTTP.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gurucoyote/kronach/internal/caldav"
	"github.com/gurucoyote/kronach/internal/httpapi"
	"github.com/gurucoyote/kronach/internal/notify"
	"github.com/gurucoyote/kronach/internal/serverconfig"
	"github.com/gurucoyote/kronach/internal/tracker"
)

func main() {
	configPath := flag.String("config", serverconfig.DefaultPath(), "path to the YAML config file")
	addr := flag.String("addr", ":8080", "listen address")
	dbPath := flag.String("db", "kronach.db", "path to the SQLite database")
	title := flag.String("title", serverconfig.DefaultTitle, "web app title for this instance")
	basePath := flag.String("base-path", "", "URL path prefix for this instance (for example /tasks/gc_und_bird)")
	secure := flag.Bool("secure-cookies", false, "mark the session cookie as Secure (behind TLS)")
	smtpHost := flag.String("smtp-host", "", "SMTP server for email notifications (empty disables them)")
	smtpPort := flag.Int("smtp-port", 587, "SMTP server port")
	smtpUser := flag.String("smtp-username", "", "SMTP username")
	smtpPass := flag.String("smtp-password", "", "SMTP password")
	smtpFrom := flag.String("smtp-from", "", "sender address for email notifications")
	flag.Parse()

	fileCfg, found, err := serverconfig.LoadFile(*configPath)
	if err != nil {
		log.Fatalf("read config %s: %v", *configPath, err)
	}
	changed := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) { changed[f.Name] = true })
	if !found && changed["config"] {
		log.Fatalf("config file not found: %s", *configPath)
	}

	cfg := serverconfig.Resolve(fileCfg, os.Getenv)
	if changed["addr"] {
		cfg.Listen = *addr
	}
	if changed["db"] {
		cfg.Database = *dbPath
	}
	if changed["title"] {
		cfg.Title = *title
	}
	if changed["base-path"] {
		cfg.BasePath = *basePath
	}
	normalizedBasePath, err := serverconfig.NormalizeBasePath(cfg.BasePath)
	if err != nil {
		log.Fatalf("invalid base path %q: %v", cfg.BasePath, err)
	}
	cfg.BasePath = normalizedBasePath
	if changed["secure-cookies"] {
		cfg.SecureCookies = *secure
	}
	if changed["smtp-host"] {
		cfg.SMTP.Host = *smtpHost
	}
	if changed["smtp-port"] {
		cfg.SMTP.Port = *smtpPort
	}
	if changed["smtp-username"] {
		cfg.SMTP.Username = *smtpUser
	}
	if changed["smtp-password"] {
		cfg.SMTP.Password = *smtpPass
	}
	if changed["smtp-from"] {
		cfg.SMTP.From = *smtpFrom
	}

	store, err := tracker.Open(cfg.Database)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	server := httpapi.New(store)
	server.SecureCookies = cfg.SecureCookies
	server.Title = cfg.Title
	server.BasePath = cfg.BasePath
	if cfg.CalDAV.Configured() {
		server.Calendar = caldav.NewLazyClient(caldav.Config{
			BaseURL:  cfg.CalDAV.BaseURL,
			Username: cfg.CalDAV.Username,
			Password: cfg.CalDAV.Password,
		})
		log.Printf("calendar enabled via %s", cfg.CalDAV.BaseURL)
	} else {
		log.Printf("calendar disabled: caldav is not configured (set caldav.base_url, caldav.username and caldav.password in config or CALDAV_* in the environment)")
	}

	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	go func() {
		log.Printf("khd listening on %s, database %s, title %q, base path %q", cfg.Listen, cfg.Database, cfg.Title, cfg.BasePath)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	notifyCtx, cancelNotify := context.WithCancel(context.Background())
	defer cancelNotify()
	if cfg.SMTP.Host != "" && cfg.SMTP.From != "" {
		runner := notify.Runner{
			Store: store,
			Sender: notify.SMTP{
				Host: cfg.SMTP.Host, Port: cfg.SMTP.Port,
				Username: cfg.SMTP.Username, Password: cfg.SMTP.Password, From: cfg.SMTP.From,
			},
		}
		go func() {
			if _, err := runner.Run(notifyCtx); err != nil {
				log.Printf("notify: %v", err)
			}
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-notifyCtx.Done():
					return
				case <-ticker.C:
					if _, err := runner.Run(notifyCtx); err != nil {
						log.Printf("notify: %v", err)
					}
				}
			}
		}()
		log.Printf("email notifications enabled via %s:%d", cfg.SMTP.Host, cfg.SMTP.Port)
	} else {
		log.Printf("email notifications disabled: set smtp.host and smtp.from in config (or --smtp-host/--smtp-from)")
	}

	users, err := store.CountUsers(context.Background())
	if err == nil && users == 0 {
		host := cfg.Listen
		if strings.HasPrefix(host, ":") {
			host = "localhost" + host
		}
		rootURL := "http://" + host + cfg.BasePath
		fmt.Println("No users yet. Create the first admin with:")
		fmt.Printf("  curl -s -X POST %s/api/setup -d '{\"name\":\"Martin\",\"email\":\"...\",\"password\":\"...\"}'\n", rootURL)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
