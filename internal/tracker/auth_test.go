package tracker

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestPasswordHashRoundTrip(t *testing.T) {
	hash, err := HashPassword("richtig-langes-passwort")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword(hash, "richtig-langes-passwort") {
		t.Fatal("VerifyPassword rejected the correct password")
	}
	if VerifyPassword(hash, "falsch") {
		t.Fatal("VerifyPassword accepted a wrong password")
	}
	if _, err := HashPassword("kurz"); err == nil {
		t.Fatal("HashPassword accepted a short password")
	}
	// Two hashes of the same password must differ (random salt).
	other, err := HashPassword("richtig-langes-passwort")
	if err != nil {
		t.Fatal(err)
	}
	if other == hash {
		t.Fatal("two hashes of the same password are identical, salt missing")
	}
}

func TestSessionLifecycle(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()

	hash, err := HashPassword("geheim-genug-123")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.CreateUser(ctx, "Martin", "Martin@Example.org", hash)
	if err != nil {
		t.Fatal(err)
	}

	user, err := s.Authenticate(ctx, "martin@example.org", "geheim-genug-123")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if user.ID != id {
		t.Fatalf("authenticated wrong user %d", user.ID)
	}
	if _, err := s.Authenticate(ctx, "martin@example.org", "falsch"); err != ErrUnauthorized {
		t.Fatalf("wrong password err=%v", err)
	}
	if _, err := s.Authenticate(ctx, "niemand@example.org", "egal"); err != ErrUnauthorized {
		t.Fatalf("unknown user err=%v", err)
	}

	token, err := s.CreateSession(ctx, id, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, token); err != nil {
		t.Fatalf("UserBySession: %v", err)
	}
	if _, err := s.UserBySession(ctx, "erfunden"); err != ErrUnauthorized {
		t.Fatalf("forged token err=%v", err)
	}
	if err := s.DeleteSession(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, token); err != ErrUnauthorized {
		t.Fatalf("session still valid after delete: %v", err)
	}

	// A session with a past expiry must not resolve.
	expired, err := s.CreateSession(ctx, id, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().Exec(`UPDATE sessions SET expires_at = ? WHERE user_id = ?`,
		time.Now().Add(-time.Minute).Format(time.RFC3339), id); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UserBySession(ctx, expired); err != ErrUnauthorized {
		t.Fatalf("expired session err=%v", err)
	}

	apiToken, err := s.IssueAPIToken(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	byToken, err := s.UserByAPIToken(ctx, apiToken)
	if err != nil || byToken.ID != id {
		t.Fatalf("UserByAPIToken: %v user=%d", err, byToken.ID)
	}
	if _, err := s.UserByAPIToken(ctx, "erfunden"); err != ErrUnauthorized {
		t.Fatalf("forged api token err=%v", err)
	}
}
