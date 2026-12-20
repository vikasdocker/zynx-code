package api

// Per-user file workspace for the Zynx web IDE panel.
//
// Every signed-in user gets a private folder under DATA_DIR/workspaces/<userID>.
// All file operations go through os.Root, so paths can never escape that
// folder (no "..", no absolute paths, no symlink tricks). Quotas keep the
// workspace small because the server has little disk and RAM.

import (
	"archive/zip"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"zynx-go/internal/store"
)

const (
	wsMaxFileBytes  = 1 << 20  // 1 MB per file
	wsMaxTotalBytes = 25 << 20 // 25 MB per user
	wsMaxEntries    = 1000     // files + folders per user
	wsMaxPathLen    = 240
	wsMaxDepth      = 12
	wsMinDiskFree   = 512 << 20 // refuse writes when the disk is nearly full
)

var wsUserIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

type wsEntry struct {
	Path      string `json:"path"`
	Dir       bool   `json:"dir"`
	Size      int64  `json:"size"`
	UpdatedAt string `json:"updatedAt"`
}

// filesUser accepts the web session cookie or a CLI API token.
func (s *Server) filesUser(w http.ResponseWriter, r *http.Request) *store.User {
	u, _ := s.getUser(r)
	if u == nil {
		u, _ = s.getAPIUser(r)
	}
	if u == nil {
		s.errJSON(w, 401, "Sign in to use Files.")
		return nil
	}
	if s.limitOr429(w, r, "files:"+u.ID, 240, time.Minute) {
		return nil
	}
	return u
}

func (s *Server) workspaceRoot(u *store.User) (*os.Root, error) {
	if !wsUserIDRe.MatchString(u.ID) {
		return nil, errors.New("invalid user")
	}
	dir := filepath.Join(s.cfg.DataDir, "workspaces", u.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

// cleanWSPath normalises a client path ("src/app.js", "/src//app.js") and
// rejects anything unsafe. It returns a slash-separated relative path.
func cleanWSPath(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	p = strings.Trim(p, "/")
	if p == "" {
		return "", errors.New("Path is required.")
	}
	if len(p) > wsMaxPathLen {
		return "", errors.New("Path is too long.")
	}
	if !utf8.ValidString(p) {
		return "", errors.New("Path must be valid text.")
	}
	parts := strings.Split(p, "/")
	if len(parts) > wsMaxDepth {
		return "", errors.New("Folder nesting is too deep.")
	}
	out := parts[:0]
	for _, seg := range parts {
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." {
			return "", errors.New("Path cannot contain . or .. segments.")
		}
		if len(seg) > 120 {
			return "", errors.New("A file or folder name is too long.")
		}
		for _, c := range seg {
			if c < 0x20 || c == 0x7f || strings.ContainsRune(`<>:"|?*`, c) {
				return "", errors.New("Name contains a character that is not allowed.")
			}
		}
		out = append(out, seg)
	}
	if len(out) == 0 {
		return "", errors.New("Path is required.")
	}
	return path.Join(out...), nil
}

func wsList(root *os.Root) ([]wsEntry, int64, error) {
	entries := []wsEntry{}
	var total int64
	err := fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if p == "." {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || strings.HasPrefix(d.Name(), ".zynx-tmp-") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		e := wsEntry{Path: p, Dir: d.IsDir(), UpdatedAt: info.ModTime().UTC().Format(time.RFC3339)}
		if !d.IsDir() {
			e.Size = info.Size()
			total += info.Size()
		}
		entries = append(entries, e)
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries, total, err
}

func diskFree(dir string) int64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

type wsError struct {
	status int
	msg    string
}

func (e *wsError) Error() string { return e.msg }

// wsWrite creates or replaces one text file, enforcing the quotas.
// The caller must hold s.filesMu.
func (s *Server) wsWrite(root *os.Root, p, content string, overwrite bool) error {
	if len(content) > wsMaxFileBytes {
		return &wsError{413, fmt.Sprintf("Files can be at most %d KB.", wsMaxFileBytes>>10)}
	}
	if !utf8.ValidString(content) {
		return &wsError{400, "Only text files are supported."}
	}
	if free := diskFree(s.cfg.DataDir); free >= 0 && free < wsMinDiskFree {
		return &wsError{507, "The server is low on storage. Try again later."}
	}
	entries, total, _ := wsList(root)
	var oldSize int64 = -1
	if info, err := root.Lstat(p); err == nil {
		if !info.Mode().IsRegular() {
			return &wsError{409, "A folder with that name already exists."}
		}
		if !overwrite {
			return &wsError{409, "A file with that name already exists."}
		}
		oldSize = info.Size()
	}
	newTotal := total + int64(len(content))
	if oldSize >= 0 {
		newTotal -= oldSize
	}
	if newTotal > wsMaxTotalBytes {
		return &wsError{413, fmt.Sprintf("Your Files storage is full (%d MB limit). Delete some files first.", wsMaxTotalBytes>>20)}
	}
	if oldSize < 0 && len(entries)+strings.Count(p, "/")+1 > wsMaxEntries {
		return &wsError{413, fmt.Sprintf("You can keep at most %d files and folders.", wsMaxEntries)}
	}
	if dir := path.Dir(p); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	// write to a temp file then rename, so a failed write never truncates the old file
	tmp := path.Join(path.Dir(p), fmt.Sprintf(".zynx-tmp-%d", time.Now().UnixNano()))
	if err := root.WriteFile(tmp, []byte(content), 0o600); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	if err := root.Rename(tmp, p); err != nil {
		_ = root.Remove(tmp)
		return err
	}
	return nil
}

func (s *Server) filesErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.errJSON(w, 404, "File not found.")
	case errors.Is(err, fs.ErrExist):
		s.errJSON(w, 409, "A file or folder with that name already exists.")
	default:
		s.errJSON(w, 400, "That file operation is not allowed.")
	}
}

