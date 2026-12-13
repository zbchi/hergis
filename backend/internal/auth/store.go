// Package auth owns the single-instance account and session file. Raw passwords
// and session tokens never enter persisted state or public user responses.
package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const SessionTTL = 7 * 24 * time.Hour
const passwordIterations = 600000

var (
	ErrCredentials  = errors.New("invalid credentials")
	ErrInput        = errors.New("invalid account input")
	ErrExists       = errors.New("username already registered")
	ErrSession      = errors.New("invalid or expired session")
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_]{3,32}$`)
)

type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	OwnerID  string `json:"-"`
}

type account struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	OwnerID      string `json:"owner_id"`
	Salt         string `json:"salt"`
	PasswordHash string `json:"password_hash"`
}

func (a account) user() User { return User{ID: a.ID, Username: a.Username, OwnerID: a.OwnerID} }

type session struct {
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expires_at"`
}

type state struct {
	Version  int                `json:"version"`
	Users    map[string]account `json:"users"`
	Sessions map[string]session `json:"sessions"`
}

type attemptWindow struct {
	Count int
	Until time.Time
}

type Store struct {
	mu       sync.Mutex
	path     string
	data     state
	attempts map[string]attemptWindow
}

func NewStore(dataDir string) (*Store, error) {
	s := &Store{data: state{Version: 1, Users: make(map[string]account), Sessions: make(map[string]session)}, attempts: make(map[string]attemptWindow)}
	if dataDir == "" {
		return s, nil
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	s.path = filepath.Join(dataDir, "accounts.json")
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, err
	}
	if s.data.Version != 1 || s.data.Users == nil || s.data.Sessions == nil {
		return nil, errors.New("invalid account store")
	}
	return s, nil
}

func token() string { return hex.EncodeToString(randomBytes(32)) }
func randomBytes(size int) []byte {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func CSRFToken(sessionToken string) string { return digest("hergis-csrf:" + sessionToken) }

func derive(password, salt string) (string, error) {
	b, err := hex.DecodeString(salt)
	if err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, b, passwordIterations, 32)
	return hex.EncodeToString(key), err
}

// Register binds an existing anonymous owner only once, with possession of its
// Cookie as proof. A second account in that browser receives a separate owner.
func (s *Store) Register(username, password, anonymousOwner string) (User, string, error) {
	username = strings.TrimSpace(username)
	if !usernamePattern.MatchString(username) || utf8.RuneCountInString(password) < 8 || len(password) > 128 {
		return User{}, "", ErrInput
	}
	key := strings.ToLower(username)
	salt := hex.EncodeToString(randomBytes(16))
	hash, err := derive(password, salt)
	if err != nil {
		return User{}, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data.Users[key]; ok {
		return User{}, "", ErrExists
	}
	owner := anonymousOwner
	for _, user := range s.data.Users {
		if user.OwnerID == owner {
			owner = ""
			break
		}
	}
	if owner == "" {
		owner = digest(token())
	}
	user := account{ID: "user-" + hex.EncodeToString(randomBytes(16)), Username: username, OwnerID: owner, Salt: salt, PasswordHash: hash}
	next := s.copyLocked()
	next.Users[key] = user
	sessionToken := token()
	next.Sessions[digest(sessionToken)] = session{Username: key, ExpiresAt: time.Now().Add(SessionTTL)}
	if err := s.saveLocked(next); err != nil {
		return User{}, "", err
	}
	return user.user(), sessionToken, nil
}

func (s *Store) Login(username, password string) (User, string, error) {
	key := strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(key) || len(password) == 0 || len(password) > 128 {
		return User{}, "", ErrCredentials
	}
	s.mu.Lock()
	user, exists := s.data.Users[key]
	s.mu.Unlock()
	// Unknown users still pay the same password hashing cost.
	salt, expected := user.Salt, user.PasswordHash
	if !exists {
		salt = strings.Repeat("00", 16)
		expected = strings.Repeat("0", 64)
	}
	hash, err := derive(password, salt)
	if err != nil {
		return User{}, "", err
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(expected)) != 1 || !exists {
		return User{}, "", ErrCredentials
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	sessionToken := token()
	next.Sessions[digest(sessionToken)] = session{Username: key, ExpiresAt: time.Now().Add(SessionTTL)}
	if err := s.saveLocked(next); err != nil {
		return User{}, "", err
	}
	return user.user(), sessionToken, nil
}

func (s *Store) Authenticate(sessionToken string) (User, error) {
	if len(sessionToken) != 64 {
		return User{}, ErrSession
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.data.Sessions[digest(sessionToken)]
	user, found := s.data.Users[entry.Username]
	if !ok || !found || !time.Now().Before(entry.ExpiresAt) {
		return User{}, ErrSession
	}
	return user.user(), nil
}

func (s *Store) Logout(sessionToken string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyLocked()
	delete(next.Sessions, digest(sessionToken))
	return s.saveLocked(next)
}

// AllowAttempt bounds both hashing work and the in-memory limiter. The handler
// passes an IP key and, for password login, a normalized username key.
func (s *Store) AllowAttempt(key string, limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for key, window := range s.attempts {
		if !now.Before(window.Until) {
			delete(s.attempts, key)
		}
	}
	window, exists := s.attempts[key]
	if !exists {
		if len(s.attempts) >= 4096 {
			return false
		}
		window.Until = now.Add(10 * time.Minute)
	}
	if window.Count >= limit {
		return false
	}
	window.Count++
	s.attempts[key] = window
	return true
}

func (s *Store) copyLocked() state {
	next := state{Version: 1, Users: maps.Clone(s.data.Users), Sessions: maps.Clone(s.data.Sessions)}
	for key, entry := range next.Sessions {
		if !time.Now().Before(entry.ExpiresAt) {
			delete(next.Sessions, key)
		}
	}
	return next
}

// Commit memory only after the atomic disk replacement succeeds.
func (s *Store) saveLocked(next state) error {
	if s.path != "" {
		b, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(s.path+".tmp", b, 0600); err != nil {
			return err
		}
		if err := os.Rename(s.path+".tmp", s.path); err != nil {
			return err
		}
	}
	s.data = next
	return nil
}
