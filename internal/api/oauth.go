package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"zynx-go/internal/auth"
	"zynx-go/internal/store"
)

func randHex(n int) string { b := make([]byte,n); _,_ = rand.Read(b); return hex.EncodeToString(b) }

func (s *Server) oauthCleanup() {
	s.oauthMu.Lock(); defer s.oauthMu.Unlock()
	now := time.Now().UnixMilli()
	for k,v := range s.oauth { if v < now { delete(s.oauth,k) } }
}
func (s *Server) makeState() string {
	st := randHex(24)
	s.oauthMu.Lock(); s.oauth[st] = time.Now().Add(10*time.Minute).UnixMilli(); s.oauthMu.Unlock()
	s.oauthCleanup()
	return st
}
func (s *Server) consumeState(state string) bool {
	s.oauthMu.Lock(); defer s.oauthMu.Unlock()
	exp, ok := s.oauth[state]
	if !ok { return false }
	delete(s.oauth,state)
	return exp >= time.Now().UnixMilli()
}

func (s *Server) handleGoogleAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { s.errJSON(w,405,"Method not allowed"); return }
	if s.limitOr429(w,r,"google-auth",20,10*time.Minute) { return }
	if s.cfg.GoogleClientID=="" || s.cfg.GoogleClientSecret=="" { s.errJSON(w,503,"Google sign-in is not configured"); return }
	state := s.makeState()
	u, _ := url.Parse("https://accounts.google.com/o/oauth2/v2/auth")
	q := u.Query()
	q.Set("client_id", s.cfg.GoogleClientID)
	q.Set("redirect_uri", s.cfg.GoogleRedirectURI)
	q.Set("response_type", "code")
	q.Set("scope", "openid email profile")
	q.Set("state", state)
	q.Set("prompt", "select_account")
	u.RawQuery = q.Encode()
	http.SetCookie(w, &http.Cookie{Name:"zynx_oauth_state", Value:state, HttpOnly:true, Path:"/", SameSite:http.SameSiteLaxMode, MaxAge:600, Secure:true})
	http.Redirect(w,r,u.String(),302)
}

func (s *Server) handleGoogleCallback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet { s.errJSON(w,405,"Method not allowed"); return }
	if s.limitOr429(w,r,"google-callback",30,10*time.Minute) { return }
	fail := func(msg string){
		http.SetCookie(w, &http.Cookie{Name:"zynx_oauth_state", Value:"", HttpOnly:true, Path:"/", MaxAge:-1, SameSite:http.SameSiteLaxMode, Secure:true})
		http.Redirect(w,r,"/?auth_error="+url.QueryEscape(msg),302)
	}
	if s.cfg.GoogleClientID=="" || s.cfg.GoogleClientSecret=="" { http.Redirect(w,r,"/",302); return }
	q := r.URL.Query()
	if q.Get("error") != "" { fail("Google sign-in was cancelled."); return }
	code := q.Get("code")
	state := q.Get("state")
	cookieState := ""
	if c,err := r.Cookie("zynx_oauth_state"); err==nil { cookieState=c.Value }
	okState := state != "" && (s.consumeState(state) || state == cookieState)
	if code == "" || !okState { fail("Google sign-in failed (invalid state). Please try again."); return }

	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", s.cfg.GoogleClientID)
	form.Set("client_secret", s.cfg.GoogleClientSecret)
	form.Set("redirect_uri", s.cfg.GoogleRedirectURI)
	form.Set("grant_type", "authorization_code")
	resp, err := http.PostForm("https://oauth2.googleapis.com/token", form)
	if err != nil { fail("Google sign-in failed. Please try again."); return }
	b, _ := io.ReadAll(resp.Body); resp.Body.Close()
	var tok map[string]any; _ = json.Unmarshal(b,&tok)
	accessToken, _ := tok["access_token"].(string)
	if accessToken == "" {
		msg := "Could not get Google token."
		if e,ok := tok["error_description"].(string); ok && e!="" { msg=e } else if e,ok := tok["error"].(string); ok && e!="" { msg=e }
		fail("Google sign-in failed: "+msg); return
	}
	req2,_ := http.NewRequest("GET","https://openidconnect.googleapis.com/v1/userinfo",nil)
	req2.Header.Set("Authorization","Bearer "+accessToken)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil { fail("Google sign-in failed. Please try again."); return }
	b2,_ := io.ReadAll(resp2.Body); resp2.Body.Close()
	var profile map[string]any; _ = json.Unmarshal(b2,&profile)
	email, _ := profile["email"].(string); email = strings.ToLower(strings.TrimSpace(email))
	verified, _ := profile["email_verified"].(bool)
	name, _ := profile["name"].(string); if strings.TrimSpace(name)=="" { if g,ok:=profile["given_name"].(string); ok { name=g } }
	if strings.TrimSpace(name)=="" { parts:=strings.SplitN(email,"@",2); if len(parts)>0 { name=parts[0] } else { name="User" } }
	name = strings.TrimSpace(name); if len(name)>60 { name=name[:60] }
	googleID, _ := profile["sub"].(string); googleID=strings.TrimSpace(googleID)
	picture, _ := profile["picture"].(string)
	if email=="" || googleID=="" { fail("Google account did not return an email."); return }
	if !verified { fail("Google email is not verified."); return }

	now := store.NowISOms()
	tokenStr, _ := auth.NewSessionToken()
	_ = s.store.Update(func(db *store.DB) error {
		var user *store.User
		for i:=range db.Users { if db.Users[i].GoogleID==googleID { user=&db.Users[i]; break } }
		if user==nil { for i:=range db.Users { if db.Users[i].Email==email { user=&db.Users[i]; break } } }
		if user==nil {
			id,_ := auth.UID("usr")
			db.Users = append(db.Users, store.User{ID:id, Name:name, Email:email, Password:"", GoogleID:googleID, Picture:picture, CreatedAt:now, Provider:"google"})
		} else {
			if user.GoogleID=="" { user.GoogleID = googleID }
			if user.Name=="" { user.Name = name }
			if picture!="" { user.Picture = picture }
			user.UpdatedAt = now
		}
		db.Sessions = append(db.Sessions, store.Session{Token:tokenStr, UserID: func() string { if user!=nil { return user.ID }; for i:=range db.Users { if db.Users[i].GoogleID==googleID { return db.Users[i].ID } }; return "" }(), CreatedAt:now})
		// fix session userID if new user
		if user==nil { for i:=range db.Users { if db.Users[i].GoogleID==googleID { db.Sessions[len(db.Sessions)-1].UserID = db.Users[i].ID; break } } }
		return nil
	})
	http.SetCookie(w, &http.Cookie{Name:"zynx_session", Value:tokenStr, HttpOnly:true, Path:"/", SameSite:http.SameSiteLaxMode, MaxAge:60*60*24*30, Secure: strings.HasPrefix(s.cfg.BaseURL,"https://")})
	http.SetCookie(w, &http.Cookie{Name:"zynx_oauth_state", Value:"", HttpOnly:true, Path:"/", MaxAge:-1, SameSite:http.SameSiteLaxMode, Secure:true})
	http.Redirect(w,r,"/",302)
}
