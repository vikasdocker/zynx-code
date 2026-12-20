package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/net/websocket"
)

const version = "2.13.0"

type Provider struct {
	Name    string `json:"name"`
	APIURL  string `json:"apiUrl"`
	APIKey  string `json:"apiKey,omitempty"`
	Model   string `json:"model,omitempty"`
	Type    string `json:"type,omitempty"` // openai-compatible|ollama|openrouter
}
type MCPServer struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Env     []string `json:"env,omitempty"`
}
type LSPServer struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Lang    string   `json:"lang,omitempty"`
}
type Config struct {
	APIURL       string              `json:"apiUrl"`
	Token        string              `json:"token"`
	Model        string              `json:"model,omitempty"`
	SystemPrompt string              `json:"systemPrompt,omitempty"`
	Provider     string              `json:"provider,omitempty"`
	Providers    map[string]Provider `json:"providers,omitempty"`
	MCPServers   map[string]MCPServer `json:"mcpServers,omitempty"`
}

type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Name    string `json:"name,omitempty"`
}

func homeDir() string { h, _ := os.UserHomeDir(); return h }
func configPath() string { return filepath.Join(homeDir(), ".zynx", "config.json") }
func sessionsDir() string { return filepath.Join(homeDir(), ".zynx", "sessions") }

func loadConfig() Config {
	b, err := os.ReadFile(configPath())
	if err != nil { return Config{APIURL: "https://zynx.blueflutex.in"} }
	var c Config
	_ = json.Unmarshal(b, &c)
	if c.APIURL == "" { c.APIURL = "https://zynx.blueflutex.in" }
	c.APIURL = strings.TrimRight(c.APIURL, "/")
	return c
}
func saveConfig(c Config) error {
	if err := os.MkdirAll(filepath.Dir(configPath()), 0o755); err != nil { return err }
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(configPath(), b, 0o600)
}

func apiURL() string { c := loadConfig(); if v := os.Getenv("ZYNX_API_URL"); v != "" { return strings.TrimRight(v,"/") }; return c.APIURL }
func token() string { if v := os.Getenv("ZYNX_TOKEN"); v != "" { return strings.TrimSpace(v) }; return strings.TrimSpace(loadConfig().Token) }

func apiRequest(method, path string, body any, auth bool, timeout time.Duration) (*http.Response, error) {
	var r io.Reader
	if body != nil { b, _ := json.Marshal(body); r = bytes.NewReader(b) }
	req, err := http.NewRequest(method, apiURL()+path, r)
	if err != nil { return nil, err }
	if body != nil { req.Header.Set("Content-Type", "application/json") }
	if auth {
		t := token()
		if t == "" { return nil, fmt.Errorf("not logged in. Run: zynx login") }
		req.Header.Set("Authorization", "Bearer "+t)
	}
	client := &http.Client{Timeout: timeout}
	return client.Do(req)
}
func getJSON(path string) (map[string]any, error) {
	resp, err := apiRequest("GET", path, nil, true, 30*time.Second)
	if err != nil { return nil, err }
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var m map[string]any; _ = json.Unmarshal(b, &m)
	if resp.StatusCode >= 400 {
		if e, ok := m["error"].(string); ok && e != "" { return nil, fmt.Errorf("%s", e) }
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return m, nil
}

func activeProvider() (Provider, bool) {
	cfg := loadConfig()
	if cfg.Provider == "" || cfg.Providers == nil { return Provider{}, false }
	p, ok := cfg.Providers[cfg.Provider]
	if !ok || p.APIURL == "" { return Provider{}, false }
	return p, true
}

func streamChat(messages []chatMsg, model string, onDelta func(string)) error {
	// direct OpenAI-compatible provider if configured
	if p, ok := activeProvider(); ok && p.APIKey != "" {
		useModel := model
		if useModel == "" { useModel = p.Model }
		payload := map[string]any{"model": useModel, "messages": messages, "stream": true}
		b, _ := json.Marshal(payload)
		req, err := http.NewRequest("POST", strings.TrimRight(p.APIURL, "/"), bytes.NewReader(b))
		if err != nil { return err }
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+p.APIKey)
		resp, err := (&http.Client{Timeout:0}).Do(req)
		if err != nil { return err }
		defer resp.Body.Close()
		if resp.StatusCode >= 400 { bb,_ := io.ReadAll(resp.Body); return fmt.Errorf("provider HTTP %d: %s", resp.StatusCode, string(bb)) }
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte,0,64*1024), 2*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data:") { continue }
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" || data == "[DONE]" { if data=="[DONE]" { return nil }; continue }
			var ev map[string]any
			if err := json.Unmarshal([]byte(data), &ev); err != nil { continue }
			if choices, _ := ev["choices"].([]any); len(choices) > 0 {
				ch, _ := choices[0].(map[string]any)
				delta, _ := ch["delta"].(map[string]any)
				if txt, _ := delta["content"].(string); txt != "" { onDelta(txt) }
			}
		}
		return scanner.Err()
	}

	payload := map[string]any{"messages": messages, "stream": true}
	if model != "" { payload["model"] = model }
	resp, err := apiRequest("POST", "/api/cli/chat", payload, true, 0)
	if err != nil { return err }
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any; _ = json.Unmarshal(b, &m)
		if e, ok := m["error"].(string); ok && e != "" { return fmt.Errorf("%s", e) }
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(b))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") { continue }
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" { continue }
		if data == "[DONE]" { return nil }
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil { continue }
		if t, _ := ev["type"].(string); t == "error" {
			if e, _ := ev["error"].(string); e != "" { return fmt.Errorf("%s", e) }
		}
		if choices, _ := ev["choices"].([]any); len(choices) > 0 {
			ch, _ := choices[0].(map[string]any)
			delta, _ := ch["delta"].(map[string]any)
			if txt, _ := delta["content"].(string); txt != "" { onDelta(txt) }
		}
	}
	if err := scanner.Err(); err != nil { return err }
	return nil
}

// -------- tools / agent --------
type ToolCall struct {
	Tool string         `json:"tool"`
	Args map[string]any `json:"args"`
}

func toolSpecs() string {
	return `Available tools (call when needed). To call a tool, output ONLY a JSON object inside a fenced block labeled tool:
` + "```tool" + `
{"tool":"read_file","args":{"path":"relative/or/abs/path"}}
` + "```" + `
Tools:
- read_file {path} -> file contents (text)
- write_file {path, content} -> writes/creates file
- edit_file {path, old, new} -> replace exact text in file
- list_dir {path?, max?} -> lists directory
- search_files {query, path?, max?} -> ripgrep/grep search results
- run_shell {command} -> runs shell command (requires confirmation unless --yes)
- project_map {path?, max?} -> quick project file map
- mcp_call {server, tool, arguments?} -> call a configured MCP server tool
- diagnostics {path?} -> run project diagnostics (go vet/tsc/eslint as available)
Rules: Use tools for real file/system tasks. Prefer edit_file over write_file for small changes. After tool result, continue. When done, answer normally (no tool block). Never invent tool results.`
}

