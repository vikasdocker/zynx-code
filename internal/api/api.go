package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"zynx-go/internal/config"
	"zynx-go/internal/ratelimit"
	"zynx-go/internal/store"
)

type Server struct {
	cfg   config.Config
	store *store.Store
	rl    *ratelimit.Limiter
	pub   string
	// desktop auth (in-memory)
	daMu        sync.Mutex
	daRequests  map[string]*desktopReq
	daUserCodes map[string]string
	// companion relay (in-memory)
	compMu      sync.Mutex
	compOnline  map[string]time.Time
	compQueues  map[string][]compCommand
	compWaiters map[string][]chan compCommand
	compPending map[string]chan compResult
	// oauth states
	oauthMu sync.Mutex
	oauth   map[string]int64
	// active web turns
	turnsMu sync.Mutex
	turns   map[string]bool
	// web IDE workspace writes (quota checks must be atomic)
	filesMu sync.Mutex
}

type desktopReq struct {
	UserCode  string
	InstallID string
	Expires   int64
	NextPoll  int64
	UserID    string
	Token     string
}

type compCommand struct {
	ID      string `json:"id"`
	Command string `json:"command"`
	At      string `json:"at"`
}
type compResult struct {
	Output   string      `json:"output"`
	ExitCode interface{} `json:"exitCode"`
	Timeout  bool        `json:"timeout,omitempty"`
}

func New(cfg config.Config, st *store.Store) *Server {
	return &Server{
		cfg: cfg, store: st, rl: ratelimit.New(),
		pub:         filepath.Join(filepath.Dir(cfg.DBFile), "..", "public"),
		daRequests:  map[string]*desktopReq{},
		daUserCodes: map[string]string{},
		compOnline:  map[string]time.Time{},
		compQueues:  map[string][]compCommand{},
		compWaiters: map[string][]chan compCommand{},
		compPending: map[string]chan compResult{},
		oauth:       map[string]int64{},
		turns:       map[string]bool{},
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/config", s.handleConfig)
	mux.HandleFunc("/api/auth/register", s.handleRegister)
	mux.HandleFunc("/api/auth/login", s.handleLogin)
	mux.HandleFunc("/api/auth/logout", s.handleLogout)
	mux.HandleFunc("/api/auth/google", s.handleGoogleAuth)
	mux.HandleFunc("/api/auth/google/callback", s.handleGoogleCallback)
	mux.HandleFunc("/api/me", s.handleMe)
	mux.HandleFunc("/api/chats", s.handleChats)
	mux.HandleFunc("/api/chats/", s.handleChatByID)
	mux.HandleFunc("/api/chats/import", s.handleImportChats)
	mux.HandleFunc("/api/tokens", s.handleTokens)
	mux.HandleFunc("/api/tokens/", s.handleTokenByID)
	mux.HandleFunc("/api/cli/me", s.handleCliMe)
	mux.HandleFunc("/api/usage", s.handleUsage)
	mux.HandleFunc("/api/cli/chat", s.handleCliChat)
	mux.HandleFunc("/api/chat", s.handleChat)
	mux.HandleFunc("/api/desktop/auth/start", s.handleDesktopStart)
	mux.HandleFunc("/api/desktop/auth/approve", s.handleDesktopApprove)
	mux.HandleFunc("/api/desktop/auth/poll", s.handleDesktopPoll)
	mux.HandleFunc("/api/companion/register", s.handleCompanionRegister)
	mux.HandleFunc("/api/companion/poll", s.handleCompanionPoll)
	mux.HandleFunc("/api/companion/result", s.handleCompanionResult)
	mux.HandleFunc("/api/companion/exec", s.handleCompanionExec)
	mux.HandleFunc("/api/companion/devices", s.handleCompanionDevices)
	mux.HandleFunc("/api/companion/ws", s.handleCompanionWS)
	mux.HandleFunc("/api/files", s.handleFiles)
	mux.HandleFunc("/api/files/content", s.handleFileContent)
	mux.HandleFunc("/api/files/mkdir", s.handleFileMkdir)
	mux.HandleFunc("/api/files/rename", s.handleFileRename)
	mux.HandleFunc("/api/files/zip", s.handleFilesZip)
	mux.HandleFunc("/", s.handleStatic)
	return mux
}

func (s *Server) secHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline' https://fonts.googleapis.com https://static.cloudflareinsights.com; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com data:; img-src 'self' data: https:; connect-src 'self' https://cloudflareinsights.com https://*.cloudflareinsights.com; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
}

