package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"zynx-go/internal/auth"
	"zynx-go/internal/store"
)

func (s *Server) companionIsOnline(deviceID string) bool {
	s.compMu.Lock(); defer s.compMu.Unlock()
	t, ok := s.compOnline[deviceID]; if !ok { return false }
	return time.Since(t) < 45*time.Second
}
func (s *Server) handleCompanionRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodPost { s.errJSON(w,405,"Method not allowed"); return }
	u,_ := s.getAPIUser(r); if u==nil { s.errJSON(w,401,"Invalid or missing API token"); return }
	var body struct{ DeviceID string `json:"deviceId"`; Name string `json:"name"`; Platform string `json:"platform"`; Capabilities []string `json:"capabilities"` }
	_ = readJSON(r,&body)
	deviceID := body.DeviceID; if len(deviceID)>80 { deviceID=deviceID[:80] }
	if deviceID=="" { s.errJSON(w,400,"deviceId required"); return }
	var out store.CompanionDevice
	_ = s.store.Update(func(db *store.DB) error {
		var d *store.CompanionDevice
		for i:=range db.CompanionDevices { if db.CompanionDevices[i].DeviceID==deviceID && db.CompanionDevices[i].UserID==u.ID { d=&db.CompanionDevices[i]; break } }
		if d==nil { id,_:=auth.UID("dev"); db.CompanionDevices = append(db.CompanionDevices, store.CompanionDevice{ID:id,DeviceID:deviceID,UserID:u.ID,CreatedAt:store.NowISOms()}); d=&db.CompanionDevices[len(db.CompanionDevices)-1] }
		name:=body.Name; if name=="" { name=d.Name }; if name=="" { name="device" }; if len(name)>60 { name=name[:60] }; d.Name=name
		plat:=body.Platform; if plat=="" { plat=d.Platform }; if len(plat)>40 { plat=plat[:40] }; d.Platform=plat
		if body.Capabilities!=nil { caps:=[]string{}; for i,c:=range body.Capabilities { if i>=20 { break }; caps=append(caps, fmt.Sprint(c)) }; d.Capabilities=caps }
		d.LastSeenAt = store.NowISOms(); out=*d; return nil
	})
	s.compMu.Lock(); s.compOnline[deviceID]=time.Now(); s.compMu.Unlock()
	s.json(w,200,map[string]any{"device": map[string]any{"id":out.ID,"deviceId":out.DeviceID,"name":out.Name,"platform":out.Platform}})
}
func (s *Server) handleCompanionPoll(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodGet { s.errJSON(w,405,"Method not allowed"); return }
	u,_ := s.getAPIUser(r); if u==nil { s.errJSON(w,401,"Invalid or missing API token"); return }
	deviceID := r.URL.Query().Get("deviceId")
	found := false
	s.store.View(func(db *store.DB){ for _,d:=range db.CompanionDevices { if d.DeviceID==deviceID && d.UserID==u.ID { found=true; break } } })
	if !found { s.errJSON(w,404,"Unknown device. Register first."); return }
	s.compMu.Lock(); s.compOnline[deviceID]=time.Now(); if q:=s.compQueues[deviceID]; len(q)>0 { cmd:=q[0]; s.compQueues[deviceID]=q[1:]; s.compMu.Unlock(); s.json(w,200,map[string]any{"command":cmd}); return }; ch:=make(chan compCommand,1); s.compWaiters[deviceID]=append(s.compWaiters[deviceID], ch); s.compMu.Unlock()
	select {
	case cmd := <-ch:
		s.json(w,200,map[string]any{"command":cmd})
	case <-time.After(25*time.Second):
		// remove waiter
		s.compMu.Lock(); ws:=s.compWaiters[deviceID]; nw:=make([]chan compCommand,0,len(ws)); for _,x:=range ws { if x!=ch { nw=append(nw,x) } }; s.compWaiters[deviceID]=nw; s.compMu.Unlock()
		w.Header().Set("Content-Type","application/json; charset=utf-8"); s.secHeaders(w); w.WriteHeader(204)
	case <-r.Context().Done():
		s.compMu.Lock(); ws:=s.compWaiters[deviceID]; nw:=make([]chan compCommand,0,len(ws)); for _,x:=range ws { if x!=ch { nw=append(nw,x) } }; s.compWaiters[deviceID]=nw; s.compMu.Unlock()
	}
}
func (s *Server) handleCompanionResult(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodPost { s.errJSON(w,405,"Method not allowed"); return }
	u,_ := s.getAPIUser(r); if u==nil { s.errJSON(w,401,"Invalid or missing API token"); return }
	var body struct{ ID string `json:"id"`; Output string `json:"output"`; ExitCode any `json:"exitCode"` }
	_ = readJSON(r,&body)
	s.compMu.Lock(); ch,ok := s.compPending[body.ID]; if ok { delete(s.compPending, body.ID) }; s.compMu.Unlock()
	if ok { out:=body.Output; if len(out)>50000 { out=out[:50000] }; ch <- compResult{Output:out, ExitCode:body.ExitCode} }
	s.json(w,200,map[string]any{"ok":true})
}
func (s *Server) handleCompanionExec(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodPost { s.errJSON(w,405,"Method not allowed"); return }
	u := s.authRequired(w,r); if u==nil { return }
	if s.limitOr429(w,r,"companion-exec",20,time.Minute) { return }
	var body struct{ DeviceID string `json:"deviceId"`; Command string `json:"command"` }
	_ = readJSON(r,&body)
	command := strings.TrimSpace(body.Command); if len(command)>4000 { command=command[:4000] }
	if command=="" { s.errJSON(w,400,"command required"); return }
	found := false
	s.store.View(func(db *store.DB){ for _,d:=range db.CompanionDevices { if d.DeviceID==body.DeviceID && d.UserID==u.ID { found=true; break } } })
	if !found { s.errJSON(w,404,"Unknown device"); return }
	if !s.companionIsOnline(body.DeviceID) { s.errJSON(w,503,"Companion is offline. Start it with: zynx connect"); return }
	id,_ := auth.UID("cmd")
	cmd := compCommand{ID:id, Command:command, At:store.NowISOms()}
	resCh := make(chan compResult,1)
	s.compMu.Lock(); s.compPending[id]=resCh
	// deliver to waiter or queue
	waiters := s.compWaiters[body.DeviceID]
	if len(waiters)>0 { wch := waiters[0]; s.compWaiters[body.DeviceID]=waiters[1:]; s.compMu.Unlock(); wch <- cmd } else { s.compQueues[body.DeviceID]=append(s.compQueues[body.DeviceID], cmd); s.compMu.Unlock() }
	select {
	case res := <-resCh:
		s.json(w,200,map[string]any{"output":res.Output,"exitCode":res.ExitCode})
	case <-time.After(90*time.Second):
		s.compMu.Lock(); delete(s.compPending,id); s.compMu.Unlock()
		s.errJSON(w,504,"Companion did not respond in time")
	case <-r.Context().Done():
		s.compMu.Lock(); delete(s.compPending,id); s.compMu.Unlock()
	}
}
func (s *Server) handleCompanionDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method!=http.MethodGet { s.errJSON(w,405,"Method not allowed"); return }
	u := s.authRequired(w,r); if u==nil { return }
	type dev struct{ DeviceID string `json:"deviceId"`; Name string `json:"name"`; Platform string `json:"platform"`; Capabilities []string `json:"capabilities"`; Online bool `json:"online"`; LastSeenAt any `json:"lastSeenAt"` }
	out := []dev{}
	s.store.View(func(db *store.DB){ for _,d:=range db.CompanionDevices { if d.UserID!=u.ID { continue }; var ls any = nil; if d.LastSeenAt!="" { ls=d.LastSeenAt }; caps:=d.Capabilities; if caps==nil { caps=[]string{} }; out=append(out, dev{DeviceID:d.DeviceID,Name:d.Name,Platform:d.Platform,Capabilities:caps,Online:s.companionIsOnline(d.DeviceID),LastSeenAt:ls}) } })
	s.json(w,200,map[string]any{"devices":out})
}
func _unused(v ...any) {}
func init(){ _ = json.Marshal; _ = strings.TrimSpace }
