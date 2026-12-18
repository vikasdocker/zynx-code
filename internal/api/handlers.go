package api

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"zynx-go/internal/auth"
	"zynx-go/internal/store"
)

var emailRe = regexp.MustCompile(`@`)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { s.errJSON(w, 405, "Method not allowed"); return }
	s.json(w, 200, map[string]any{"ok": true})
}
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { s.errJSON(w, 405, "Method not allowed"); return }
	s.json(w, 200, map[string]any{"name": s.cfg.SiteName, "model": s.cfg.ChatModel, "googleAuth": s.cfg.GoogleClientID != "" && s.cfg.GoogleClientSecret != ""})
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { s.errJSON(w, 405, "Method not allowed"); return }
	if s.limitOr429(w, r, "register", 5, 10*time.Minute) { return }
	var body struct{ Name, Email, Password string }
	if err := readJSON(r, &body); err != nil { s.errJSON(w, 400, "Invalid JSON"); return }
	name := strings.TrimSpace(body.Name); if len(name) > 60 { name = name[:60] }
	email := strings.ToLower(strings.TrimSpace(body.Email)); if len(email) > 120 { email = email[:120] }
	password := body.Password
	if name == "" || email == "" || !emailRe.MatchString(email) { s.errJSON(w, 400, "Valid name and email required"); return }
	if len(password) < 6 { s.errJSON(w, 400, "Password must be at least 6 characters"); return }
	pwHash, err := auth.HashPassword(password); if err != nil { s.errJSON(w, 500, "Server error"); return }
	id, _ := auth.UID("usr")
	token, _ := auth.NewSessionToken()
	now := store.NowISOms()
	user := store.User{ID:id, Name:name, Email:email, Password:pwHash, CreatedAt:now}
	err = s.store.Update(func(db *store.DB) error {
		for _, u := range db.Users { if u.Email == email { return fmt.Errorf("conflict") } }
		db.Users = append(db.Users, user)
		db.Sessions = append(db.Sessions, store.Session{Token: token, UserID: id, CreatedAt: now})
		return nil
	})
	if err != nil { if err.Error()=="conflict" { s.errJSON(w,409,"Email already registered"); return }; s.errJSON(w,500,"Server error"); return }
	s.json(w, 200, map[string]any{"user": sanitizeUser(&user)}, map[string]string{"Set-Cookie": s.setSessionCookie(token)})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { s.errJSON(w, 405, "Method not allowed"); return }
	if s.limitOr429(w, r, "login", 10, 10*time.Minute) { return }
	var body struct{ Email, Password string }
	if err := readJSON(r, &body); err != nil { s.errJSON(w, 400, "Invalid JSON"); return }
	email := strings.ToLower(strings.TrimSpace(body.Email))
	password := body.Password
	if email != "" {
		ok, retry := s.rl.Hit("login-email:"+email, 10, 15*time.Minute)
		if !ok { s.json(w,429,map[string]any{"error":"Too many login attempts. Please try again later."}, map[string]string{"Retry-After": fmt.Sprintf("%d", retry)}); return }
	}
	var found *store.User
	s.store.View(func(db *store.DB) { for i := range db.Users { if db.Users[i].Email == email { u := db.Users[i]; found=&u; break } } })
	if found == nil || !auth.VerifyPassword(password, found.Password) { s.errJSON(w,401,"Invalid email or password"); return }
	token, _ := auth.NewSessionToken(); now := store.NowISOms()
	_ = s.store.Update(func(db *store.DB) error { db.Sessions = append(db.Sessions, store.Session{Token: token, UserID: found.ID, CreatedAt: now}); return nil })
	s.json(w,200,map[string]any{"user": sanitizeUser(found)}, map[string]string{"Set-Cookie": s.setSessionCookie(token)})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { s.errJSON(w, 405, "Method not allowed"); return }
	user, sess := s.getUser(r)
	if user != nil && sess != nil {
		now := store.NowISOms(); token := sess.Token
		_ = s.store.Update(func(db *store.DB) error { for i := range db.Sessions { if db.Sessions[i].Token == token { db.Sessions[i].RevokedAt = now } } ; return nil })
	}
	s.json(w,200,map[string]any{"ok":true}, map[string]string{"Set-Cookie": s.clearSessionCookie()})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { s.errJSON(w, 405, "Method not allowed"); return }
	u, _ := s.getUser(r)
	if u == nil { s.json(w,200,map[string]any{"user":nil}); return }
	s.json(w,200,map[string]any{"user": sanitizeUser(u)})
}