func extractToolCall(text string) (*ToolCall, string) {
	re := regexp.MustCompile("(?s)```tool\\s*\\n?(\\{.*?\\})\\s*```")
	m := re.FindStringSubmatch(text)
	if len(m) < 2 { return nil, text }
	var tc ToolCall
	if err := json.Unmarshal([]byte(m[1]), &tc); err != nil || tc.Tool == "" { return nil, text }
	clean := strings.TrimSpace(re.ReplaceAllString(text, ""))
	return &tc, clean
}

type PathRule struct { Pattern string `json:"pattern"`; Action string `json:"action"` } // allow|ask|deny
type Perms struct {
	Mode  string            `json:"mode"` // ask|auto
	Tools map[string]string `json:"tools,omitempty"` // allow|ask|deny
	Paths []PathRule        `json:"paths,omitempty"`
}
func permsPath() string { return filepath.Join(homeDir(), ".zynx", "permissions.json") }
func loadPerms() Perms {
	b, err := os.ReadFile(permsPath())
	if err != nil { return Perms{Mode:"ask", Tools: map[string]string{"run_shell":"ask","write_file":"allow","edit_file":"allow","read_file":"allow","list_dir":"allow","search_files":"allow","project_map":"allow"}} }
	var pr Perms
	if json.Unmarshal(b,&pr)!=nil { pr = Perms{Mode:"ask"} }
	if pr.Tools==nil { pr.Tools = map[string]string{} }
	return pr
}
func savePerms(pr Perms) error { if err:=os.MkdirAll(filepath.Dir(permsPath()),0o755); err!=nil { return err }; b,_:=json.MarshalIndent(pr,"","  "); return os.WriteFile(permsPath(),b,0o600) }
func matchPathRule(pattern, path string) bool {
	if pattern=="" { return false }
	if pattern=="*" { return true }
	if strings.HasSuffix(pattern, "/**") { prefix := strings.TrimSuffix(pattern, "/**"); return strings.HasPrefix(path, prefix) }
	if strings.HasSuffix(pattern, "*") { prefix := strings.TrimSuffix(pattern, "*"); return strings.HasPrefix(path, prefix) }
	return path==pattern || strings.HasPrefix(path, pattern+"/")
}
func permAllows(tool string, path string, autoYes bool) bool {
	pr := loadPerms()
	if autoYes || pr.Mode=="auto" { return true }
	// path rules first for file ops
	if path != "" {
		for _,r := range pr.Paths {
			if matchPathRule(r.Pattern, path) {
				if r.Action=="allow" { return true }
				if r.Action=="deny" { return false }
				// ask
				fmt.Fprintf(os.Stderr, "[permission] allow %s on %s? [y/N]: ", tool, path)
				reader := bufio.NewReader(os.Stdin); line,_ := reader.ReadString('\n'); line=strings.TrimSpace(strings.ToLower(line))
				return line=="y" || line=="yes"
			}
		}
	}
	v := pr.Tools[tool]
	if v=="allow" { return true }
	if v=="deny" { return false }
	if tool=="run_shell" || tool=="write_file" || tool=="edit_file" { v="ask" } else { v="allow" }
	if v=="allow" { return true }
	if v=="deny" { return false }
	fmt.Fprintf(os.Stderr, "[permission] allow %s? [y/N]: ", tool)
	reader := bufio.NewReader(os.Stdin); line,_ := reader.ReadString('\n'); line=strings.TrimSpace(strings.ToLower(line))
	return line=="y" || line=="yes"
}
type FileChange struct { Path string `json:"path"`; Before string `json:"before"`; After string `json:"after"`; At string `json:"at"` }
func changesPath() string { return filepath.Join(homeDir(),".zynx","changes.json") }
func recordChange(path,before,after string) {
	if before==after { return }
	var all []FileChange
	b,_ := os.ReadFile(changesPath()); _ = json.Unmarshal(b,&all)
	all = append(all, FileChange{Path:path, Before:before, After:after, At:time.Now().Format(time.RFC3339)})
	if len(all)>200 { all = all[len(all)-200:] }
	os.MkdirAll(filepath.Dir(changesPath()),0o755)
	bb,_ := json.MarshalIndent(all,"","  "); _ = os.WriteFile(changesPath(), bb, 0o600)
}
func undoLastChange() (string,error) {
	b,err := os.ReadFile(changesPath()); if err!=nil { return "", fmt.Errorf("no changes recorded") }
	var all []FileChange; if err:=json.Unmarshal(b,&all); err!=nil || len(all)==0 { return "", fmt.Errorf("no changes recorded") }
	last := all[len(all)-1]; all = all[:len(all)-1]
	bb,_ := json.MarshalIndent(all,"","  "); _ = os.WriteFile(changesPath(), bb, 0o600)
	if err := os.WriteFile(last.Path, []byte(last.Before), 0o644); err!=nil { return "", err }
	return "undid " + last.Path, nil
}
func showDiff(path, before, after string) {
	if before==after { fmt.Println("[diff] no changes"); return }
	b := strings.Split(before, "\n"); a := strings.Split(after, "\n")
	fmt.Println("[diff]", path)
	// simple diff: show changed lines with context
	max := len(b); if len(a)>max { max=len(a) }
	shown := 0
	for i:=0;i<max && shown<80;i++ {
		var bs,as string
		if i<len(b) { bs=b[i] }
		if i<len(a) { as=a[i] }
		if bs==as { continue }
		if i<len(b) { fmt.Println("-", bs) }
		if i<len(a) { fmt.Println("+", as) }
		shown++
	}
}

func loadCustomCommands() map[string]string {
	out := map[string]string{}
	dirs := []string{filepath.Join(homeDir(),".zynx","commands"), filepath.Join(".zynx","commands")}
	for _,dir := range dirs {
		ents,err := os.ReadDir(dir); if err!=nil { continue }
		for _,e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(),".md") { continue }
			b,err := os.ReadFile(filepath.Join(dir,e.Name())); if err!=nil { continue }
			name := strings.TrimSuffix(e.Name(),".md")
			out[name] = strings.TrimSpace(string(b))
		}
	}
	return out
}

func safePath(p string) string {
	if p == "" { return "." }
	if filepath.IsAbs(p) { return p }
	cwd, _ := os.Getwd()
	return filepath.Join(cwd, p)
}