// GET /api/files -> tree listing + usage
func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.errJSON(w, 405, "Method not allowed")
		return
	}
	u := s.filesUser(w, r)
	if u == nil {
		return
	}
	root, err := s.workspaceRoot(u)
	if err != nil {
		s.errJSON(w, 500, "Workspace unavailable.")
		return
	}
	defer root.Close()
	entries, total, _ := wsList(root)
	s.json(w, 200, map[string]any{
		"files": entries,
		"usage": map[string]any{"bytes": total, "limitBytes": wsMaxTotalBytes, "entries": len(entries), "limitEntries": wsMaxEntries, "maxFileBytes": wsMaxFileBytes},
	})
}

// /api/files/content  GET ?path=  |  PUT {path,content}  |  DELETE ?path=
func (s *Server) handleFileContent(w http.ResponseWriter, r *http.Request) {
	u := s.filesUser(w, r)
	if u == nil {
		return
	}
	root, err := s.workspaceRoot(u)
	if err != nil {
		s.errJSON(w, 500, "Workspace unavailable.")
		return
	}
	defer root.Close()

	switch r.Method {
	case http.MethodGet:
		p, err := cleanWSPath(r.URL.Query().Get("path"))
		if err != nil {
			s.errJSON(w, 400, err.Error())
			return
		}
		info, err := root.Lstat(p)
		if err != nil {
			s.filesErr(w, err)
			return
		}
		if !info.Mode().IsRegular() {
			s.errJSON(w, 400, "That is a folder, not a file.")
			return
		}
		b, err := root.ReadFile(p)
		if err != nil {
			s.filesErr(w, err)
			return
		}
		if !utf8.Valid(b) {
			s.json(w, 200, map[string]any{"path": p, "binary": true, "size": len(b), "updatedAt": info.ModTime().UTC().Format(time.RFC3339)})
			return
		}
		s.json(w, 200, map[string]any{"path": p, "content": string(b), "size": len(b), "updatedAt": info.ModTime().UTC().Format(time.RFC3339)})

	case http.MethodPut:
		var body struct {
			Path      string `json:"path"`
			Content   string `json:"content"`
			Overwrite *bool  `json:"overwrite"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, wsMaxFileBytes*2+4096)
		if err := readJSON(r, &body); err != nil {
			s.errJSON(w, 400, "File is too large or the request is invalid.")
			return
		}
		p, err := cleanWSPath(body.Path)
		if err != nil {
			s.errJSON(w, 400, err.Error())
			return
		}
		s.filesMu.Lock()
		err = s.wsWrite(root, p, body.Content, body.Overwrite == nil || *body.Overwrite)
		s.filesMu.Unlock()
		if err != nil {
			var we *wsError
			if errors.As(err, &we) {
				s.errJSON(w, we.status, we.msg)
			} else {
				s.filesErr(w, err)
			}
			return
		}
		s.json(w, 200, map[string]any{"ok": true, "path": p, "size": len(body.Content), "updatedAt": time.Now().UTC().Format(time.RFC3339)})

	case http.MethodDelete:
		p, err := cleanWSPath(r.URL.Query().Get("path"))
		if err != nil {
			s.errJSON(w, 400, err.Error())
			return
		}
		if _, err := root.Lstat(p); err != nil {
			s.filesErr(w, err)
			return
		}
		s.filesMu.Lock()
		err = root.RemoveAll(p)
		s.filesMu.Unlock()
		if err != nil {
			s.filesErr(w, err)
			return
		}
		s.json(w, 200, map[string]any{"ok": true})

	default:
		s.errJSON(w, 405, "Method not allowed")
	}
}

// POST /api/files/mkdir {path}
func (s *Server) handleFileMkdir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errJSON(w, 405, "Method not allowed")
		return
	}
	u := s.filesUser(w, r)
	if u == nil {
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := readJSON(r, &body); err != nil {
		s.errJSON(w, 400, "Invalid request.")
		return
	}
	p, err := cleanWSPath(body.Path)
	if err != nil {
		s.errJSON(w, 400, err.Error())
		return
	}
	root, err := s.workspaceRoot(u)
	if err != nil {
		s.errJSON(w, 500, "Workspace unavailable.")
		return
	}
	defer root.Close()
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	entries, _, _ := wsList(root)
	if len(entries)+strings.Count(p, "/")+1 > wsMaxEntries {
		s.errJSON(w, 413, fmt.Sprintf("You can keep at most %d files and folders.", wsMaxEntries))
		return
	}
	if info, err := root.Lstat(p); err == nil && !info.IsDir() {
		s.errJSON(w, 409, "A file with that name already exists.")
		return
	}
	if err := root.MkdirAll(p, 0o700); err != nil {
		s.filesErr(w, err)
		return
	}
	s.json(w, 200, map[string]any{"ok": true, "path": p})
}

// POST /api/files/rename {from,to}
func (s *Server) handleFileRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errJSON(w, 405, "Method not allowed")
		return
	}
	u := s.filesUser(w, r)
	if u == nil {
		return
	}
	var body struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := readJSON(r, &body); err != nil {
		s.errJSON(w, 400, "Invalid request.")
		return
	}
	from, err := cleanWSPath(body.From)
	if err != nil {
		s.errJSON(w, 400, err.Error())
		return
	}
	to, err := cleanWSPath(body.To)
	if err != nil {
		s.errJSON(w, 400, err.Error())
		return
	}
	if from == to {
		s.json(w, 200, map[string]any{"ok": true, "path": to})
		return
	}
	if strings.HasPrefix(to+"/", from+"/") {
		s.errJSON(w, 400, "A folder cannot be moved inside itself.")
		return
	}
	root, err := s.workspaceRoot(u)
	if err != nil {
		s.errJSON(w, 500, "Workspace unavailable.")
		return
	}
	defer root.Close()
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	if _, err := root.Lstat(from); err != nil {
		s.filesErr(w, err)
		return
	}
	if _, err := root.Lstat(to); err == nil {
		s.errJSON(w, 409, "A file or folder with that name already exists.")
		return
	}
	if dir := path.Dir(to); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			s.filesErr(w, err)
			return
		}
	}
	if err := root.Rename(from, to); err != nil {
		s.filesErr(w, err)
		return
	}
	s.json(w, 200, map[string]any{"ok": true, "path": to})
}

// GET /api/files/zip -> whole workspace as a zip download
func (s *Server) handleFilesZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.errJSON(w, 405, "Method not allowed")
		return
	}
	u := s.filesUser(w, r)
	if u == nil {
		return
	}
	root, err := s.workspaceRoot(u)
	if err != nil {
		s.errJSON(w, 500, "Workspace unavailable.")
		return
	}
	defer root.Close()
	entries, _, _ := wsList(root)
	s.secHeaders(w)
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="zynx-files.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	zw := zip.NewWriter(w)
	for _, e := range entries {
		if e.Dir {
			continue
		}
		b, err := root.ReadFile(e.Path)
		if err != nil {
			continue
		}
		fw, err := zw.Create(e.Path)
		if err != nil {
			break
		}
		_, _ = fw.Write(b)
	}
	_ = zw.Close()
}
