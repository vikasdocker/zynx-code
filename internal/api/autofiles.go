package api

// Auto-save for the web chat: code the model writes as files is stored in the
// user's Files workspace, in a project folder that belongs to the chat.
//
// The model is told (filesSystemPrompt) to put the file path on the opening
// code fence, e.g. ```html index.html. When the reply finishes, those blocks
// are written to <chat folder>/<path> and the browser opens them in the IDE.

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"zynx-go/internal/store"
)

const (
	autoMaxFiles      = 20
	promptListMax     = 60
	promptContentsMax = 8000 // include file contents in the prompt when the project is this small
)

type codeBlock struct {
	Lang string
	Path string // "" when the fence names no file
	Code string
}

var autoExts = map[string]bool{}

func init() {
	for _, e := range strings.Fields(`html htm css scss sass less js mjs cjs jsx ts tsx vue svelte json jsonc md markdown txt
		py go rs java kt kts swift dart rb php c h cc cpp hpp cs lua r jl ex exs erl hs ml scala clj zig nim
		sh bash zsh ps1 bat cmd sql graphql gql proto xml svg yml yaml toml ini cfg conf env gitignore dockerignore
		editorconfig csv tsv gradle properties mod sum lock tf hcl`) {
		autoExts[e] = true
	}
}

var jsFrameworks = map[string]bool{"node": true, "next": true, "vue": true, "nuxt": true, "express": true, "three": true, "d3": true,
	"chart": true, "react": true, "angular": true, "ember": true, "backbone": true, "p5": true, "alpine": true, "solid": true,
	"svelte": true, "deno": true, "meteor": true, "nest": true}

// plausibleFile reports whether s looks like a file path we should create.
func plausibleFile(s string) (string, bool) {
	s = strings.Trim(s, "`'\"*:,()[]")
	if s == "" || strings.Contains(s, "://") {
		return "", false
	}
	p, err := cleanWSPath(s)
	if err != nil {
		return "", false
	}
	base := path.Base(p)
	if base == "Dockerfile" || base == "Makefile" || base == "Procfile" {
		return p, true
	}
	i := strings.LastIndex(base, ".")
	if i < 0 || i == len(base)-1 {
		return "", false
	}
	ext := strings.ToLower(base[i+1:])
	if !autoExts[ext] {
		return "", false
	}
	if i == 0 && ext != "env" && ext != "gitignore" && ext != "dockerignore" && ext != "editorconfig" {
		return "", false
	}
	if !strings.Contains(p, "/") && ext == "js" && jsFrameworks[strings.ToLower(base[:i])] {
		return "", false // "Node.js" is a runtime, not a file
	}
	return p, true
}

var fenceAttrRe = regexp.MustCompile(`(?i)\b(?:title|file|filename|name|path)\s*=\s*["']?([^"'\s]+)`)

// pathFromInfo extracts a file path from a fence info string such as
// "html index.html", "js:src/app.js", "index.html", `python title="main.py"`.
func pathFromInfo(info string) (lang, p string) {
	info = strings.TrimSpace(info)
	if m := fenceAttrRe.FindStringSubmatch(info); m != nil {
		if fp, ok := plausibleFile(m[1]); ok {
			p = fp
		}
	}
	tokens := strings.FieldsFunc(info, func(r rune) bool { return r == ' ' || r == '\t' || r == ':' || r == '{' || r == '}' })
	if len(tokens) > 0 && !strings.ContainsAny(tokens[0], "=./") {
		lang = strings.ToLower(tokens[0])
	}
	if p == "" {
		for _, t := range tokens {
			if strings.Contains(t, "=") {
				continue
			}
			if fp, ok := plausibleFile(t); ok {
				p = fp
				break
			}
		}
	}
	if lang == "" && p != "" {
		if i := strings.LastIndex(p, "."); i >= 0 {
			lang = strings.ToLower(p[i+1:])
		}
	}
	return lang, p
}