func toolReadFile(args map[string]any) (string, error) {
	p := fmt.Sprint(args["path"])
	b, err := os.ReadFile(safePath(p))
	if err != nil { return "", err }
	s := string(b)
	if len(s) > 12000 { s = s[:12000] + "\n...[truncated]" }
	return s, nil
}
func toolWriteFile(args map[string]any) (string, error) {
	p := fmt.Sprint(args["path"])
	content := fmt.Sprint(args["content"])
	path := safePath(p)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { return "", err }
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil { return "", err }
	return "wrote " + p, nil
}
func toolEditFile(args map[string]any) (string, error) {
	p := fmt.Sprint(args["path"])
	oldStr := fmt.Sprint(args["old"])
	newStr := fmt.Sprint(args["new"])
	path := safePath(p)
	b, err := os.ReadFile(path)
	if err != nil { return "", err }
	s := string(b)
	if !strings.Contains(s, oldStr) { return "", fmt.Errorf("old text not found in %s", p) }
	if strings.Count(s, oldStr) > 1 { return "", fmt.Errorf("old text appears multiple times in %s; provide more context", p) }
	ns := strings.Replace(s, oldStr, newStr, 1)
	if err := os.WriteFile(path, []byte(ns), 0o644); err != nil { return "", err }
	return "edited " + p, nil
}
func toolListDir(args map[string]any) (string, error) {
	p := fmt.Sprint(args["path"]); if p == "" || p == "<nil>" { p = "." }
	max := 200
	if v, ok := args["max"].(float64); ok && v > 0 { max = int(v) }
	ents, err := os.ReadDir(safePath(p))
	if err != nil { return "", err }
	lines := []string{}
	for i, e := range ents {
		if i >= max { lines = append(lines, "..."); break }
		name := e.Name()
		if e.IsDir() { name += "/" }
		lines = append(lines, name)
	}
	return strings.Join(lines, "\n"), nil
}
func toolSearchFiles(args map[string]any) (string, error) {
	q := fmt.Sprint(args["query"])
	root := fmt.Sprint(args["path"]); if root == "" || root == "<nil>" { root = "." }
	max := 50
	if v, ok := args["max"].(float64); ok && v > 0 { max = int(v) }
	// try rg
	cmd := exec.Command("rg", "-n", "--max-count", "1", "-S", q, root)
	b, err := cmd.CombinedOutput()
	out := string(b)
	if err != nil && len(out) == 0 {
		// fallback grep
		cmd2 := exec.Command("grep", "-RIn", q, root)
		b2, _ := cmd2.CombinedOutput(); out = string(b2)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) > max { lines = lines[:max] }
	return strings.Join(lines, "\n"), nil
}
func toolProjectMap(args map[string]any) (string, error) {
	root := fmt.Sprint(args["path"]); if root == "" || root == "<nil>" { root = "." }
	max := 200
	if v, ok := args["max"].(float64); ok && v > 0 { max = int(v) }
	var files []string
	_ = filepath.WalkDir(safePath(root), func(path string, d os.DirEntry, err error) error {
		if err != nil { return nil }
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "node_modules" || name == "vendor" || name == "dist" || name == "build" { return filepath.SkipDir }
			return nil
		}
		rel, _ := filepath.Rel(safePath(root), path)
		files = append(files, rel)
		if len(files) >= max { return fmt.Errorf("stop") }
		return nil
	})
	sort.Strings(files)
	return strings.Join(files, "\n"), nil
}
func toolRunShell(args map[string]any, autoYes bool) (string, error) {
	command := fmt.Sprint(args["command"])
	if strings.TrimSpace(command) == "" { return "", fmt.Errorf("empty command") }
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" { cmd = exec.Command("powershell", "-NoProfile", "-Command", command) } else { cmd = exec.Command("bash", "-lc", command) }
	b, err := cmd.CombinedOutput()
	out := string(b)
	if len(out) > 12000 { out = out[:12000] + "\n...[truncated]" }
	if err == nil { return out, nil }
	if ee, ok := err.(*exec.ExitError); ok { return fmt.Sprintf("%s\n[exit %d]", out, ee.ExitCode()), nil }
	if out == "" { out = err.Error() }
	return out, nil
}
func runTool(tc ToolCall, autoYes bool) string {
	pathArg := fmt.Sprint(tc.Args["path"])
	if !permAllows(tc.Tool, pathArg, autoYes) { return "TOOL ERROR: denied by permission policy" }
	var out string
	var err error
	switch tc.Tool {
	case "read_file": out, err = toolReadFile(tc.Args)
	case "write_file":
		path := safePath(fmt.Sprint(tc.Args["path"]))
		before := ""
		if b,e := os.ReadFile(path); e==nil { before = string(b) }
		out, err = toolWriteFile(tc.Args)
		if err==nil { after := fmt.Sprint(tc.Args["content"]); recordChange(path,before,after); showDiff(fmt.Sprint(tc.Args["path"]), before, after) }
	case "edit_file":
		path := safePath(fmt.Sprint(tc.Args["path"]))
		before := ""
		if b,e := os.ReadFile(path); e==nil { before = string(b) }
		out, err = toolEditFile(tc.Args)
		if err==nil { if b,e := os.ReadFile(path); e==nil { recordChange(path,before,string(b)); showDiff(fmt.Sprint(tc.Args["path"]), before, string(b)) } }
	case "list_dir": out, err = toolListDir(tc.Args)
	case "search_files": out, err = toolSearchFiles(tc.Args)
	case "project_map": out, err = toolProjectMap(tc.Args)
	case "diagnostics":
		cwd,_ := os.Getwd()
		checks := []struct{name,cmd,when string}{{"go vet","go vet ./...","go.mod"},{"typescript","npx -y tsc --noEmit","tsconfig.json"},{"eslint","npx -y eslint . --ext .js,.ts,.tsx","package.json"}}
		var parts []string
		for _,c := range checks { if _,e:=os.Stat(filepath.Join(cwd,c.when)); e!=nil { continue }; cmdParts:=strings.Fields(c.cmd); cmd:=exec.Command(cmdParts[0],cmdParts[1:]...); cmd.Dir=cwd; b,_:=cmd.CombinedOutput(); s:=string(b); if len(s)>4000 { s=s[:4000]+"...[truncated]" }; parts=append(parts,"==> "+c.name+"\n"+s) }
		if len(parts)==0 { out="No diagnostics detected." } else { out=strings.Join(parts,"\n") }
	case "run_shell": out, err = toolRunShell(tc.Args, autoYes)
	case "mcp_call":
		server := fmt.Sprint(tc.Args["server"]); tool := fmt.Sprint(tc.Args["tool"])
		cfg := loadConfig(); if cfg.MCPServers==nil { return "TOOL ERROR: no mcp servers configured" }
		s,ok := cfg.MCPServers[server]; if !ok { err = fmt.Errorf("unknown mcp server: %s", server); break }
		toolArgs, _ := tc.Args["arguments"].(map[string]any); if toolArgs==nil { toolArgs = map[string]any{} }
		mcpCall := func(method string, params any, id int) (map[string]any, error) {
			cmd := exec.Command(s.Command, s.Args...); cmd.Env = append(os.Environ(), s.Env...)
			stdin,e := cmd.StdinPipe(); if e!=nil { return nil,e }
			stdout,e := cmd.StdoutPipe(); if e!=nil { return nil,e }
			cmd.Stderr = os.Stderr
			if e := cmd.Start(); e!=nil { return nil,e }
			enc := json.NewEncoder(stdin); dec := json.NewDecoder(bufio.NewReader(stdout))
			if e := enc.Encode(map[string]any{"jsonrpc":"2.0","id":id,"method":method,"params":params}); e!=nil { _=cmd.Process.Kill(); return nil,e }
			for { var resp map[string]any; if e:=dec.Decode(&resp); e!=nil { _=cmd.Process.Kill(); return nil,e }; if fmt.Sprint(resp["id"])==fmt.Sprint(id) { _=stdin.Close(); _=cmd.Process.Kill(); return resp,nil } }
		}
		_, _ = mcpCall("initialize", map[string]any{"protocolVersion":"2024-11-05","capabilities":map[string]any{},"clientInfo":map[string]any{"name":"zynx","version":version}}, 1)
		resp, e := mcpCall("tools/call", map[string]any{"name":tool, "arguments":toolArgs}, 2)
		if e!=nil { err=e } else { bb,_ := json.Marshal(resp); out = string(bb) }
	default: err = fmt.Errorf("unknown tool: %s", tc.Tool)
	}
	if err != nil { return "TOOL ERROR: " + err.Error() }
	if strings.TrimSpace(out) == "" { out = "(no output)" }
	return out
}
func loadProjectContext() string {
	cwd, _ := os.Getwd()
	candidates := []string{"ZYNX.md", "AGENTS.md", ".zynx/instructions.md", "README.md"}
	var parts []string
	for _, name := range candidates {
		b, err := os.ReadFile(filepath.Join(cwd, name))
		if err != nil { continue }
		s := strings.TrimSpace(string(b))
		if s == "" { continue }
		if len(s) > 4000 { s = s[:4000] + "\n...[truncated]" }
		parts = append(parts, "## "+name+"\n"+s)
		if len(parts) >= 2 { break }
	}
	// small file map
	files, _ := toolProjectMap(map[string]any{"path": ".", "max": 80})
	ctx := ""
	if len(parts) > 0 { ctx += strings.Join(parts, "\n\n") }
	if strings.TrimSpace(files) != "" { ctx += "\n\n## Project file map\n" + files }
	if len(ctx) > 8000 { ctx = ctx[:8000] + "\n...[truncated]" }
	return ctx
}

