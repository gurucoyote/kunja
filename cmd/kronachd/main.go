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
	"syscall"
	"time"

	"kronach/internal/httpapi"
	"kronach/internal/tracker"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	dbPath := flag.String("db", "kronach.db", "path to the SQLite database")
	secure := flag.Bool("secure-cookies", false, "mark the session cookie as Secure (behind TLS)")
	flag.Parse()

	store, err := tracker.Open(*dbPath)
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer store.Close()

	server := httpapi.New(store)
	server.SecureCookies = *secure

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