// parseCodeBlocks returns the fenced code blocks of a markdown reply.
func parseCodeBlocks(text string) []codeBlock {
	var out []codeBlock
	lines := strings.Split(text, "\n")
	for i := 0; i < len(lines); i++ {
		l := strings.TrimLeft(lines[i], " ")
		if len(lines[i])-len(l) > 3 {
			continue
		}
		fence := ""
		for _, ch := range []string{"`", "~"} {
			n := 0
			for n < len(l) && l[n:n+1] == ch {
				n++
			}
			if n >= 3 {
				fence = l[:n]
				break
			}
		}
		if fence == "" {
			continue
		}
		info := l[len(fence):]
		if fence[0] == '`' && strings.Contains(info, "`") {
			continue // inline code, not a fence
		}
		lang, p := pathFromInfo(info)
		var body []string
		closed := false
		j := i + 1
		for ; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if strings.HasPrefix(t, fence) && strings.Trim(t, fence[:1]) == "" {
				closed = true
				break
			}
			body = append(body, lines[j])
		}
		if !closed {
			break // unfinished block (reply was cut off): never save half a file
		}
		out = append(out, codeBlock{Lang: lang, Path: p, Code: strings.Join(body, "\n") + "\n"})
		i = j
	}
	return out
}

var langDefaultFile = map[string]string{"html": "index.html", "css": "style.css", "js": "script.js", "javascript": "script.js"}

// filesFromReply picks the blocks that should become files.
func filesFromReply(text string) []codeBlock {
	blocks := parseCodeBlocks(text)
	var named []codeBlock
	seen := map[string]int{}
	for _, b := range blocks {
		if b.Path == "" {
			continue
		}
		if k, ok := seen[b.Path]; ok {
			named[k] = b // a later block for the same file wins
			continue
		}
		seen[b.Path] = len(named)
		named = append(named, b)
	}
	if len(named) > 0 {
		if len(named) > autoMaxFiles {
			named = named[:autoMaxFiles]
		}
		return named
	}
	// Fallback for replies that ignore the naming rule: a full HTML page
	// (plus at most one CSS and one JS block) is clearly a small website.
	var page *codeBlock
	count := map[string]int{}
	for i, b := range blocks {
		lang := b.Lang
		if lang == "javascript" {
			lang = "js"
		}
		count[lang]++
		lc := strings.ToLower(b.Code)
		if (lang == "html" || lang == "") && (strings.Contains(lc, "<!doctype html") || strings.Contains(lc, "<html")) {
			page = &blocks[i]
		}
	}
	if page == nil || count["html"]+count[""] != 1 {
		return nil
	}
	out := []codeBlock{{Lang: "html", Path: "index.html", Code: page.Code}}
	for _, b := range blocks {
		lang := b.Lang
		if lang == "javascript" {
			lang = "js"
		}
		if (lang == "css" || lang == "js") && count[lang] == 1 {
			out = append(out, codeBlock{Lang: lang, Path: langDefaultFile[lang], Code: b.Code})
		}
	}
	return out
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func folderSlug(title string) string {
	s := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" || s == "new-chat" {
		s = "project"
	}
	return s
}

// chatFolder returns the chat's project folder, assigning a free one on first use.
func (s *Server) chatFolder(u *store.User, chatID string, taken func(string) bool) string {
	folder, title := "", ""
	s.store.View(func(db *store.DB) {
		for i := range db.Chats {
			if db.Chats[i].ID == chatID && db.Chats[i].UserID == u.ID {
				folder, title = db.Chats[i].Folder, db.Chats[i].Title
				return
			}
		}
	})
	if folder != "" {
		return folder
	}
	base := folderSlug(title)
	folder = base
	for n := 2; taken(folder); n++ {
		folder = fmt.Sprintf("%s-%d", base, n)
	}
	_ = s.store.Update(func(db *store.DB) error {
		for i := range db.Chats {
			if db.Chats[i].ID == chatID && db.Chats[i].UserID == u.ID {
				if db.Chats[i].Folder == "" {
					db.Chats[i].Folder = folder
				} else {
					folder = db.Chats[i].Folder
				}
			}
		}
		return nil
	})
	return folder
}

