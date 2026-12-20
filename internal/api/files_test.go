package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"zynx-go/internal/config"
	"zynx-go/internal/store"
)

func newFilesTestServer(t *testing.T) (http.Handler, string, string) {
	t.Helper()
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	st, err := store.New(filepath.Join(dataDir, "db.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Update(func(db *store.DB) error {
		db.Users = append(db.Users, store.User{ID: "usr_test1", Name: "T", Email: "t@example.com"}, store.User{ID: "usr_test2", Name: "U", Email: "u@example.com"})
		db.Sessions = append(db.Sessions, store.Session{Token: "tok1", UserID: "usr_test1"}, store.Session{Token: "tok2", UserID: "usr_test2"})
		return nil
	})
	cfg := config.Config{DataDir: dataDir, DBFile: filepath.Join(dataDir, "db.json")}
	return New(cfg, st).Handler(), dataDir, dir
}

func do(t *testing.T, h http.Handler, token, method, target, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "10.0.0.1:1234"
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "zynx_session", Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestCleanWSPath(t *testing.T) {
	good := map[string]string{"a.txt": "a.txt", "/src//app.js/": "src/app.js", `src\main.go`: "src/main.go", ".gitignore": ".gitignore"}
	for in, want := range good {
		got, err := cleanWSPath(in)
		if err != nil || got != want {
			t.Errorf("cleanWSPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "/", "..", "../x", "a/../../x", "a/./b", "a\x00b", "a:b", strings.Repeat("a/", 20) + "x"} {
		if _, err := cleanWSPath(bad); err == nil {
			t.Errorf("cleanWSPath(%q) should fail", bad)
		}
	}
}

func TestFilesCRUD(t *testing.T) {
	h, dataDir, tmp := newFilesTestServer(t)

	// unauthenticated
	if code, _ := do(t, h, "", "GET", "/api/files", ""); code != 401 {
		t.Fatalf("anon list: got %d", code)
	}

	// create file in nested folder
	code, out := do(t, h, "tok1", "PUT", "/api/files/content", `{"path":"src/app.js","content":"console.log(1)\n"}`)
	if code != 200 {
		t.Fatalf("put: %d %v", code, out)
	}
	code, out = do(t, h, "tok1", "GET", "/api/files/content?path=src/app.js", "")
	if code != 200 || out["content"] != "console.log(1)\n" {
		t.Fatalf("get: %d %v", code, out)
	}
	code, out = do(t, h, "tok1", "GET", "/api/files", "")
	files := out["files"].([]any)
	if code != 200 || len(files) != 2 { // "src" + "src/app.js"
		t.Fatalf("list: %d %v", code, out)
	}

	// overwrite:false refuses existing file
	if code, _ := do(t, h, "tok1", "PUT", "/api/files/content", `{"path":"src/app.js","content":"x","overwrite":false}`); code != 409 {
		t.Fatalf("overwrite false: got %d", code)
	}

	// other user cannot see it
	code, out = do(t, h, "tok2", "GET", "/api/files", "")
	if code != 200 || len(out["files"].([]any)) != 0 {
		t.Fatalf("isolation: %d %v", code, out)
	}
	if code, _ := do(t, h, "tok2", "GET", "/api/files/content?path=src/app.js", ""); code != 404 {
		t.Fatalf("isolation get: %d", code)
	}

	// traversal attempts
	for _, p := range []string{"../usr_test2/x", "..%2F..%2Fdb.json", "/etc/passwd"} {
		code, _ := do(t, h, "tok1", "GET", "/api/files/content?path="+p, "")
		if code == 200 {
			t.Fatalf("traversal %q allowed", p)
		}
	}
	// symlink planted inside workspace must not be followed out of it
	secret := filepath.Join(tmp, "secret.txt")
	_ = os.WriteFile(secret, []byte("nope"), 0o600)
	_ = os.Symlink(secret, filepath.Join(dataDir, "workspaces", "usr_test1", "link.txt"))
	if code, out := do(t, h, "tok1", "GET", "/api/files/content?path=link.txt", ""); code == 200 && out["content"] == "nope" {
		t.Fatalf("symlink escape")
	}

	// rename + mkdir + delete
	if code, out := do(t, h, "tok1", "POST", "/api/files/rename", `{"from":"src","to":"lib/src"}`); code != 200 {
		t.Fatalf("rename: %d %v", code, out)
	}
	if code, _ := do(t, h, "tok1", "GET", "/api/files/content?path=lib/src/app.js", ""); code != 200 {
		t.Fatalf("after rename: %d", code)
	}
	if code, _ := do(t, h, "tok1", "POST", "/api/files/rename", `{"from":"lib","to":"lib/inner"}`); code != 400 {
		t.Fatalf("move into self: %d", code)
	}
	if code, _ := do(t, h, "tok1", "POST", "/api/files/mkdir", `{"path":"empty/dir"}`); code != 200 {
		t.Fatalf("mkdir: %d", code)
	}
	if code, _ := do(t, h, "tok1", "DELETE", "/api/files/content?path=lib", ""); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := do(t, h, "tok1", "GET", "/api/files/content?path=lib/src/app.js", ""); code != 404 {
		t.Fatalf("after delete: %d", code)
	}

	// size limit
	big := strings.Repeat("a", wsMaxFileBytes+1)
	if code, _ := do(t, h, "tok1", "PUT", "/api/files/content", `{"path":"big.txt","content":"`+big+`"}`); code == 200 {
		t.Fatalf("oversize file accepted")
	}

	// zip download
	req := httptest.NewRequest("GET", "/api/files/zip", nil)
	req.AddCookie(&http.Cookie{Name: "zynx_session", Value: "tok1"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("zip: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
}
