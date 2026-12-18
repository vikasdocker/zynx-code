package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/websocket"
	"zynx-go/internal/auth"
	"zynx-go/internal/store"
)

type wsMsg struct {
	Type         string   `json:"type"`
	DeviceID     string   `json:"deviceId,omitempty"`
	Name         string   `json:"name,omitempty"`
	Platform     string   `json:"platform,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	ID           string   `json:"id,omitempty"`
	Command      string   `json:"command,omitempty"`
	Output       string   `json:"output,omitempty"`
	ExitCode     any      `json:"exitCode,omitempty"`
}

func (s *Server) handleCompanionWS(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	if token == "" {
		h := r.Header.Get("Authorization")
		if strings.HasPrefix(strings.ToLower(h), "bearer ") {
			token = strings.TrimSpace(h[7:])
		}
	}
	if !strings.HasPrefix(token, "zynx_") {
		s.errJSON(w, 401, "Invalid or missing API token")
		return
	}
	hash := auth.HashToken(token)
	var user *store.User
	s.store.View(func(db *store.DB) {
		for i := range db.APITokens {
			if db.APITokens[i].TokenHash == hash && db.APITokens[i].RevokedAt == "" {
				for j := range db.Users {
					if db.Users[j].ID == db.APITokens[i].UserID {
						u := db.Users[j]
						user = &u
						return
					}
				}
			}
		}
	})
	if user == nil {
		s.errJSON(w, 401, "Invalid or missing API token")
		return
	}

	websocket.Handler(func(conn *websocket.Conn) {
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(90 * time.Second))
		var reg wsMsg
		if err := websocket.JSON.Receive(conn, &reg); err != nil {
			return
		}
		if reg.Type != "register" || reg.DeviceID == "" {
			return
		}
		deviceID := reg.DeviceID
		if len(deviceID) > 80 {
			deviceID = deviceID[:80]
		}
		now := store.NowISOms()
		_ = s.store.Update(func(db *store.DB) error {
			var d *store.CompanionDevice
			for i := range db.CompanionDevices {
				if db.CompanionDevices[i].DeviceID == deviceID && db.CompanionDevices[i].UserID == user.ID {
					d = &db.CompanionDevices[i]
					break
				}
			}
			if d == nil {
				id, _ := auth.UID("dev")
				db.CompanionDevices = append(db.CompanionDevices, store.CompanionDevice{ID: id, DeviceID: deviceID, UserID: user.ID, CreatedAt: now})
				d = &db.CompanionDevices[len(db.CompanionDevices)-1]
			}
			name := reg.Name
			if name == "" {
				name = "device"
			}
			if len(name) > 60 {
				name = name[:60]
			}
			d.Name = name
			plat := reg.Platform
			if len(plat) > 40 {
				plat = plat[:40]
			}
			d.Platform = plat
			if reg.Capabilities != nil {
				d.Capabilities = reg.Capabilities
			}
			d.LastSeenAt = now
			return nil
		})
		s.compMu.Lock()
		s.compOnline[deviceID] = time.Now()
		s.compMu.Unlock()
		_ = websocket.JSON.Send(conn, wsMsg{Type: "registered", DeviceID: deviceID})

		out := make(chan wsMsg, 16)
		done := make(chan struct{})
		go func() {
			ticker := time.NewTicker(20 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case m := <-out:
					_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
					if err := websocket.JSON.Send(conn, m); err != nil {
						return
					}
				case <-ticker.C:
					s.compMu.Lock()
					s.compOnline[deviceID] = time.Now()
					s.compMu.Unlock()
					_ = conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
					if err := websocket.JSON.Send(conn, wsMsg{Type: "ping"}); err != nil {
						return
					}
				case <-done:
					return
				}
			}
		}()

		s.compMu.Lock()
		q := append([]compCommand{}, s.compQueues[deviceID]...)
		s.compQueues[deviceID] = nil
		s.compMu.Unlock()
		for _, c := range q {
			out <- wsMsg{Type: "command", ID: c.ID, Command: c.Command}
		}

		go func() {
			for {
				select {
				case <-done:
					return
				case <-time.After(500 * time.Millisecond):
					s.compMu.Lock()
					qq := append([]compCommand{}, s.compQueues[deviceID]...)
					if len(qq) > 0 {
						s.compQueues[deviceID] = nil
					}
					s.compOnline[deviceID] = time.Now()
					s.compMu.Unlock()
					for _, c := range qq {
						out <- wsMsg{Type: "command", ID: c.ID, Command: c.Command}
					}
				}
			}
		}()

		for {
			_ = conn.SetDeadline(time.Now().Add(120 * time.Second))
			var msg wsMsg
			if err := websocket.JSON.Receive(conn, &msg); err != nil {
				close(done)
				return
			}
			s.compMu.Lock()
			s.compOnline[deviceID] = time.Now()
			s.compMu.Unlock()
			switch msg.Type {
			case "pong", "ping":
				// keepalive
			case "result":
				s.compMu.Lock()
				ch, ok := s.compPending[msg.ID]
				if ok {
					delete(s.compPending, msg.ID)
				}
				s.compMu.Unlock()
				if ok {
					o := msg.Output
					if len(o) > 50000 {
						o = o[:50000]
					}
					ch <- compResult{Output: o, ExitCode: msg.ExitCode}
				}
			}
		}
	}).ServeHTTP(w, r)
}
func init() { _ = json.Marshal }