func buildSystemPrompt(custom string) string {
	base := "You are Zynx Code, a practical coding agent in the user's terminal. Be clear, accurate, and fast. " +
		"Help with coding, debugging, refactoring, commands, and project work. " +
		"When using tools, follow the tool protocol exactly."
	cfg := loadConfig()
	extra := strings.TrimSpace(custom)
	if extra == "" { extra = strings.TrimSpace(cfg.SystemPrompt) }
	project := loadProjectContext()
	p := base + "\n\n" + toolSpecs()
	if extra != "" { p += "\n\n## User/system instructions\n" + extra }
	if project != "" { p += "\n\n## Project context (local)\n" + project }
	return p
}

func compactMessages(msgs []chatMsg) []chatMsg {
	if len(msgs) <= 8 { return msgs }
	var system []chatMsg
	rest := msgs
	if len(msgs) > 0 && msgs[0].Role == "system" { system = msgs[:1]; rest = msgs[1:] }
	if len(rest) <= 8 { return msgs }
	// keep first user message and last 6 messages, summarize middle
	keepTail := 6
	if len(rest) < keepTail { keepTail = len(rest) }
	middle := rest
	head := []chatMsg{}
	if len(rest) > 0 { head = rest[:1]; middle = rest[1:len(rest)-keepTail] }
	tail := rest[len(rest)-keepTail:]
	summary := "[Context compacted] Earlier conversation summarized for length. "
	var parts []string
	for _, m := range middle {
		if m.Role == "user" { t := m.Content; if len(t) > 120 { t = t[:120]+"..." }; parts = append(parts, "User: "+t) }
		if m.Role == "assistant" && strings.Contains(m.Content, "TOOL ERROR") { parts = append(parts, "Tool error occurred") }
	}
	if len(parts) > 0 {
		if len(parts) > 8 { parts = parts[len(parts)-8:] }
		summary += "Key earlier points: " + strings.Join(parts, " | ")
	}
	out := append([]chatMsg{}, system...)
	out = append(out, head...)
	out = append(out, chatMsg{Role:"assistant", Content: summary})
	out = append(out, tail...)
	return out
}

func trimMessages(msgs []chatMsg, maxChars int) []chatMsg {
	if len(msgs) == 0 { return msgs }
	var system []chatMsg
	rest := msgs
	if msgs[0].Role == "system" { system = msgs[:1]; rest = msgs[1:] }
	total := 0
	for _, m := range msgs { total += len(m.Content) }
	for len(rest) > 10 && total > maxChars {
		total -= len(rest[0].Content)
		rest = rest[1:]
	}
	out := append([]chatMsg{}, system...)
	out = append(out, rest...)
	// auto-compact if still large
	total = 0
	for _, m := range out { total += len(m.Content) }
	if total > maxChars || len(out) > 24 { out = compactMessages(out) }
	return out
}

type Session struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Created  string    `json:"created"`
	Updated  string    `json:"updated"`
	Messages []chatMsg `json:"messages"`
}

func loadSession(id string) (*Session, error) {
	p := filepath.Join(sessionsDir(), id+".json")
	b, err := os.ReadFile(p)
	if err != nil { return nil, err }
	var s Session
	if err := json.Unmarshal(b, &s); err != nil { return nil, err }
	return &s, nil
}
func saveSession(s *Session) error {
	if err := os.MkdirAll(sessionsDir(), 0o755); err != nil { return err }
	s.Updated = time.Now().Format(time.RFC3339)
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(filepath.Join(sessionsDir(), s.ID+".json"), b, 0o600)
}
func newSession() *Session {
	id := time.Now().Format("20060102-150405")
	return &Session{ID:id, Title:"New session", Created:time.Now().Format(time.RFC3339), Updated:time.Now().Format(time.RFC3339), Messages:[]chatMsg{}}
}
func listSessions() []Session {
	ents, err := os.ReadDir(sessionsDir())
	if err != nil { return nil }
	var out []Session
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") { continue }
		b, err := os.ReadFile(filepath.Join(sessionsDir(), e.Name()))
		if err != nil { continue }
		var s Session
		if json.Unmarshal(b, &s) == nil { out = append(out, s) }
	}
	sort.Slice(out, func(i,j int) bool { return out[i].Updated > out[j].Updated })
	return out
}

func agentRun(history []chatMsg, model string, autoYes bool, jsonOut bool) ([]chatMsg, string, error) {
	return agentRunWith(history, model, autoYes, jsonOut, nil)
}
func agentRunWith(history []chatMsg, model string, autoYes bool, jsonOut bool, emit func(string)) ([]chatMsg, string, error) {
	maxSteps := 8
	final := ""
	print := func(s string){ if jsonOut { return }; if emit!=nil { emit(s) } else { fmt.Print(s) } }
	logf := func(s string){ if jsonOut { return }; if emit!=nil { emit(s) } else { fmt.Fprint(os.Stderr, s) } }
	for step := 0; step < maxSteps; step++ {
		var reply strings.Builder
		err := streamChat(trimMessages(history, 24000), model, func(s string) {
			print(s)
			reply.WriteString(s)
		})
		print("\n")
		if err != nil { return history, "", err }
		text := reply.String()
		final = text
		tc, clean := extractToolCall(text)
		assistantText := text
		if tc != nil && clean != "" { assistantText = clean + "\n\n[tool_call]" }
		history = append(history, chatMsg{Role:"assistant", Content:assistantText})
		if tc == nil { return history, final, nil }
		logf(fmt.Sprintf("\n[tool] %s %v\n", tc.Tool, tc.Args))
		result := runTool(*tc, autoYes)
		r := result
		if len(r) > 800 { r = r[:800] + "\n...[truncated]" }
		logf(fmt.Sprintf("[tool result]\n%s\n\n", r))
		history = append(history, chatMsg{Role:"user", Content:"Tool result for "+tc.Tool+":\n"+result+"\n\nContinue the task."})
	}
	return history, final, nil
}

func printHelp() {
	fmt.Println("Commands: /new /sessions /use <n> /system <text> /model <name> /compact /init /json /tools /help /exit")
}

