package api

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zynx-go/internal/config"
	"zynx-go/internal/store"
)

func TestFilesFromReply(t *testing.T) {
	cases := []struct {
		name  string
		reply string
		want  []string
	}{
		{"named fences", "Here:\n```html index.html\n<!doctype html>\n```\n\n```css css/style.css\nbody{}\n```\n```js:script.js\nx()\n```\n```bash\nnpx serve\n```", []string{"index.html", "css/style.css", "script.js"}},
		{"path only and title attr", "```src/app.py\nprint(1)\n```\n```python title=\"tool.py\"\npass\n```", []string{"src/app.py", "tool.py"}},
		{"unnamed full page (the real failing reply)", "Here's a site.\n```html\n<!DOCTYPE html>\n<html lang=\"en\"><body>Hi</body></html>\n```\nSave as `index.html`.", []string{"index.html"}},
		{"unnamed page + css + js", "```html\n<html><link href=style.css></html>\n```\n```css\nh1{}\n```\n```javascript\nalert(1)\n```", []string{"index.html", "style.css", "script.js"}},
		{"snippets are not files", "Use this:\n```python\nprint('hi')\n```\nThis works in Node.js:\n```js Node.js\nconsole.log(1)\n```", nil},
		{"unfinished block is skipped", "```html index.html\n<html>", nil},
		{"same file twice: last wins", "```js a.js\n1\n```\n```js a.js\n2\n```", []string{"a.js"}},
		{"traversal rejected", "```js ../../etc/x.js\n1\n```", nil},
	}
	for _, c := range cases {
		got := filesFromReply(c.reply)
		var paths []string
		for _, f := range got {
			paths = append(paths, f.Path)
		}
		if strings.Join(paths, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: got %v, want %v", c.name, paths, c.want)
		}
		if c.name == "same file twice: last wins" && got[0].Code != "2\n" {
			t.Errorf("last block should win, got %q", got[0].Code)
		}
	}
	if folderSlug("cretae a small website!!") != "cretae-a-small-website" || folderSlug("New chat") != "project" {
		t.Errorf("folderSlug: %q %q", folderSlug("cretae a small website!!"), folderSlug("New chat"))
	}
}

// End to end: a signed-in web chat gets the Files system prompt, and the
// files in the model's reply land in the chat's project folder.
func TestChatAutoSavesFiles(t *testing.T) {
	var sentBodies []string
	reply := "Done!\n\n```html index.html\n<!doctype html><link rel=stylesheet href=style.css>\n```\n\n```css style.css\nbody{color:red}\n```\n"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sentBodies = append(sentBodies, string(b))
		w.Header().Set("Content-Type", "text/event-stream")
		chunk, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"content": reply}}}})
		io.WriteString(w, "data: "+string(chunk)+"\n\ndata: [DONE]\n\n")
	}))
	defer up.Close()

	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	st, err := store.New(filepath.Join(dataDir, "db.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Update(func(db *store.DB) error {
		db.Users = append(db.Users, store.User{ID: "usr_chat1", Name: "C", Email: "c@example.com"})
		db.Sessions = append(db.Sessions, store.Session{Token: "tokc", UserID: "usr_chat1"})
		return nil
	})
	cfg := config.Config{DataDir: dataDir, DBFile: filepath.Join(dataDir, "db.json"), UpstreamURL: up.URL, APIKey: "k", ChatModel: "m",
		LimitUserSession: 100, LimitUserWeek: 100, LimitGuestSession: 10, LimitGuestWeek: 10}
	h := New(cfg, st).Handler()

	send := func(msg string) string {
		req := httptest.NewRequest("POST", "/api/chat", strings.NewReader(`{"signedIn":true,"messages":[{"role":"user","content":"`+msg+`"}]}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Zynx-Progress", "1")
		req.RemoteAddr = "10.0.0.2:1"
		req.AddCookie(&http.Cookie{Name: "zynx_session", Value: "tokc"})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	out := send("create a small website")
	if !strings.Contains(out, `"type":"files_saved"`) || !strings.Contains(out, `create-a-small-website/index.html`) {
		t.Fatalf("no files_saved event:\n%s", out)
	}
	if !strings.Contains(sentBodies[0], `"role":"system"`) || !strings.Contains(sentBodies[0], "Files panel") {
		t.Fatalf("system prompt not sent: %s", sentBodies[0][:200])
	}
	b, err := os.ReadFile(filepath.Join(dataDir, "workspaces", "usr_chat1", "create-a-small-website", "style.css"))
	if err != nil || string(b) != "body{color:red}\n" {
		t.Fatalf("style.css: %q %v", b, err)
	}
	var folder, chatID string
	st.View(func(db *store.DB) { folder = db.Chats[0].Folder; chatID = db.Chats[0].ID })
	if folder != "create-a-small-website" {
		t.Fatalf("folder = %q", folder)
	}
	// the next turn in the same chat tells the model what is already in the project
	req := httptest.NewRequest("POST", "/api/chat", strings.NewReader(`{"signedIn":true,"chatId":"`+chatID+`","messages":[{"role":"user","content":"make it blue"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.0.0.2:1"
	req.AddCookie(&http.Cookie{Name: "zynx_session", Value: "tokc"})
	h.ServeHTTP(httptest.NewRecorder(), req)
	if len(sentBodies) != 2 || !strings.Contains(sentBodies[1], "- style.css") || !strings.Contains(sentBodies[1], "body{color:red}") {
		t.Fatalf("second prompt should list project files: %s", sentBodies[len(sentBodies)-1])
	}
	// guests get neither the prompt nor auto-save
	req = httptest.NewRequest("POST", "/api/chat", strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.0.0.3:1"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if strings.Contains(sentBodies[len(sentBodies)-1], `"role":"system"`) || strings.Contains(rec.Body.String(), "files_saved") {
		t.Fatalf("guest got Files behaviour")
	}
}
