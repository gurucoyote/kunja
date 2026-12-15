// Command kronachd serves the kronach tracker over HTTP.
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
	"strconv"
	"syscall"
	"time"

	"kronach/internal/caldav"
	"kronach/internal/httpapi"
	"kronach/internal/notify"
	"kronach/internal/tracker"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	dbPath := flag.String("db", "kronach.db", "path to the SQLite database")
	secure := flag.Bool("secure-cookies", false, "mark the session cookie as Secure (behind TLS)")
	smtpHost := flag.String("smtp-host", os.Getenv("SMTP_HOST"), "SMTP server for email notifications (empty disables them)")
	smtpPort := flag.Int("smtp-port", envInt("SMTP_PORT", 587), "SMTP server port")
	smtpUser := flag.String("smtp-username", os.Getenv("SMTP_USERNAME"), "SMTP username")
	smtpPass := flag.String("smtp-password", os.Getenv("SMTP_PASSWORD"), "SMTP password")
	smtpFrom := flag.String("smtp-from", os.Getenv("SMTP_FROM"), "sender address for email notifications")
	flag.Parse()

	store, err := tracker.Open(*dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	server := httpapi.New(store)
	server.SecureCookies = *secure
	if cfg, err := caldav.FromEnv(os.Getenv); err == nil {
		server.Calendar = caldav.NewLazyClient(cfg)
		log.Printf("calendar enabled via %s", cfg.BaseURL)
	} else {
		log.Printf("calendar disabled: %v", err)
	}

	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
	}

	go func() {
		log.Printf("kronachd listening on %s, database %s", *addr, *dbPath)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	notifyCtx, cancelNotify := context.WithCancel(context.Background())
	defer cancelNotify()
	if *smtpHost != "" && *smtpFrom != "" {
		runner := notify.Runner{
			Store: store,
			Sender: notify.SMTP{
				Host: *smtpHost, Port: *smtpPort,
				Username: *smtpUser, Password: *smtpPass, From: *smtpFrom,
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
		log.Printf("email notifications enabled via %s:%d", *smtpHost, *smtpPort)
	} else {
		log.Printf("email notifications disabled: set --smtp-host and --smtp-from (or SMTP_HOST/SMTP_FROM)")
	}

	users, err := store.CountUsers(context.Background())
	if err == nil && users == 0 {
		fmt.Println("No users yet. Create the first admin with:")
		fmt.Printf("  curl -s -X POST http://localhost%s/api/setup -d '{\"name\":\"Martin\",\"email\":\"...\",\"password\":\"...\"}'\n", *addr)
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

func envInt(key string, fallback int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}