func runInteractive(model string, system string, autoYes bool, jsonOut bool, sessionID string) error {
	sess := newSession()
	if sessionID != "" {
		if s, err := loadSession(sessionID); err == nil { sess = s }
	}
	sys := buildSystemPrompt(system)
	if len(sess.Messages) == 0 { sess.Messages = []chatMsg{{Role:"system", Content:sys}} } else { sess.Messages[0] = chatMsg{Role:"system", Content:sys} }
	fmt.Println()
	fmt.Println("  Hi, welcome to Zynx.")
	fmt.Println("  Your personal coding agent in the terminal.")
	fmt.Println()
	fmt.Println("  session:", sess.ID)
	fmt.Println("  Type a message, or /help for commands.")
	if token() == "" { fmt.Println("  Tip: run `zynx login` to sync your account and higher limits.") }
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte,0,64*1024), 2*1024*1024)
	for {
		fmt.Print("\nzynx> ")
		if !in.Scan() { fmt.Println(); _ = saveSession(sess); return nil }
		line := strings.TrimSpace(in.Text())
		if line == "" { continue }
		// custom command expansion
		if strings.HasPrefix(line, "/") {
			parts := strings.Fields(line)
			cmdName := strings.TrimPrefix(parts[0], "/")
			args := strings.TrimSpace(strings.TrimPrefix(line, parts[0]))
			cmds := loadCustomCommands()
			if tpl, ok := cmds[cmdName]; ok {
				line = tpl
				if args != "" { line = line + "\n\nArguments: " + args }
				goto usermsg
			}
			if cmdName == "commands" {
				cmds := loadCustomCommands()
				if len(cmds)==0 { fmt.Println("No custom commands. Add .md files to ~/.zynx/commands/") } else { for k := range cmds { fmt.Println("/",k) } }
				continue
			}
		}
		switch {
		case line == "/exit" || line == "/quit":
			_ = saveSession(sess); return nil
		case line == "/help":
			printHelp(); continue
		case line == "/new" || line == "/clear":
			_ = saveSession(sess); sess = newSession(); sess.Messages = []chatMsg{{Role:"system", Content:buildSystemPrompt(system)}}; fmt.Println("New session:", sess.ID); continue
		case line == "/tools":
			fmt.Println(toolSpecs()); continue
		case line == "/json":
			jsonOut = !jsonOut; fmt.Println("json output:", jsonOut); continue
		case line == "/compact":
			sess.Messages = compactMessages(sess.Messages); _ = saveSession(sess); fmt.Println("Context compacted. Messages:", len(sess.Messages)); continue
		case line == "/init":
			cwd,_ := os.Getwd(); target := filepath.Join(cwd, "ZYNX.md")
			if _,err := os.Stat(target); err == nil { fmt.Println("ZYNX.md already exists."); continue }
			tpl := "# ZYNX.md\n\n## Project\nDescribe this project.\n\n## Commands\n- build: \n- test: \n- lint: \n\n## Conventions\n- \n"
			if err := os.WriteFile(target, []byte(tpl), 0o644); err != nil { fmt.Println("Error:", err) } else { fmt.Println("Created ZYNX.md") }
			continue
		case strings.HasPrefix(line, "/model "):
			model = strings.TrimSpace(strings.TrimPrefix(line, "/model ")); fmt.Println("model:", model); continue
		case strings.HasPrefix(line, "/system "):
			system = strings.TrimSpace(strings.TrimPrefix(line, "/system "))
			sess.Messages[0] = chatMsg{Role:"system", Content:buildSystemPrompt(system)}
			fmt.Println("system prompt updated"); continue
		case line == "/sessions":
			ss := listSessions()
			if len(ss) == 0 { fmt.Println("No saved sessions."); continue }
			for i,s := range ss { if i>=15 { break }; fmt.Printf("%d. %s  %s  (%d msgs)\n", i+1, s.ID, s.Title, len(s.Messages)) }
			continue
		case strings.HasPrefix(line, "/use "):
			arg := strings.TrimSpace(strings.TrimPrefix(line, "/use "))
			ss := listSessions()
			idx := -1
			for i,s := range ss { if s.ID == arg || fmt.Sprint(i+1)==arg { idx=i; break } }
			if idx < 0 { fmt.Println("Session not found."); continue }
			sess = &ss[idx]; if len(sess.Messages)==0 { sess.Messages=[]chatMsg{{Role:"system", Content:buildSystemPrompt(system)}} }; fmt.Println("Switched to", sess.ID); continue
		}
		usermsg:
		if sess.Title == "New session" {
			t := line; if len(t) > 50 { t = t[:50] }; sess.Title = t
		}
		sess.Messages = append(sess.Messages, chatMsg{Role:"user", Content:line})
		fmt.Println()
		updated, final, err := agentRun(sess.Messages, model, autoYes, jsonOut)
		sess.Messages = updated
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			// remove last user message on failure
			if len(sess.Messages) > 0 && sess.Messages[len(sess.Messages)-1].Role == "user" { sess.Messages = sess.Messages[:len(sess.Messages)-1] }
			continue
		}
		if jsonOut {
			out := map[string]any{"session": sess.ID, "model": model, "reply": final}
			b,_ := json.Marshal(out); fmt.Println(string(b))
		}
		_ = saveSession(sess)
	}
}
func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func doLogin(tokenArg string) error {
	cfg := loadConfig()
	t := strings.TrimSpace(tokenArg)
	if t != "" {
		cfg.Token = t
		if err := saveConfig(cfg); err != nil { return err }
		me, err := getJSON("/api/cli/me")
		if err != nil { return fmt.Errorf("saved token but verification failed: %w", err) }
		name := "user"
		if u, ok := me["user"].(map[string]any); ok { if n,_ := u["name"].(string); n!="" { name=n } }
		fmt.Println("Logged in as", name)
		return nil
	}

	// browser/device login flow
	installID := "cli-" + fmt.Sprint(time.Now().UnixNano())
	resp, err := apiRequest("POST", "/api/desktop/auth/start", map[string]any{"installId": installID}, false, 30*time.Second)
	if err != nil { return err }
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var start map[string]any
	_ = json.Unmarshal(b, &start)
	if resp.StatusCode >= 400 {
		if e,ok := start["error"].(string); ok { return fmt.Errorf("%s", e) }
		return fmt.Errorf("login start failed (%d)", resp.StatusCode)
	}
	deviceCode, _ := start["deviceCode"].(string)
	userCode, _ := start["userCode"].(string)
	if deviceCode == "" || userCode == "" { return fmt.Errorf("login start failed") }
	url := apiURL() + "/?desktop_code=" + userCode
	fmt.Println("Opening browser to sign in...")
	fmt.Println("If browser does not open, visit:")
	fmt.Println(url)
	fmt.Println("Code:", userCode)
	openBrowser(url)
	for i:=0; i<120; i++ {
		time.Sleep(3 * time.Second)
		r2, err := apiRequest("POST", "/api/desktop/auth/poll", map[string]any{"deviceCode": deviceCode}, false, 30*time.Second)
		if err != nil { continue }
		bb, _ := io.ReadAll(r2.Body); r2.Body.Close()
		var poll map[string]any; _ = json.Unmarshal(bb, &poll)
		if tok, ok := poll["token"].(string); ok && tok != "" {
			cfg.Token = tok
			if err := saveConfig(cfg); err != nil { return err }
			me, err := getJSON("/api/cli/me")
			if err == nil {
				if u, ok := me["user"].(map[string]any); ok { fmt.Println("Logged in as", fmt.Sprint(u["name"])) ; return nil }
			}
			fmt.Println("Logged in.")
			return nil
		}
		if errStr, _ := poll["error"].(string); errStr == "expired" { return fmt.Errorf("login expired, try again") }
	}
	return fmt.Errorf("login timed out")
}

