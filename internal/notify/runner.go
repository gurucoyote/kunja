// Package notify sends opt-in email notifications for overdue and reminded
// tasks.
package notify

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/gurucoyote/kronach/internal/tracker"
)

// Sender delivers one plain-text mail.
type Sender interface {
	Send(to []string, subject, body string) error
}

// SMTP is a plain SMTP sender with optional authentication. STARTTLS is
// negotiated by net/smtp when the server offers it.
type SMTP struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
}

// Send delivers the message to all recipients.
func (m SMTP) Send(to []string, subject, body string) error {
	if m.Host == "" || m.From == "" {
		return fmt.Errorf("smtp is not configured: host and from are required")
	}
	if len(to) == 0 {
		return fmt.Errorf("smtp: no recipients")
	}
	port := m.Port
	if port == 0 {
		port = 587
	}
	var auth smtp.Auth
	if m.Username != "" {
		auth = smtp.PlainAuth("", m.Username, m.Password, m.Host)
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\n", "\r\n")
	var msg strings.Builder
	msg.WriteString("From: " + m.From + "\r\n")
	msg.WriteString("To: " + strings.Join(to, ", ") + "\r\n")
	msg.WriteString("Subject: " + subject + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/plain; charset=utf-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	msg.WriteString(normalized)
	addr := net.JoinHostPort(m.Host, strconv.Itoa(port))
	return smtp.SendMail(addr, auth, m.From, to, []byte(msg.String()))
}

// Runner checks the store for due notifications, mails them and marks each
// successful one as sent. A failed mail stays pending and is retried on the
// next run.
type Runner struct {
	Store  *tracker.Store
	Sender Sender
	Now    func() time.Time
	Logf   func(string, ...any)
}

// Run sends all pending notifications and returns how many mails went out.
func (r Runner) Run(ctx context.Context) (int, error) {
	if r.Store == nil || r.Sender == nil {
		return 0, fmt.Errorf("notify runner needs a store and a sender")
	}
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	logf := log.Printf
	if r.Logf != nil {
		logf = r.Logf
	}
	today := now().Format(tracker.DateLayout)
	pending, err := r.Store.PendingNotifications(ctx, today)
	if err != nil {
		return 0, err
	}
	sent := 0
	var errs []error
	for _, n := range pending {
		subject := "Kronach: " + n.TriggerLabel() + ": " + n.Task.Title
		if err := r.Sender.Send(n.RecipientEmails(), subject, n.Body()); err != nil {
			errs = append(errs, fmt.Errorf("task %d %s: %w", n.Task.ID, n.Trigger, err))
			logf("notify: task %d %s: %v", n.Task.ID, n.Trigger, err)
			continue
		}
		if err := r.Store.MarkNotified(ctx, n.Task.ID, n.Trigger); err != nil {
			errs = append(errs, fmt.Errorf("mark task %d %s: %w", n.Task.ID, n.Trigger, err))
			continue
		}
		sent++
	}
	return sent, errors.Join(errs...)
}