func (s *Server) handleChats(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		u := s.authRequired(w,r); if u==nil { return }
		var chats []store.Chat
		s.store.View(func(db *store.DB){ for _,c := range db.Chats { if c.UserID==u.ID { chats = append(chats,c) } } })
		sort.Slice(chats, func(i,j int) bool { ai,aj:=chats[i].UpdatedAt,chats[j].UpdatedAt; if ai=="" { ai=chats[i].CreatedAt }; if aj=="" { aj=chats[j].CreatedAt }; return ai>aj })
		out := make([]map[string]any,0,len(chats)); for i := range chats { out=append(out, sanitizeChat(&chats[i])) }
		s.json(w,200,map[string]any{"chats":out})
	case http.MethodPost:
		if s.limitOr429(w,r,"create-chat",30,time.Minute) { return }
		u := s.authRequired(w,r); if u==nil { return }
		var body struct{ Title string }
		_ = readJSON(r,&body)
		title := strings.TrimSpace(body.Title); if title=="" { title = "New chat" }; if len(title)>80 { title=title[:80] }
		id,_ := auth.UID("chat"); now := store.NowISOms()
		chatRec := store.Chat{ID:id, UserID:u.ID, Title:title, Messages:[]store.Message{}, CreatedAt:now, UpdatedAt:now}
		err := s.store.Update(func(db *store.DB) error {
			count:=0; for _,c:=range db.Chats { if c.UserID==u.ID { count++ } }
			if count>=200 { return fmt.Errorf("limit") }
			db.Chats = append(db.Chats, chatRec); return nil
		})
		if err != nil { s.errJSON(w,400,"Chat limit reached. Please delete some old chats."); return }
		s.json(w,200,map[string]any{"chat": sanitizeChat(&chatRec)})
	default:
		s.errJSON(w,405,"Method not allowed")
	}
}

func (s *Server) handleImportChats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost { s.errJSON(w,405,"Method not allowed"); return }
	if s.limitOr429(w,r,"import-chats",10,time.Minute) { return }
	u := s.authRequired(w,r); if u==nil { return }
	var body struct{ Chats []struct{ Title string; Messages []struct{ Role, Content string } } }
	if err := readJSON(r,&body); err != nil { s.errJSON(w,400,"Invalid JSON"); return }
	items := body.Chats; if len(items)>20 { items = items[:20] }
	imported := 0
	_ = s.store.Update(func(db *store.DB) error {
		existing := 0; for _,c := range db.Chats { if c.UserID==u.ID { existing++ } }
		for _, it := range items {
			if existing+imported >= 200 { break }
			msgs := []store.Message{}
			mm := it.Messages
			if len(mm) > 100 { mm = mm[len(mm)-100:] }
			for _, m := range mm {
				role := "user"; if m.Role=="assistant" { role = "assistant" }
				content := m.Content; if len(content)>8000 { content = content[:8000] }
				if strings.TrimSpace(content)=="" { continue }
				msgs = append(msgs, store.Message{Role:role, Content:content, At: store.NowISOms()})
			}
			if len(msgs)==0 { continue }
			id,_ := auth.UID("chat"); now := store.NowISOms()
			title := it.Title; if title=="" { title = "Imported chat" }; if len(title)>80 { title = title[:80] }
			db.Chats = append(db.Chats, store.Chat{ID:id, UserID:u.ID, Title:title, Messages:msgs, CreatedAt:now, UpdatedAt:now})
			imported++
		}
		return nil
	})
	s.json(w,200,map[string]any{"imported": imported})
}

func (s *Server) handleChatByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/api/chats/")
	if id == "" || strings.Contains(id,"/") { s.errJSON(w,404,"Not found"); return }
	u := s.authRequired(w,r); if u==nil { return }
	switch r.Method {
	case http.MethodGet:
		var found *store.Chat
		s.store.View(func(db *store.DB){ for i:=range db.Chats { if db.Chats[i].ID==id && db.Chats[i].UserID==u.ID { c:=db.Chats[i]; found=&c; break } } })
		if found==nil { s.errJSON(w,404,"Not found"); return }
		msgs := found.Messages; if msgs==nil { msgs=[]store.Message{} }
		out := sanitizeChat(found); out["messages"]=msgs
		s.json(w,200,map[string]any{"chat":out})
	case http.MethodPatch:
		var body struct{ Title string }
		_ = readJSON(r,&body)
		found := false
		_ = s.store.Update(func(db *store.DB) error {
			for i:=range db.Chats { if db.Chats[i].ID==id && db.Chats[i].UserID==u.ID {
				if strings.TrimSpace(body.Title)!="" { t:=strings.TrimSpace(body.Title); if len(t)>80 { t=t[:80] }; db.Chats[i].Title=t }
				db.Chats[i].UpdatedAt = store.NowISOms(); found=true; return nil
			}}
			return nil
		})
		if !found { s.errJSON(w,404,"Not found"); return }
		// return sanitized
		var c *store.Chat; s.store.View(func(db *store.DB){ for i:=range db.Chats { if db.Chats[i].ID==id { cc:=db.Chats[i]; c=&cc; break } } })
		if c==nil { s.errJSON(w,404,"Not found"); return }
		s.json(w,200,map[string]any{"chat": sanitizeChat(c)})
	case http.MethodDelete:
		deleted := false
		_ = s.store.Update(func(db *store.DB) error {
			n := make([]store.Chat,0,len(db.Chats))
			for _,c := range db.Chats { if c.ID==id && c.UserID==u.ID { deleted=true; continue }; n=append(n,c) }
			db.Chats=n; return nil
		})
		if !deleted { s.errJSON(w,404,"Not found"); return }
		s.json(w,200,map[string]any{"ok":true})
	default:
		s.errJSON(w,405,"Method not allowed")
	}
}