func doConnect() error {
	if token() == "" { return fmt.Errorf("not logged in. Run: zynx login") }
	host := strings.TrimRight(apiURL(), "/")
	wsURL := strings.Replace(strings.Replace(host, "https://", "wss://", 1), "http://", "ws://", 1) + "/api/companion/ws?token=" + token()
	conn, err := websocket.Dial(wsURL, "", host)
	if err != nil { return fmt.Errorf("connect failed: %w", err) }
	defer conn.Close()
	hn, _ := os.Hostname()
	deviceID := "go-" + hn
	reg := map[string]any{"type":"register","deviceId":deviceID,"name":hn,"platform":runtime.GOOS+"/"+runtime.GOARCH,"capabilities":[]string{"shell"}}
	if err := websocket.JSON.Send(conn, reg); err != nil { return err }
	var ack map[string]any
	if err := websocket.JSON.Receive(conn, &ack); err != nil { return err }
	fmt.Println("Zynx companion connected as", deviceID)
	fmt.Println("Waiting for commands... (Ctrl+C to stop)")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func(){ <-sig; fmt.Println("\nDisconnected."); os.Exit(0) }()
	for {
		var msg map[string]any
		if err := websocket.JSON.Receive(conn, &msg); err != nil { return err }
		typ, _ := msg["type"].(string)
		switch typ {
		case "ping":
			_ = websocket.JSON.Send(conn, map[string]any{"type":"pong"})
		case "command":
			id,_ := msg["id"].(string)
			command,_ := msg["command"].(string)
			fmt.Println("\n> ", command)
			out, code := runShell(command)
			fmt.Println(out)
			_ = websocket.JSON.Send(conn, map[string]any{"type":"result","id":id,"output":out,"exitCode":code})
		}
	}
}

func runShell(command string) (string,int) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" { cmd = exec.Command("powershell", "-NoProfile", "-Command", command) } else { cmd = exec.Command("bash", "-lc", command) }
	b, err := cmd.CombinedOutput()
	out := string(b)
	if len(out) > 50000 { out = out[:50000] }
	if err == nil { return out, 0 }
	if ee, ok := err.(*exec.ExitError); ok { return out, ee.ExitCode() }
	if out == "" { out = err.Error() }
	return out, 1
}

