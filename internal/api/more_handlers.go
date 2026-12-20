package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"zynx-go/internal/auth"
	"zynx-go/internal/chat"
	"zynx-go/internal/store"
)

func (s *Server) getAPIUser(r *http.Request) (*store.User, *store.APIToken) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(strings.ToLower(h), "bearer ") { return nil,nil }
	token := strings.TrimSpace(h[7:])
	if !strings.HasPrefix(token, "zynx_") { return nil,nil }
	hash := auth.HashToken(token)
	var user *store.User; var tok *store.APIToken
	s.store.View(func(db *store.DB){
		for i:=range db.APITokens { if db.APITokens[i].TokenHash==hash && db.APITokens[i].RevokedAt=="" { t:=db.APITokens[i]; tok=&t; for j:=range db.Users { if db.Users[j].ID==t.UserID { u:=db.Users[j]; user=&u; return } } } }
	})
	return user,tok
}

func (s *Server) handleCliMe(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodGet { s.errJSON(w,405,"Method not allowed"); return }
	u,_ := s.getAPIUser(r)
	if u==nil { s.errJSON(w,401,"Invalid or missing API token"); return }
	s.json(w,200,map[string]any{"user":sanitizeUser(u)})
}

func (s *Server) handleUsage(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodGet { s.errJSON(w,405,"Method not allowed"); return }
	u,_ := s.getUser(r)
	kind := "guest"
	key := "ip:" + clientIP(r)
	if u!=nil { kind="user"; key="user:"+u.ID } else { au,_ := s.getAPIUser(r); if au!=nil { u=au; kind="user"; key="user:"+u.ID } }
	snap := s.usageSnapshot(key, kind)
	s.json(w,200,snap)
}

func (s *Server) usageLimits(kind string) (int,int) {
	if kind=="user" { return s.cfg.LimitUserSession, s.cfg.LimitUserWeek }
	return s.cfg.LimitGuestSession, s.cfg.LimitGuestWeek
}
const sessionMS = int64(5*60*60*1000)
const weekMS = int64(7*24*60*60*1000)

func (s *Server) usageSnapshot(key, kind string) map[string]any {
	sessLim, weekLim := s.usageLimits(kind)
	nowMs := time.Now().UnixMilli()
	var snap map[string]any
	_ = s.store.Update(func(db *store.DB) error {
		u := db.Usage[key]
		if u==nil { u=&store.Usage{SessionStart:nowMs, SessionUnits:0, WeekStart:nowMs, WeekUnits:0}; db.Usage[key]=u }
		if nowMs-u.SessionStart >= sessionMS { u.SessionStart=nowMs; u.SessionUnits=0 }
		if nowMs-u.WeekStart >= weekMS { u.WeekStart=nowMs; u.WeekUnits=0 }
		sessionLeft := sessLim-u.SessionUnits; if sessionLeft<0 { sessionLeft=0 }
		weekLeft := weekLim-u.WeekUnits; if weekLeft<0 { weekLeft=0 }
		resetSession := (u.SessionStart+sessionMS-nowMs)/1000; if resetSession<0 { resetSession=0 }
		resetWeek := (u.WeekStart+weekMS-nowMs)/1000; if resetWeek<0 { resetWeek=0 }
		snap = map[string]any{"limit": map[string]any{"session":sessLim,"week":weekLim}, "sessionLeft":sessionLeft, "weekLeft":weekLeft, "resetSessionIn":resetSession, "resetWeekIn":resetWeek}
		return nil
	})
	return snap
}
func (s *Server) chargeUsage(key, kind string, units int) (ok bool, snap map[string]any) {
	sessLim, weekLim := s.usageLimits(kind)
	nowMs := time.Now().UnixMilli()
	_ = s.store.Update(func(db *store.DB) error {
		u := db.Usage[key]
		if u==nil { u=&store.Usage{SessionStart:nowMs, SessionUnits:0, WeekStart:nowMs, WeekUnits:0}; db.Usage[key]=u }
		if nowMs-u.SessionStart >= sessionMS { u.SessionStart=nowMs; u.SessionUnits=0 }
		if nowMs-u.WeekStart >= weekMS { u.WeekStart=nowMs; u.WeekUnits=0 }
		sessionLeft := sessLim-u.SessionUnits; if sessionLeft<0 { sessionLeft=0 }
		weekLeft := weekLim-u.WeekUnits; if weekLeft<0 { weekLeft=0 }
		resetSession := (u.SessionStart+sessionMS-nowMs)/1000; if resetSession<0 { resetSession=0 }
		resetWeek := (u.WeekStart+weekMS-nowMs)/1000; if resetWeek<0 { resetWeek=0 }
		snap = map[string]any{"limit": map[string]any{"session":sessLim,"week":weekLim}, "sessionLeft":sessionLeft, "weekLeft":weekLeft, "resetSessionIn":resetSession, "resetWeekIn":resetWeek}
		if units > sessionLeft || units > weekLeft { ok=false; return nil }
		u.SessionUnits += units; u.WeekUnits += units
		sessionLeft = sessLim-u.SessionUnits; if sessionLeft<0 { sessionLeft=0 }
		weekLeft = weekLim-u.WeekUnits; if weekLeft<0 { weekLeft=0 }
		snap["sessionLeft"]=sessionLeft; snap["weekLeft"]=weekLeft
		ok=true; return nil
	})
	return
}
func usageErrorPayload(snap map[string]any) map[string]any {
	reset := 1
	if m,ok := snap["resetSessionIn"].(int64); ok { reset = int(m/60); if reset<1 { reset=1 } }
	lim := snap["limit"].(map[string]any)
	return map[string]any{"error": fmt.Sprintf("Free usage limit reached (%v messages per 5 hours, %v per week). Try again in about %d min, or log in for a higher limit.", lim["session"], lim["week"], reset), "usage": snap}
}
func messageUnits(msgs []chat.Message) int { chars:=0; for _,m:=range msgs { chars += len(m.Content) }; u := (chars+3999)/4000; if u<1 { u=1 }; return u }

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		u := s.authRequired(w,r); if u==nil { return }
		type tokOut struct{ ID string `json:"id"`; Name string `json:"name"`; Prefix string `json:"prefix"`; CreatedAt string `json:"createdAt"`; LastUsedAt *string `json:"lastUsedAt"` }
		out := []tokOut{}
		s.store.View(func(db *store.DB){ for _,t:=range db.APITokens { if t.UserID==u.ID && t.RevokedAt=="" { var lu *string; if t.LastUsedAt!="" { v:=t.LastUsedAt; lu=&v }; out=append(out, tokOut{ID:t.ID,Name:t.Name,Prefix:t.Prefix,CreatedAt:t.CreatedAt,LastUsedAt:lu}) } } })
		s.json(w,200,map[string]any{"tokens":out})
	case http.MethodPost:
		if s.limitOr429(w,r,"create-token",10,10*time.Minute) { return }
		u := s.authRequired(w,r); if u==nil { return }
		var body struct{ Name string }
		_ = readJSON(r,&body)
		name := strings.TrimSpace(body.Name); if name=="" { name="CLI token" }; if len(name)>40 { name=name[:40] }
		active := 0
		s.store.View(func(db *store.DB){ for _,t:=range db.APITokens { if t.UserID==u.ID && t.RevokedAt=="" { active++ } } })
		if active>=10 { s.errJSON(w,400,"Too many active tokens. Revoke one first."); return }
		token, hash, prefix, err := auth.NewAPIToken(); if err!=nil { s.errJSON(w,500,"Server error"); return }
		id,_ := auth.UID("tok"); now := store.NowISOms()
		_ = s.store.Update(func(db *store.DB) error { db.APITokens = append(db.APITokens, store.APIToken{ID:id,UserID:u.ID,Name:name,Prefix:prefix,TokenHash:hash,CreatedAt:now}); return nil })
		s.json(w,200,map[string]any{"token":token,"id":id,"name":name,"prefix":prefix})
	default:
		s.errJSON(w,405,"Method not allowed")
	}
}
func (s *Server) handleTokenByID(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodDelete { s.errJSON(w,405,"Method not allowed"); return }
	id := strings.TrimPrefix(r.URL.Path, "/api/tokens/")
	u := s.authRequired(w,r); if u==nil { return }
	found := false
	_ = s.store.Update(func(db *store.DB) error { for i:=range db.APITokens { if db.APITokens[i].ID==id && db.APITokens[i].UserID==u.ID && db.APITokens[i].RevokedAt=="" { db.APITokens[i].RevokedAt=store.NowISOms(); found=true; return nil } }; return nil })
	if !found { s.errJSON(w,404,"Not found"); return }
	s.json(w,200,map[string]any{"ok":true})
}

