package auth

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAccountSessionsPersistAndRevoke(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	user, sessionToken, err := s.Register("Alice", "a-secret-password", "legacy-owner")
	if err != nil {
		t.Fatal(err)
	}
	if user.OwnerID != "legacy-owner" {
		t.Fatal("registration lost existing browser's ownership")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "accounts.json"))
	if strings.Contains(string(b), "a-secret-password") || strings.Contains(string(b), sessionToken) {
		t.Fatal("raw credentials persisted")
	}
	info, _ := os.Stat(filepath.Join(dir, "accounts.json"))
	if info.Mode().Perm() != 0600 {
		t.Fatal("account file must remain private")
	}
	s, err = NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if restored, err := s.Authenticate(sessionToken); err != nil || restored.ID != user.ID {
		t.Fatal("session did not survive restart")
	}
	if _, _, err := s.Login("ALICE", "wrong-password"); !errors.Is(err, ErrCredentials) {
		t.Fatal("incorrect password accepted")
	}
	if _, _, err := s.Login("missing", "wrong-password"); !errors.Is(err, ErrCredentials) {
		t.Fatal("unknown user accepted")
	}
	loggedIn, secondToken, err := s.Login("alice", "a-secret-password")
	if err != nil || loggedIn.ID != user.ID || secondToken == sessionToken {
		t.Fatal("login did not issue an independent session")
	}
	if err := s.Logout(sessionToken); err != nil {
		t.Fatal(err)
	}
	s, _ = NewStore(dir)
	if _, err := s.Authenticate(sessionToken); !errors.Is(err, ErrSession) {
		t.Fatal("revoked session survived restart")
	}
	if _, err := s.Authenticate(secondToken); err != nil {
		t.Fatal("logout revoked another device")
	}
	entry := s.data.Sessions[digest(secondToken)]
	entry.ExpiresAt = time.Now().Add(-time.Second)
	s.data.Sessions[digest(secondToken)] = entry
	if _, err := s.Authenticate(secondToken); !errors.Is(err, ErrSession) {
		t.Fatal("expired session accepted")
	}
}

func TestAnonymousOwnerCanOnlyBeBoundOnce(t *testing.T) {
	s, _ := NewStore("")
	first, _, err := s.Register("Alice", "password-123", "legacy-owner")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.Register("Bob", "password-456", "legacy-owner")
	if err != nil {
		t.Fatal(err)
	}
	if first.OwnerID == second.OwnerID {
		t.Fatal("second account inherited another account's cases")
	}
	if _, _, err := s.Register("alice", "password-789", ""); !errors.Is(err, ErrExists) {
		t.Fatal("case-insensitive duplicate account accepted")
	}
	if _, _, err := s.Register("charlie", "short", ""); !errors.Is(err, ErrInput) {
		t.Fatal("weak password accepted")
	}
}

func TestAuthenticationRateLimitExpires(t *testing.T) {
	s, _ := NewStore("")
	if !s.AllowAttempt("ip:a", 1) || s.AllowAttempt("ip:a", 1) || !s.AllowAttempt("ip:b", 1) {
		t.Fatal("rate limit isolation failed")
	}
	s.attempts["ip:a"] = attemptWindow{Count: 1, Until: time.Now().Add(-time.Second)}
	if !s.AllowAttempt("ip:a", 1) {
		t.Fatal("rate limit did not expire")
	}
}
