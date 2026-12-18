package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)






func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	s.secHeaders(w)
	p := r.URL.Path
	pretty := map[string]string{"/":"/index.html","/privacy":"/privacy.html","/download":"/download.html","/downloads":"/download.html"}
	if v,ok := pretty[p]; ok { p = v }
	clean := filepath.Clean(p)
	if strings.Contains(clean, "..") { http.Error(w,"Forbidden",403); return }
	pub := filepath.Clean(filepath.Join(filepath.Dir(s.cfg.DBFile), "..", "public"))
	file := filepath.Join(pub, clean)
	if !strings.HasPrefix(file, pub) { http.Error(w,"Forbidden",403); return }
	base := filepath.Base(file)
	if strings.HasPrefix(base, ".") || hasAnySuffix(base, ".bak",".old",".tmp",".swp",".map",".env",".db",".sqlite",".jsonl") || strings.Contains(base,"~") {
		w.Header().Set("Content-Type","text/plain; charset=utf-8"); w.WriteHeader(404); w.Write([]byte("Not found")); return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		if r.URL.Path=="/" || r.URL.Path=="/index.html" {
			idx, e2 := os.ReadFile(filepath.Join(pub,"index.html"))
			if e2!=nil { w.Header().Set("Content-Type","text/plain; charset=utf-8"); w.WriteHeader(404); w.Write([]byte("Not found")); return }
			w.Header().Set("Content-Type","text/html; charset=utf-8"); w.Header().Set("Cache-Control","no-store"); w.WriteHeader(200); w.Write(idx); return
		}
		w.Header().Set("Content-Type","text/plain; charset=utf-8"); w.WriteHeader(404); w.Write([]byte("Not found")); return
	}
	ext := strings.ToLower(filepath.Ext(file))
	types := map[string]string{".html":"text/html; charset=utf-8",".js":"text/javascript; charset=utf-8",".css":"text/css; charset=utf-8",".svg":"image/svg+xml",".png":"image/png",".ico":"image/x-icon",".webp":"image/webp",".txt":"text/plain; charset=utf-8",".xml":"text/xml; charset=utf-8",".sh":"text/x-shellscript; charset=utf-8",".ps1":"text/plain; charset=utf-8",".tgz":"application/gzip",".md":"text/markdown; charset=utf-8"}
	ct := types[ext]; if ct=="" { ct="application/octet-stream" }
	cache := "public, max-age=3600"; if ext==".html"||ext==".xml"||base=="robots.txt" { cache="no-store" }
	w.Header().Set("Content-Type", ct); w.Header().Set("Cache-Control", cache); w.WriteHeader(200); w.Write(b)
}
func hasAnySuffix(s string, suff ...string) bool { ls:=strings.ToLower(s); for _,x:=range suff { if strings.HasSuffix(ls,x) { return true } }; return false }
