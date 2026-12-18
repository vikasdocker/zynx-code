package api

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"zynx-go/internal/auth"
	"zynx-go/internal/store"
)

const desktopLifetime = 5 * time.Minute
const desktopPollSeconds = 3
const codeAlphabet = "BCDFGHJKLMNPQRSTVWXYZ23456789"

func desktopCode() string {
	b := make([]byte, 8)
	_,_ = rand.Read(b)
	out := make([]byte, 8)
	for i := 0; i < 8; i++ {
		out[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(out[:4]) + "-" + string(out[4:])
}

func (s *Server) desktopCleanup() {
	s.daMu.Lock()
	defer s.daMu.Unlock()
	now := time.Now().UnixMilli()
	for dc, req := range s.daRequests {
		if req.Expires < now {
			if s.daUserCodes[req.UserCode] == dc {
				delete(s.daUserCodes, req.UserCode)
			}
			delete(s.daRequests, dc)
		}
	}
}

func (s *Server) handleDesktopStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errJSON(w, 405, "Method not allowed")
		return
	}
	if s.limitOr429(w, r, "desktop-auth-start", 15, 10*time.Minute) {
		return
	}
	var body struct {
		InstallID string `json:"installId"`
	}
	b, err := readBody(r, 4096)
	if err != nil {
		s.errJSON(w, 400, "Invalid desktop request.")
		return
	}
	_ = json.Unmarshal(b, &body)
	installID := strings.TrimSpace(body.InstallID)
	if len(installID) != 36 {
		s.errJSON(w, 400, "Install id required.")
		return
	}
	s.desktopCleanup()
	deviceCode, _ := auth.RandomHex(24)
	userCode := ""
	s.daMu.Lock()
	for {
		userCode = desktopCode()
		if _, exists := s.daUserCodes[userCode]; !exists {
			break
		}
	}
	now := time.Now().UnixMilli()
	s.daRequests[deviceCode] = &desktopReq{UserCode: userCode, InstallID: installID, Expires: now + desktopLifetime.Milliseconds(), NextPoll: now}
	s.daUserCodes[userCode] = deviceCode
	s.daMu.Unlock()
	s.json(w, 200, map[string]any{"deviceCode": deviceCode, "userCode": userCode, "expiresIn": int(desktopLifetime.Seconds()), "interval": desktopPollSeconds}, map[string]string{"Cache-Control": "no-store"})
}

func (s *Server) handleDesktopApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errJSON(w, 405, "Method not allowed")
		return
	}
	origin := r.Header.Get("Origin")
	if origin != "" {
		u, err := url.Parse(s.cfg.BaseURL)
		if err != nil || origin != (u.Scheme+"://"+u.Host) {
			s.errJSON(w, 403, "Invalid origin.")
			return
		}
	}
	uUser, _ := s.getUser(r)
	if uUser == nil {
		s.errJSON(w, 401, "Sign in required.")
		return
	}
	var body struct {
		UserCode string `json:"userCode"`
	}
	b, err := readBody(r, 4096)
	if err != nil {
		s.errJSON(w, 400, "Invalid code.")
		return
	}
	_ = json.Unmarshal(b, &body)
	userCode := strings.ToUpper(strings.TrimSpace(body.UserCode))
	s.desktopCleanup()
	s.daMu.Lock()
	dc := s.daUserCodes[userCode]
	req := s.daRequests[dc]
	if req == nil {
		s.daMu.Unlock()
		s.errJSON(w, 404, "Code not found or expired.")
		return
	}
	if req.Token != "" {
		s.daMu.Unlock()
		s.json(w, 200, map[string]any{"approved": true}, map[string]string{"Cache-Control": "no-store"})
		return
	}
	token, hash, prefix, err := auth.NewAPIToken()
	if err != nil {
		s.daMu.Unlock()
		s.errJSON(w, 500, "Server error")
		return
	}
	id, _ := auth.UID("tok")
	now := store.NowISOms()
	name := "Zynx Code desktop"
	req.UserID = uUser.ID
	req.Token = token
	installID := req.InstallID
	s.daMu.Unlock()
	_ = s.store.Update(func(db *store.DB) error {
		for i := range db.APITokens {
			if db.APITokens[i].UserID == uUser.ID && db.APITokens[i].DesktopInstallID == installID && db.APITokens[i].RevokedAt == "" {
				db.APITokens[i].RevokedAt = now
			}
		}
		db.APITokens = append(db.APITokens, store.APIToken{ID: id, UserID: uUser.ID, Name: name, Prefix: prefix, TokenHash: hash, CreatedAt: now, DesktopInstallID: installID})
		return nil
	})
	s.json(w, 200, map[string]any{"approved": true}, map[string]string{"Cache-Control": "no-store"})
}

func (s *Server) handleDesktopPoll(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errJSON(w, 405, "Method not allowed")
		return
	}
	if s.limitOr429(w, r, "desktop-auth-poll", 120, 10*time.Minute) {
		return
	}
	var body struct {
		DeviceCode string `json:"deviceCode"`
	}
	b, err := readBody(r, 4096)
	if err != nil {
		s.errJSON(w, 400, "Invalid desktop request.")
		return
	}
	_ = json.Unmarshal(b, &body)
	dc := strings.TrimSpace(body.DeviceCode)
	s.desktopCleanup()
	s.daMu.Lock()
	req := s.daRequests[dc]
	if req == nil {
		s.daMu.Unlock()
		s.json(w, 410, map[string]any{"error": "expired", "error_description": "Code expired. Start sign-in again."}, map[string]string{"Cache-Control": "no-store"})
		return
	}
	now := time.Now().UnixMilli()
	if req.NextPoll > now {
		s.daMu.Unlock()
		s.json(w, 429, map[string]any{"error": "slow_down", "interval": desktopPollSeconds}, map[string]string{"Cache-Control": "no-store"})
		return
	}
	req.NextPoll = now + int64(desktopPollSeconds*1000)
	if req.Token == "" {
		s.daMu.Unlock()
		s.json(w, 200, map[string]any{"pending": true}, map[string]string{"Cache-Control": "no-store"})
		return
	}
	token := req.Token
	if s.daUserCodes[req.UserCode] == dc {
		delete(s.daUserCodes, req.UserCode)
	}
	delete(s.daRequests, dc)
	s.daMu.Unlock()
	s.json(w, 200, map[string]any{"token": token}, map[string]string{"Cache-Control": "no-store"})
}
