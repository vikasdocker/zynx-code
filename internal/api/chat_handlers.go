package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"zynx-go/internal/auth"
	"zynx-go/internal/chat"
	"zynx-go/internal/store"
)

func nilIfNeg(v int64) any { if v < 0 { return nil }; return v }
func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { s.errJSON(w, 405, "Method not allowed"); return }
	if s.limitOr429(w, r, "chat-ip", 40, time.Minute) { return }
	var body struct {
		Messages     []chat.Message `json:"messages"`
		ChatID       string         `json:"chatId"`
		SignedIn     bool           `json:"signedIn"`
		ClientTurnID string         `json:"clientTurnId"`
		Temperature  *float64       `json:"temperature"`
	}
	if err := readJSON(r, &body); err != nil { s.errJSON(w, 400, err.Error()); return }
	if body.Messages == nil { s.errJSON(w, 400, "Invalid message."); return }
	u, _ := s.getUser(r)
	if body.SignedIn && u == nil { s.errJSON(w, 401, "Your session expired. Sign in to continue."); return }
	if u != nil {
		if s.limitOr429(w, r, "chat-user:"+u.ID, 20, time.Minute) { return }
	} else {
		if s.limitOr429(w, r, "chat-guest", 10, time.Minute) { return }
	}
	if len(body.Messages) == 0 { s.errJSON(w, 400, "messages required"); return }
	if len(body.Messages) > 40 { s.errJSON(w, 400, "Too many messages in request"); return }
	clean := []chat.Message{}
	start := 0
	if len(body.Messages) > 30 { start = len(body.Messages) - 30 }
	for _, m := range body.Messages[start:] {
		role := "user"
		if m.Role == "assistant" { role = "assistant" }
		content := m.Content
		if len(content) > 8000 { content = content[:8000] }
		if strings.TrimSpace(content) == "" { continue }
		clean = append(clean, chat.Message{Role: role, Content: content})
	}
	if len(clean) == 0 { s.errJSON(w, 400, "No valid messages"); return }
	var lastUser *chat.Message
	for i := len(clean) - 1; i >= 0; i-- { if clean[i].Role == "user" { lu := clean[i]; lastUser = &lu; break } }
	if lastUser == nil || len(lastUser.Content) > 8000 { s.errJSON(w, 400, "Invalid message"); return }
	turnID := ""
	if u != nil && len(body.ClientTurnID) == 36 { turnID = body.ClientTurnID }
	ukind := "guest"
	key := "ip:" + clientIP(r)
	if u != nil { ukind = "user"; key = "user:" + u.ID }
	var chatRec *store.Chat
	previous := false
	if u != nil {
		s.store.View(func(db *store.DB) {
			if body.ChatID != "" {
				for i := range db.Chats { if db.Chats[i].ID == body.ChatID && db.Chats[i].UserID == u.ID { c := db.Chats[i]; chatRec = &c; return } }
			}
			if turnID != "" && chatRec == nil {
				for i := range db.Chats { if db.Chats[i].UserID == u.ID { for _, m := range db.Chats[i].Messages { if m.ClientTurnID == turnID { c := db.Chats[i]; chatRec = &c; return } } } }
			}
		})
		if turnID != "" && chatRec != nil {
			var prev, last *store.Message
			for i := range chatRec.Messages { m := chatRec.Messages[i]; if m.Role == "user" && m.ClientTurnID == turnID { mm := m; prev = &mm }; if m.Role == "user" { mm := m; last = &mm } }
			if prev != nil && (last == nil || last.ClientTurnID != prev.ClientTurnID || prev.TurnComplete) { s.errJSON(w, 409, "This turn already has an answer. Open the chat history to view it."); return }
			if prev != nil { previous = true }
		}
	}
	if !previous {
		ok, snap := s.chargeUsage(key, ukind, messageUnits(clean))
		if !ok { s.json(w, 429, usageErrorPayload(snap), map[string]string{"Retry-After": fmt.Sprintf("%v", snap["resetSessionIn"])}); return }
	}
	chatID := ""
	if u != nil {
		now := store.NowISOms()
		_ = s.store.Update(func(db *store.DB) error {
			var c *store.Chat
			for i := range db.Chats { if chatRec != nil && db.Chats[i].ID == chatRec.ID && db.Chats[i].UserID == u.ID { c = &db.Chats[i]; break } }
			if c == nil { id, _ := auth.UID("chat"); nc := store.Chat{ID: id, UserID: u.ID, Title: "New chat", Messages: []store.Message{}, CreatedAt: now, UpdatedAt: now}; db.Chats = append(db.Chats, nc); c = &db.Chats[len(db.Chats)-1] }
			if previous && turnID != "" {
				nm := []store.Message{}
				for _, m := range c.Messages {
					if m.Role == "user" && m.ClientTurnID == turnID { m.Content = lastUser.Content; nm = append(nm, m); continue }
					if m.Role == "assistant" && m.ClientTurnID == turnID { continue }
					nm = append(nm, m)
				}
				c.Messages = nm
			} else {
				msg := store.Message{Role: "user", Content: lastUser.Content, At: now}
				if turnID != "" { msg.ClientTurnID = turnID }
				c.Messages = append(c.Messages, msg)
			}
			userCount := 0
			for _, m := range c.Messages { if m.Role == "user" { userCount++ } }
			if userCount == 1 { t := strings.Join(strings.Fields(strings.TrimSpace(lastUser.Content)), " "); if len(t) > 42 { t = t[:42] }; if t == "" { t = "New chat" }; c.Title = t }
			c.UpdatedAt = now
			chatID = c.ID
			return nil
		})
	}
	temp := 0.7
	if body.Temperature != nil { t := *body.Temperature; if t < 0 { t = 0 }; if t > 1.2 { t = 1.2 }; temp = t }
	cid := chatID
	var after func(string) map[string]any
	if u != nil && chatID != "" {
		// signed-in web chats get a Files project: tell the model how to name files,
		// then save the files it writes once the reply is complete
		clean = append([]chat.Message{{Role: "system", Content: s.filesPrompt(u, chatID)}}, clean...)
		user := u
		after = func(reply string) map[string]any { return s.autoSaveReply(user, chatID, reply) }
	}
	s.relayChat(w, r, clean, temp, &cid, turnID, false, after)
}
func (s *Server) relayChat(w http.ResponseWriter, r *http.Request, messages []chat.Message, temperature float64, chatID *string, turnID string, retry bool, after func(string) map[string]any) {
	ctx := r.Context()
	progress := r.Header.Get("X-Zynx-Progress") == "1"
	requestID := r.Header.Get("cf-ray")
	if requestID == "" { b := make([]byte, 16); _, _ = rand.Read(b); requestID = hex.EncodeToString(b) }
	w.Header().Set("X-Zynx-Request-Id", requestID)
	flusher, canFlush := w.(http.Flusher)
	s.secHeaders(w)
	startedSSE := false
	assistant := ""
	firstTextMs := int64(-1)
	startedAt := time.Now()
	writeEvent := func(ev any) error {
		if !startedSSE {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache, no-transform")
			w.Header().Set("X-Accel-Buffering", "no")
			w.WriteHeader(200)
			startedSSE = true
		}
		b, _ := json.Marshal(ev)
		_, err := fmt.Fprintf(w, "data: %s\n\n", b)
		if canFlush { flusher.Flush() }
		return err
	}
	if progress {
		_ = writeEvent(map[string]any{"type": "progress", "stage": "waiting"})
		if chatID != nil && *chatID != "" {
			title := "New chat"; id := *chatID
			s.store.View(func(db *store.DB) { for i := range db.Chats { if db.Chats[i].ID == id { title = db.Chats[i].Title; break } } })
			_ = writeEvent(map[string]any{"type": "chat_meta", "chatId": id, "title": title})
		}
	}
	task := "chat"
	if strings.HasPrefix(r.URL.Path, "/api/cli/") { task = "code" }
	models := []string{s.cfg.ChatModel, s.cfg.ChatFallbackModel}
	err := chat.StreamUpstream(ctx, s.cfg.UpstreamURL, s.cfg.APIKey, models, messages, temperature, task, func(ev chat.UpstreamEvent) error {
		if choices, ok := ev["choices"].([]any); ok && len(choices) > 0 {
			if ch, ok := choices[0].(map[string]any); ok {
				if delta, ok := ch["delta"].(map[string]any); ok {
					if txt, ok := delta["content"].(string); ok && txt != "" { if firstTextMs < 0 { firstTextMs = time.Since(startedAt).Milliseconds() }; assistant += txt }
				}
			}
		}
		return writeEvent(ev)
	}, func() error { if progress { return writeEvent(map[string]any{"type": "progress", "stage": "fallback"}) }; return nil }, func(info map[string]any) { info["event"] = "chat_upstream"; info["requestId"] = requestID; b, _ := json.Marshal(info); fmt.Println(string(b)) })

	result := "completed"
	if ctx.Err() != nil { if firstTextMs < 0 { result = "left_before_reply" } else { result = "stopped_after_reply" } } else if err != nil { result = "failed" }
	surface := "web"; if strings.HasPrefix(r.URL.Path, "/api/cli/") { surface = "desktop" }
	turnLog := map[string]any{"event": "chat_turn", "requestId": requestID, "surface": surface, "retry": retry || r.Header.Get("X-Zynx-Retry") == "1", "firstTextMs": nilIfNeg(firstTextMs), "elapsedMs": time.Since(startedAt).Milliseconds(), "result": result}
	lb, _ := json.Marshal(turnLog); fmt.Println(string(lb))

	if chatID != nil && *chatID != "" && assistant != "" {
		id := *chatID
		_ = s.store.Update(func(db *store.DB) error {
			for i := range db.Chats {
				if db.Chats[i].ID != id { continue }
				if turnID != "" { for j := range db.Chats[i].Messages { if db.Chats[i].Messages[j].Role == "user" && db.Chats[i].Messages[j].ClientTurnID == turnID { db.Chats[i].Messages[j].TurnComplete = (err == nil && ctx.Err() == nil) } } }
				msg := store.Message{Role: "assistant", Content: assistant, At: store.NowISOms()}
				if turnID != "" { msg.ClientTurnID = turnID }
				inserted := false
				if turnID != "" { for j := range db.Chats[i].Messages { if db.Chats[i].Messages[j].Role == "user" && db.Chats[i].Messages[j].ClientTurnID == turnID { pos := j + 1; nm := append([]store.Message{}, db.Chats[i].Messages[:pos]...); nm = append(nm, msg); nm = append(nm, db.Chats[i].Messages[pos:]...); db.Chats[i].Messages = nm; inserted = true; break } } }
				if !inserted { db.Chats[i].Messages = append(db.Chats[i].Messages, msg) }
				db.Chats[i].UpdatedAt = store.NowISOms()
				break
			}
			return nil
		})
	}
	if ctx.Err() != nil { return }
	if err != nil {
		timeout := false
		if ue, ok := err.(*chat.UpErr); ok { timeout = ue.Code == "first_token_timeout" || ue.Code == "stream_idle_timeout" }
		msg := "The AI service is temporarily unavailable. Please try again."
		if timeout { msg = "The AI service took too long to respond. Please try again." }
		code := "upstream_error"
		if ue, ok := err.(*chat.UpErr); ok && ue.Code != "" { code = ue.Code }
		if !startedSSE {
			if progress {
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				w.Header().Set("Cache-Control", "no-cache, no-transform")
				w.Header().Set("X-Accel-Buffering", "no")
				w.WriteHeader(200)
				fmt.Fprintf(w, "data: %s\n\n", mustJSON(map[string]any{"type": "error", "error": msg, "requestId": requestID, "code": code}))
				fmt.Fprint(w, "data: [DONE]\n\n")
				if canFlush { flusher.Flush() }
				return
			}
			status := 503
			if timeout { status = 504 }
			s.json(w, status, map[string]any{"error": msg, "requestId": requestID, "code": code}, map[string]string{"Retry-After": "2"})
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", mustJSON(map[string]any{"type": "error", "error": msg, "requestId": requestID, "code": code}))
		fmt.Fprint(w, "data: [DONE]\n\n")
		if canFlush { flusher.Flush() }
		return
	}
	if chatID != nil && *chatID != "" && !progress {
		title := "New chat"; id := *chatID
		s.store.View(func(db *store.DB) { for i := range db.Chats { if db.Chats[i].ID == id { title = db.Chats[i].Title; break } } })
		fmt.Fprintf(w, "data: %s\n\n", mustJSON(map[string]any{"type": "chat_meta", "chatId": *chatID, "title": title}))
	}
	if after != nil && assistant != "" {
		if ev := after(assistant); ev != nil { _ = writeEvent(ev) }
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	if canFlush { flusher.Flush() }
}