func (s *Server) json(w http.ResponseWriter, status int, v any, extra ...map[string]string) {
	s.secHeaders(w)
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	for _, m := range extra { for k,val := range m { h.Set(k,val) } }
	b, _ := json.Marshal(v)
	h.Set("Content-Length", fmt.Sprintf("%d", len(b)))
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func (s *Server) errJSON(w http.ResponseWriter, status int, msg string, extra ...map[string]string) {
	s.json(w, status, map[string]any{"error": msg}, extra...)
}

func readBody(r *http.Request, limit int64) ([]byte, error) {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil { return nil, err }
	if int64(len(b)) > limit { return nil, fmt.Errorf("Body too large") }
	return b, nil
}
func readJSON(r *http.Request, dst any) error {
	b, err := readBody(r, 2*1024*1024)
	if err != nil { return err }
	if len(b) == 0 { return nil }
	return json.Unmarshal(b, dst)
}

func clientIP(r *http.Request) string {
	xf := r.Header.Get("X-Forwarded-For")
	if xf != "" {
		parts := strings.Split(xf, ",")
		return strings.TrimSpace(parts[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil { return host }
	return r.RemoteAddr
}

func (s *Server) limitOr429(w http.ResponseWriter, r *http.Request, bucket string, limit int, window time.Duration) bool {
	ok, retryAfter := s.rl.Hit(bucket+":"+clientIP(r), limit, window)
	if !ok {
		s.json(w, 429, map[string]any{"error":"Too many requests. Please try again later."}, map[string]string{"Retry-After": fmt.Sprintf("%d", retryAfter)})
		return true
	}
	return false
}

func (s *Server) cookieSecure() string {
	if strings.HasPrefix(s.cfg.BaseURL, "https://") { return "; Secure" }
	return ""
}
func (s *Server) setSessionCookie(token string) string {
	return fmt.Sprintf("zynx_session=%s; HttpOnly; Path=/; SameSite=Lax; Max-Age=%d%s", url.QueryEscape(token), 60*60*24*30, s.cookieSecure())
}
func (s *Server) clearSessionCookie() string {
	return fmt.Sprintf("zynx_session=; HttpOnly; Path=/; SameSite=Lax; Max-Age=0%s", s.cookieSecure())
}
func (s *Server) setOAuthStateCookie(state string) string {
	return fmt.Sprintf("zynx_oauth_state=%s; HttpOnly; Path=/; SameSite=Lax; Max-Age=600; Secure", url.QueryEscape(state))
}
func (s *Server) clearOAuthStateCookie() string {
	return "zynx_oauth_state=; HttpOnly; Path=/; Max-Age=0; SameSite=Lax; Secure"
}

func (s *Server) getUser(r *http.Request) (*store.User, *store.Session) {
	c, err := r.Cookie("zynx_session")
	if err != nil || c.Value == "" { return nil, nil }
	token := c.Value
	var foundUser *store.User
	var foundSess *store.Session
	s.store.View(func(db *store.DB) {
		var sess *store.Session
		for i := range db.Sessions { if db.Sessions[i].Token == token && db.Sessions[i].RevokedAt == "" { sess = &db.Sessions[i]; break } }
		if sess == nil { return }
		for i := range db.Users { if db.Users[i].ID == sess.UserID { u := db.Users[i]; ss := *sess; foundUser=&u; foundSess=&ss; return } }
	})
	return foundUser, foundSess
}

func (s *Server) authRequired(w http.ResponseWriter, r *http.Request) *store.User {
	u, _ := s.getUser(r)
	if u == nil { s.errJSON(w, 401, "Unauthorized"); return nil }
	return u
}

func sanitizeUser(u *store.User) map[string]any {
	return map[string]any{"id": u.ID, "name": u.Name, "email": u.Email, "createdAt": u.CreatedAt}
}
func sanitizeChat(c *store.Chat) map[string]any {
	m := map[string]any{"id": c.ID, "title": c.Title, "createdAt": c.CreatedAt, "updatedAt": c.UpdatedAt}
	if c.Folder != "" { m["folder"] = c.Folder }
	return m
}