// ---------- chat (web) and cli/chat ----------
func (s *Server) handleCliChat(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodPost { s.errJSON(w,405,"Method not allowed"); return }
	u,tok := s.getAPIUser(r)
	if s.limitOr429(w,r,"cli-ip",60,time.Minute) { return }
	kind := "guest"
	key := "ip:" + clientIP(r)
	if u!=nil && tok!=nil {
		kind = "user"
		key = "user:"+u.ID
		if s.limitOr429(w,r,"cli-token:"+tok.ID,30,time.Minute) { return }
	} else {
		if s.limitOr429(w,r,"cli-guest",20,time.Minute) { return }
	}
	var body struct{ Messages []chat.Message `json:"messages"`; Temperature *float64 `json:"temperature"` }
	if err := readJSON(r,&body); err != nil { s.errJSON(w,400,err.Error()); return }
	if len(body.Messages)==0 { s.errJSON(w,400,"messages required"); return }
	if len(body.Messages)>80 { s.errJSON(w,400,"Too many messages in request"); return }
	clean := []chat.Message{}
	start := 0; if len(body.Messages)>60 { start=len(body.Messages)-60 }
	for _,m := range body.Messages[start:] { role:="user"; if m.Role=="assistant" { role="assistant" } else if m.Role=="system" { role="system" }; content:=m.Content; if len(content)>32000 { content=content[:32000] }; if strings.TrimSpace(content)=="" { continue }; clean=append(clean, chat.Message{Role:role,Content:content}) }
	if len(clean)==0 { s.errJSON(w,400,"No valid messages"); return }
	okCharge,snap := s.chargeUsage(key,kind, messageUnits(clean))
	if !okCharge { s.json(w,429,usageErrorPayload(snap), map[string]string{"Retry-After": fmt.Sprintf("%v", snap["resetSessionIn"])}); return }
	if tok!=nil { now := store.NowISOms(); tokenID:=tok.ID; _ = s.store.Update(func(db *store.DB) error { for i:=range db.APITokens { if db.APITokens[i].ID==tokenID { db.APITokens[i].LastUsedAt=now } }; return nil }) }
	temp := 0.3; if body.Temperature!=nil { t:=*body.Temperature; if t<0 { t=0 }; if t>1.2 { t=1.2 }; temp=t }
	s.relayChat(w,r,clean,temp,nil,"",false,nil)
}