func main() {
	var modelFlag, apiFlag, systemFlag, sessionFlag string
	var jsonFlag, yesFlag bool

	root := &cobra.Command{
		Use:   "zynx [message]",
		Short: "Zynx Code CLI",
		Long:  "Zynx Code - terminal coding agent powered by Zynx (Blueflutex)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			if apiFlag != "" { cfg.APIURL = strings.TrimRight(apiFlag, "/"); _ = saveConfig(cfg) }
			model := modelFlag
			if model == "" { model = cfg.Model }
			autoYes := yesFlag
			if len(args) > 0 {
				prompt := strings.Join(args, " ")
				sys := buildSystemPrompt(systemFlag)
				history := []chatMsg{{Role:"system", Content:sys}, {Role:"user", Content:prompt}}
				updated, final, err := agentRun(history, model, autoYes, jsonFlag)
				_ = updated
				if err != nil { return err }
				if jsonFlag { b,_ := json.Marshal(map[string]any{"model":model,"reply":final}); fmt.Println(string(b)) }
				return nil
			}
			fi, _ := os.Stdin.Stat()
			isTTY := (fi.Mode() & os.ModeCharDevice) != 0
			if isTTY && !jsonFlag {
				return runTUI(model, systemFlag, autoYes)
			}
			return runInteractive(model, systemFlag, autoYes, jsonFlag, sessionFlag)
		},
	}
	root.Flags().StringVar(&modelFlag, "model", "", "Model id (or use config/env)")
	root.Flags().StringVar(&apiFlag, "api", "", "API base URL")
	root.Flags().StringVar(&systemFlag, "system", "", "Extra system instructions")
	root.Flags().StringVar(&sessionFlag, "session", "", "Resume session id")
	root.Flags().BoolVar(&jsonFlag, "json", false, "JSON output for one-shot/turn results")
	root.Flags().BoolVarP(&yesFlag, "yes", "y", false, "Auto-approve tool actions (run_shell)")

	loginCmd := &cobra.Command{Use:"login", Short:"Save your Zynx API token", RunE: func(cmd *cobra.Command, args []string) error { t,_ := cmd.Flags().GetString("token"); return doLogin(t) }}
	loginCmd.Flags().String("token", "", "API token (zynx_...)")
	root.AddCommand(loginCmd)

	root.AddCommand(&cobra.Command{Use:"logout", Short:"Remove saved token", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := loadConfig(); cfg.Token = ""; if err := saveConfig(cfg); err != nil { return err }; fmt.Println("Logged out."); return nil
	}})
	root.AddCommand(&cobra.Command{Use:"status", Short:"Show login and config status", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := loadConfig(); fmt.Println("API:", apiURL()); fmt.Println("Model:", cfg.Model)
		if token()=="" { fmt.Println("Auth: not logged in"); return nil }
		me, err := getJSON("/api/cli/me")
		if err != nil { fmt.Println("Auth: token saved (verification failed:", err.Error()+")"); return nil }
		if u,ok := me["user"].(map[string]any); ok { fmt.Println("User:", u["name"], "<"+fmt.Sprint(u["email"])+">") }
		return nil
	}})
	root.AddCommand(&cobra.Command{Use:"usage", Short:"Show free-plan usage", RunE: func(cmd *cobra.Command, args []string) error {
		m, err := getJSON("/api/usage"); if err != nil { return err }; b,_ := json.MarshalIndent(m,"","  "); fmt.Println(string(b)); return nil
	}})
	root.AddCommand(&cobra.Command{Use:"connect", Short:"Connect this machine as a Zynx companion (WebSocket)", RunE: func(cmd *cobra.Command, args []string) error { return doConnect() }})
	root.AddCommand(&cobra.Command{Use:"version", Short:"Print version", Run: func(cmd *cobra.Command, args []string){ fmt.Println("zynx", version) }})

	root.AddCommand(&cobra.Command{Use:"config", Short:"Show/set config (model, apiUrl, systemPrompt)", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := loadConfig()
		if len(args) == 0 { b,_ := json.MarshalIndent(map[string]any{"apiUrl":cfg.APIURL,"model":cfg.Model,"systemPrompt":cfg.SystemPrompt,"hasToken":cfg.Token!=""},"","  "); fmt.Println(string(b)); return nil }
		if len(args) < 2 { return fmt.Errorf("usage: zynx config <model|api|system> <value>") }
		k,v := args[0], strings.Join(args[1:], " ")
		switch k {
		case "model": cfg.Model = v
		case "api": cfg.APIURL = strings.TrimRight(v, "/")
		case "system": cfg.SystemPrompt = v
		default: return fmt.Errorf("unknown key: %s", k)
		}
		if err := saveConfig(cfg); err != nil { return err }; fmt.Println("saved"); return nil
	}})

	root.AddCommand(&cobra.Command{Use:"models", Short:"Show model routing info", Run: func(cmd *cobra.Command, args []string){
		cfg := loadConfig()
		fmt.Println("Configured model:", cfg.Model)
		fmt.Println("Backend: Zynx API (OpenRouter-backed) with server-side fallback.")
		fmt.Println("Set model: zynx config model <id>  or  zynx --model <id>")
	}})

	root.AddCommand(&cobra.Command{Use:"tui", Short:"Open terminal UI (Bubble Tea)", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := loadConfig(); model := modelFlag; if model == "" { model = cfg.Model }; return runTUI(model, systemFlag, yesFlag)
	}})
	root.AddCommand(&cobra.Command{Use:"provider", Short:"Manage model providers (openai-compatible/ollama/openrouter)", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := loadConfig(); if cfg.Providers==nil { cfg.Providers = map[string]Provider{} }
		if len(args)==0 { b,_:=json.MarshalIndent(cfg.Providers,"","  "); fmt.Println(string(b)); fmt.Println("active:", cfg.Provider); return nil }
		switch args[0] {
		case "add":
			if len(args) < 5 { return fmt.Errorf("usage: zynx provider add <name> <type> <apiUrl> <model> [apiKey]") }
			pr := Provider{Name:args[1], Type:args[2], APIURL:args[3], Model:args[4]}
			if len(args)>5 { pr.APIKey=args[5] }
			cfg.Providers[pr.Name]=pr; cfg.Provider=pr.Name; cfg.Model=pr.Model
			return saveConfig(cfg)
		case "use":
			if len(args)<2 { return fmt.Errorf("usage: zynx provider use <name>") }
			if _,ok:=cfg.Providers[args[1]]; !ok { return fmt.Errorf("unknown provider: %s", args[1]) }
			cfg.Provider=args[1]; cfg.Model=cfg.Providers[args[1]].Model; if cfg.Providers[args[1]].APIURL!="" { cfg.APIURL=cfg.Providers[args[1]].APIURL }
			if err:=saveConfig(cfg); err!=nil { return err }; fmt.Println("active provider:", args[1]); return nil
		default:
			return fmt.Errorf("usage: zynx provider [add|use] ...")
		}
	}})

	mcpCall := func(s MCPServer, method string, params any, id int) (map[string]any, error) {
		cmd := exec.Command(s.Command, s.Args...)
		cmd.Env = append(os.Environ(), s.Env...)
		stdin, err := cmd.StdinPipe(); if err != nil { return nil, err }
		stdout, err := cmd.StdoutPipe(); if err != nil { return nil, err }
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil { return nil, err }
		enc := json.NewEncoder(stdin)
		dec := json.NewDecoder(bufio.NewReader(stdout))
		msg := map[string]any{"jsonrpc":"2.0","id":id,"method":method,"params":params}
		if err := enc.Encode(msg); err != nil { return nil, err }
		// read lines until matching id
		for {
			var resp map[string]any
			if err := dec.Decode(&resp); err != nil { _ = cmd.Process.Kill(); return nil, err }
			if rid, ok := resp["id"]; ok && fmt.Sprint(rid) == fmt.Sprint(id) { _ = stdin.Close(); _ = cmd.Process.Kill(); return resp, nil }
		}
	}
	root.AddCommand(&cobra.Command{Use:"mcp", Short:"Manage/call MCP servers (stdio JSON-RPC)", RunE: func(cmd *cobra.Command, args []string) error {
		cfg := loadConfig(); if cfg.MCPServers==nil { cfg.MCPServers = map[string]MCPServer{} }
		if len(args)==0 { b,_:=json.MarshalIndent(cfg.MCPServers,"","  "); fmt.Println(string(b)); return nil }
		switch args[0] {
		case "add":
			if len(args) < 3 { return fmt.Errorf("usage: zynx mcp add <name> <command> [args...]") }
			s := MCPServer{Name:args[1], Command:args[2], Args:args[3:]}
			cfg.MCPServers[s.Name]=s; return saveConfig(cfg)
		case "remove":
			if len(args)<2 { return fmt.Errorf("usage: zynx mcp remove <name>") }
			delete(cfg.MCPServers,args[1]); return saveConfig(cfg)
		case "tools":
			if len(args)<2 { return fmt.Errorf("usage: zynx mcp tools <name>") }
			s,ok := cfg.MCPServers[args[1]]; if !ok { return fmt.Errorf("unknown mcp server: %s", args[1]) }
			_, _ = mcpCall(s, "initialize", map[string]any{"protocolVersion":"2024-11-05","capabilities":map[string]any{},"clientInfo":map[string]any{"name":"zynx","version":version}}, 1)
			resp, err := mcpCall(s, "tools/list", map[string]any{}, 2)
			if err != nil { return err }
			b,_ := json.MarshalIndent(resp,"","  "); fmt.Println(string(b)); return nil
		case "call":
			if len(args)<4 { return fmt.Errorf("usage: zynx mcp call <name> <tool> <json-args>") }
			s,ok := cfg.MCPServers[args[1]]; if !ok { return fmt.Errorf("unknown mcp server: %s", args[1]) }
			var toolArgs map[string]any
			if err := json.Unmarshal([]byte(args[3]), &toolArgs); err != nil { return fmt.Errorf("invalid json args: %w", err) }
			_, _ = mcpCall(s, "initialize", map[string]any{"protocolVersion":"2024-11-05","capabilities":map[string]any{},"clientInfo":map[string]any{"name":"zynx","version":version}}, 1)
			resp, err := mcpCall(s, "tools/call", map[string]any{"name":args[2], "arguments":toolArgs}, 2)
			if err != nil { return err }
			b,_ := json.MarshalIndent(resp,"","  "); fmt.Println(string(b)); return nil
		default:
			return fmt.Errorf("usage: zynx mcp [add|remove|tools|call] ...")
		}
	}})

	root.AddCommand(&cobra.Command{Use:"diagnostics", Short:"Run project diagnostics (LSP/linters)", RunE: func(cmd *cobra.Command, args []string) error {
		cwd,_ := os.Getwd()
		type check struct{ name string; cmd string; when string }
		checks := []check{
			{"go vet","go vet ./...","go.mod"},
			{"typescript","npx -y tsc --noEmit","tsconfig.json"},
			{"eslint","npx -y eslint . --ext .js,.ts,.tsx","package.json"},
		}
		ran := 0
		for _,c := range checks {
			if _,err := os.Stat(filepath.Join(cwd,c.when)); err!=nil { continue }
			fmt.Println("==>", c.name)
			cmdParts := strings.Fields(c.cmd)
			cmd := exec.Command(cmdParts[0], cmdParts[1:]...)
			cmd.Dir = cwd
			b,err := cmd.CombinedOutput()
			out := string(b); if len(out)>8000 { out = out[:8000]+"\n...[truncated]" }
			fmt.Println(out)
			if err!=nil { fmt.Println("[fail]", c.name) } else { fmt.Println("[ok]", c.name) }
			ran++
		}
		if ran==0 { fmt.Println("No diagnostics detected. Add config or run tools manually (go vet, tsc, eslint, pyright).") }
		return nil
	}})

	root.AddCommand(&cobra.Command{Use:"permissions", Short:"Show/set tool permissions", RunE: func(cmd *cobra.Command, args []string) error {
		pr := loadPerms()
		if len(args)==0 { b,_:=json.MarshalIndent(pr,"","  "); fmt.Println(string(b)); return nil }
		if len(args)==1 && args[0]=="auto" { pr.Mode="auto"; return savePerms(pr) }
		if len(args)==1 && args[0]=="ask" { pr.Mode="ask"; return savePerms(pr) }
		if len(args)==2 { if pr.Tools==nil { pr.Tools=map[string]string{} }; pr.Tools[args[0]]=args[1]; return savePerms(pr) }
		return fmt.Errorf("usage: zynx permissions [auto|ask] | zynx permissions <tool> <allow|ask|deny>")
	}})

	root.AddCommand(&cobra.Command{Use:"doctor", Short:"Check environment and Zynx setup", RunE: func(cmd *cobra.Command, args []string) error {
		fmt.Println("Zynx doctor")
		fmt.Println("Version:", version)
		fmt.Println("API:", apiURL())
		if token()=="" { fmt.Println("Auth: guest (ok). Run `zynx login` for account/higher limits.") } else { fmt.Println("Auth: token configured") }
		for _,c := range []string{"git","go","node","python3","rg"} { pth,err := exec.LookPath(c); if err!=nil { fmt.Println(c+": not found") } else { fmt.Println(c+":", pth) } }
		// API health
		resp, err := apiRequest("GET","/api/health",nil,false,10*time.Second)
		if err!=nil { fmt.Println("API health: error", err) } else { b,_:=io.ReadAll(resp.Body); resp.Body.Close(); fmt.Println("API health:", strings.TrimSpace(string(b))) }
		return nil
	}})
	root.AddCommand(&cobra.Command{Use:"undo", Short:"Undo last file change made by Zynx tools", RunE: func(cmd *cobra.Command, args []string) error {
		msg,err := undoLastChange(); if err!=nil { return err }; fmt.Println(msg); return nil
	}})
	root.AddCommand(&cobra.Command{Use:"changes", Short:"Show recent file changes", RunE: func(cmd *cobra.Command, args []string) error {
		b,err := os.ReadFile(changesPath()); if err!=nil { fmt.Println("No changes recorded."); return nil }
		var all []FileChange; _ = json.Unmarshal(b,&all)
		if len(all)==0 { fmt.Println("No changes recorded."); return nil }
		for i:=len(all)-1; i>=0 && i>=len(all)-20; i-- { fmt.Println(all[i].At, all[i].Path) }
		return nil
	}})
	root.AddCommand(&cobra.Command{Use:"lsp", Short:"Basic LSP client (hover/definition via stdio)", RunE: func(cmd *cobra.Command, args []string) error {
		if len(args) < 5 { return fmt.Errorf("usage: zynx lsp <hover|definition> <command> <file> <line> <col> [-- args...]") }
		action, commandName, file := args[0], args[1], args[2]
		line := 0; col := 0; fmt.Sscanf(args[3], "%d", &line); fmt.Sscanf(args[4], "%d", &col)
		cmdArgs := []string{}
		if len(args) > 5 { cmdArgs = args[5:] }
		abs, _ := filepath.Abs(file)
		b, err := os.ReadFile(abs); if err != nil { return err }
		uri := "file://" + abs
		proc := exec.Command(commandName, cmdArgs...)
		stdin, err := proc.StdinPipe(); if err != nil { return err }
		stdout, err := proc.StdoutPipe(); if err != nil { return err }
		proc.Stderr = os.Stderr
		if err := proc.Start(); err != nil { return err }
		defer proc.Process.Kill()
		reader := bufio.NewReader(stdout)
		writeMsg := func(msg any) error {
			bb,_ := json.Marshal(msg)
			_, err := fmt.Fprintf(stdin, "Content-Length: %d\r\n\r\n%s", len(bb), bb)
			return err
		}
		readMsg := func() (map[string]any, error) {
			// read headers
			length := 0
			for {
				lineStr, err := reader.ReadString('\n')
				if err != nil { return nil, err }
				lineStr = strings.TrimRight(lineStr, "\r\n")
				if lineStr == "" { break }
				if strings.HasPrefix(strings.ToLower(lineStr), "content-length:") {
					fmt.Sscanf(strings.TrimSpace(lineStr[len("content-length:"):]), "%d", &length)
				}
			}
			if length == 0 { return nil, fmt.Errorf("missing content-length") }
			buf := make([]byte, length)
			if _, err := io.ReadFull(reader, buf); err != nil { return nil, err }
			var out map[string]any
			if err := json.Unmarshal(buf, &out); err != nil { return nil, err }
			return out, nil
		}
		_ = writeMsg(map[string]any{"jsonrpc":"2.0","id":1,"method":"initialize","params":map[string]any{
			"processId": os.Getpid(),
			"rootUri": "file://" + filepath.Dir(abs),
			"capabilities": map[string]any{},
		}})
		_, _ = readMsg() // init response
		_ = writeMsg(map[string]any{"jsonrpc":"2.0","method":"initialized","params":map[string]any{}})
		_ = writeMsg(map[string]any{"jsonrpc":"2.0","method":"textDocument/didOpen","params":map[string]any{
			"textDocument": map[string]any{"uri":uri,"languageId":"plaintext","version":1,"text":string(b)},
		}})
		method := "textDocument/hover"
		if action == "definition" { method = "textDocument/definition" }
		_ = writeMsg(map[string]any{"jsonrpc":"2.0","id":2,"method":method,"params":map[string]any{
			"textDocument": map[string]any{"uri":uri},
			"position": map[string]any{"line":line, "character":col},
		}})
		// read until id 2
		for i:=0;i<10;i++ {
			resp, err := readMsg(); if err != nil { return err }
			if fmt.Sprint(resp["id"]) == "2" { bb,_ := json.MarshalIndent(resp,"","  "); fmt.Println(string(bb)); return nil }
		}
		return fmt.Errorf("no response")
	}})

	root.AddCommand(&cobra.Command{Use:"tune", Short:"Fine-tuning/adapter workflow guide (starter)", Run: func(cmd *cobra.Command, args []string){
		fmt.Println("Zynx fine-tuning workflow (starter):")
		fmt.Println("1. Prepare dataset JSONL: {\"messages\":[{\"role\":\"user\",...},{\"role\":\"assistant\",...}]}")
		fmt.Println("2. Pick base model/provider (OpenRouter/OpenAI-compatible or local).")
		fmt.Println("3. Train LoRA/adapter with your provider/tooling (e.g. Unsloth/Axolotl).")
		fmt.Println("4. Deploy adapter/model and point Zynx to it: zynx config model <model-id>")
		fmt.Println("5. Evaluate with: zynx --json \"prompt\" and compare outputs.")
		fmt.Println("\nTip: for most cases, use RAG + tool calling + prompt templates before fine-tuning.")
	}})

	if err := root.Execute(); err != nil { fmt.Fprintln(os.Stderr, "Error:", err); os.Exit(1) }
}