// autoSaveReply stores the files in a finished reply. It returns the SSE event
// for the browser, or nil when the reply contained no files.
func (s *Server) autoSaveReply(u *store.User, chatID, reply string) map[string]any {
	files := filesFromReply(reply)
	if len(files) == 0 || u == nil || chatID == "" {
		return nil
	}
	root, err := s.workspaceRoot(u)
	if err != nil {
		return map[string]any{"type": "files_saved", "files": []string{}, "errors": []string{"Files is unavailable right now."}}
	}
	defer root.Close()
	s.filesMu.Lock()
	defer s.filesMu.Unlock()
	folder := s.chatFolder(u, chatID, func(name string) bool { _, err := root.Lstat(name); return err == nil })
	saved, errs := []string{}, []string{}
	for _, f := range files {
		p, err := cleanWSPath(folder + "/" + f.Path)
		if err != nil {
			continue
		}
		if err := s.wsWrite(root, p, f.Code, true); err != nil {
			errs = append(errs, f.Path+": "+err.Error())
			continue
		}
		saved = append(saved, p)
	}
	return map[string]any{"type": "files_saved", "folder": folder, "files": saved, "errors": errs}
}

const filesSystemPrompt = `You are Zynx, a helpful assistant. Next to this chat the user has a Files panel: a small code editor that holds a project folder for this conversation.

When the user asks you to build, create or change something made of code (a website, app, script, game, component, config…):
- Put every file in its own fenced code block and write the file path after the language on the opening fence, for example:
  ` + "```html index.html" + `
  ` + "```css style.css" + `
  ` + "```js script.js" + `
  ` + "```python src/main.py" + `
- These blocks are saved into the Files panel automatically, so always give the complete file content. Never write "rest of the code unchanged" or similar.
- For websites prefer separate index.html, style.css and script.js files that link to each other with relative paths.
- To change an existing file, output the whole updated file again with the same path.
- Do not tell the user to copy code or create files by hand. Say the files are in the Files panel (they can preview, edit and download them as a .zip).
- Terminal commands and example output go in blocks without a path, such as ` + "```bash" + `.
For questions or short examples that are not project files, answer normally.`

// filesPrompt builds the system message for a signed-in web chat, listing the
// chat's existing project files so the model can update them.
func (s *Server) filesPrompt(u *store.User, chatID string) string {
	prompt := filesSystemPrompt
	if u == nil || chatID == "" {
		return prompt
	}
	folder := ""
	s.store.View(func(db *store.DB) {
		for i := range db.Chats {
			if db.Chats[i].ID == chatID && db.Chats[i].UserID == u.ID {
				folder = db.Chats[i].Folder
				return
			}
		}
	})
	if folder == "" {
		return prompt
	}
	root, err := s.workspaceRoot(u)
	if err != nil {
		return prompt
	}
	defer root.Close()
	sub, err := root.OpenRoot(folder)
	if err != nil {
		return prompt
	}
	defer sub.Close()
	entries, total, _ := wsList(sub)
	var files []wsEntry
	for _, e := range entries {
		if !e.Dir {
			files = append(files, e)
		}
	}
	if len(files) == 0 {
		return prompt
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	var b strings.Builder
	b.WriteString(prompt)
	b.WriteString("\n\nThe project folder for this chat currently contains these files (paths are relative to the project; use them as-is):\n")
	for i, f := range files {
		if i == promptListMax {
			fmt.Fprintf(&b, "- … and %d more\n", len(files)-promptListMax)
			break
		}
		fmt.Fprintf(&b, "- %s (%d bytes)\n", f.Path, f.Size)
	}
	if total <= promptContentsMax {
		b.WriteString("\nCurrent contents (the user may have edited them in the Files panel; build on these versions):\n")
		for _, f := range files {
			data, err := fs.ReadFile(sub.FS(), f.Path)
			if err != nil {
				continue
			}
			fmt.Fprintf(&b, "\n%s\n````\n%s\n````\n", f.Path, strings.TrimRight(string(data), "\n"))
		}
	}
	return b.String()
}
