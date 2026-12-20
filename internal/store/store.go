package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type User struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Password  string `json:"password"`
	CreatedAt string `json:"createdAt"`
	GoogleID  string `json:"googleId,omitempty"`
	Picture   string `json:"picture,omitempty"`
	Provider  string `json:"provider,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type Session struct {
	Token     string `json:"token"`
	UserID    string `json:"userId"`
	CreatedAt string `json:"createdAt"`
	RevokedAt string `json:"revokedAt,omitempty"`
}

type Message struct {
	Role         string `json:"role"`
	Content      string `json:"content"`
	At           string `json:"at,omitempty"`
	ClientTurnID string `json:"clientTurnId,omitempty"`
	TurnComplete bool   `json:"turnComplete,omitempty"`
}

type Chat struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	Title     string    `json:"title"`
	Messages  []Message `json:"messages"`
	CreatedAt string    `json:"createdAt"`
	UpdatedAt string    `json:"updatedAt"`
	Folder    string    `json:"folder,omitempty"` // Files project folder for code from this chat
}

type APIToken struct {
	ID              string `json:"id"`
	UserID          string `json:"userId"`
	Name            string `json:"name"`
	Prefix          string `json:"prefix"`
	TokenHash       string `json:"tokenHash"`
	CreatedAt       string `json:"createdAt"`
	LastUsedAt      string `json:"lastUsedAt,omitempty"`
	RevokedAt       string `json:"revokedAt,omitempty"`
	DesktopInstallID string `json:"desktopInstallId,omitempty"`
}

type CompanionDevice struct {
	ID           string   `json:"id"`
	DeviceID     string   `json:"deviceId"`
	UserID       string   `json:"userId"`
	Name         string   `json:"name"`
	Platform     string   `json:"platform"`
	Capabilities []string `json:"capabilities"`
	CreatedAt    string   `json:"createdAt"`
	LastSeenAt   string   `json:"lastSeenAt,omitempty"`
}

type Usage struct {
	SessionStart int64 `json:"sessionStart"`
	SessionUnits int   `json:"sessionUnits"`
	WeekStart    int64 `json:"weekStart"`
	WeekUnits    int   `json:"weekUnits"`
}

type DB struct {
	Users            []User            `json:"users"`
	Sessions         []Session         `json:"sessions"`
	Chats            []Chat            `json:"chats"`
	APITokens        []APIToken        `json:"apiTokens"`
	Usage            map[string]*Usage `json:"usage"`
	CompanionDevices []CompanionDevice `json:"companionDevices"`
}

type Store struct {
	mu   sync.Mutex
	path string
	db   DB
}

func New(path string) (*Store, error) {
	s := &Store{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { return nil, err }
	if err := s.load(); err != nil { return nil, err }
	return s, nil
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.db = DB{Users: []User{}, Sessions: []Session{}, Chats: []Chat{}, APITokens: []APIToken{}, Usage: map[string]*Usage{}, CompanionDevices: []CompanionDevice{}}
			return nil
		}
		return err
	}
	var db DB
	if err := json.Unmarshal(b, &db); err != nil {
		// don't destroy existing data; surface error
		return err
	}
	if db.Users == nil { db.Users = []User{} }
	if db.Sessions == nil { db.Sessions = []Session{} }
	if db.Chats == nil { db.Chats = []Chat{} }
	if db.APITokens == nil { db.APITokens = []APIToken{} }
	if db.Usage == nil { db.Usage = map[string]*Usage{} }
	if db.CompanionDevices == nil { db.CompanionDevices = []CompanionDevice{} }
	s.db = db
	return nil
}

func (s *Store) saveLocked() error {
	b, err := json.Marshal(s.db)
	if err != nil { return err }
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil { return err }
	return os.Rename(tmp, s.path)
}

func (s *Store) Snapshot() DB {
	s.mu.Lock(); defer s.mu.Unlock()
	// return a deep-ish copy via json for safety
	b, _ := json.Marshal(s.db)
	var out DB
	_ = json.Unmarshal(b, &out)
	if out.Usage == nil { out.Usage = map[string]*Usage{} }
	return out
}

func (s *Store) Update(fn func(*DB) error) error {
	s.mu.Lock(); defer s.mu.Unlock()
	if err := fn(&s.db); err != nil { return err }
	return s.saveLocked()
}

func (s *Store) View(fn func(*DB)) {
	s.mu.Lock(); defer s.mu.Unlock()
	fn(&s.db)
}

func NowISO() string { return time.Now().UTC().Format(time.RFC3339Nano) }
// For compatibility with Node's new Date().toISOString() format (milliseconds Z)
func NowISOms() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }
