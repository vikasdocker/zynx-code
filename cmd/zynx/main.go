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

const version = "2.1.0"

type Config struct {
	APIURL       string `json:"apiUrl"`
	Token        string `json:"token"`
	Model        string `json:"model,omitempty"`
	SystemPrompt string `json:"systemPrompt,omitempty"`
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

func streamChat(messages []chatMsg, model string, onDelta func(string)) error {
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
- write_file {path, content} -> writes file
- list_dir {path?, max?} -> lists directory
- search_files {query, path?, max?} -> ripgrep/grep search results
- run_shell {command} -> runs shell command (requires confirmation unless --yes)
- project_map {path?, max?} -> quick project file map
Rules: Use tools for real file/system tasks. After tool result, continue. When done, answer normally (no tool block). Never invent tool results.`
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
	if !autoYes {
		fmt.Fprintf(os.Stderr, "\n[tool] run_shell: %s\nAllow? [y/N]: ", command)
		reader := bufio.NewReader(os.Stdin)
		line, _ := reader.ReadString('\n')
		line = strings.TrimSpace(strings.ToLower(line))
		if line != "y" && line != "yes" { return "denied by user", nil }
	}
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
	var out string
	var err error
	switch tc.Tool {
	case "read_file": out, err = toolReadFile(tc.Args)
	case "write_file": out, err = toolWriteFile(tc.Args)
	case "list_dir": out, err = toolListDir(tc.Args)
	case "search_files": out, err = toolSearchFiles(tc.Args)
	case "project_map": out, err = toolProjectMap(tc.Args)
	case "run_shell": out, err = toolRunShell(tc.Args, autoYes)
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

func trimMessages(msgs []chatMsg, maxChars int) []chatMsg {
	if len(msgs) == 0 { return msgs }
	// keep system (first) if present
	var system []chatMsg
	rest := msgs
	if msgs[0].Role == "system" { system = msgs[:1]; rest = msgs[1:] }
	// drop oldest until under budget
	total := 0
	for _, m := range msgs { total += len(m.Content) }
	for len(rest) > 6 && total > maxChars {
		total -= len(rest[0].Content)
		rest = rest[1:]
	}
	out := append([]chatMsg{}, system...)
	out = append(out, rest...)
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
	maxSteps := 8
	final := ""
	for step := 0; step < maxSteps; step++ {
		var reply strings.Builder
		err := streamChat(trimMessages(history, 24000), model, func(s string) {
			if !jsonOut { fmt.Print(s) }
			reply.WriteString(s)
		})
		if !jsonOut { fmt.Println() }
		if err != nil { return history, "", err }
		text := reply.String()
		final = text
		tc, clean := extractToolCall(text)
		// store assistant message (cleaned of tool block if present)
		assistantText := text
		if tc != nil && clean != "" { assistantText = clean + "\n\n[tool_call]" }
		history = append(history, chatMsg{Role:"assistant", Content:assistantText})
		if tc == nil { return history, final, nil }
		// execute tool
		if !jsonOut { fmt.Fprintf(os.Stderr, "\n[tool] %s %v\n", tc.Tool, tc.Args) }
		result := runTool(*tc, autoYes)
		if !jsonOut {
			r := result
			if len(r) > 800 { r = r[:800] + "\n...[truncated]" }
			fmt.Fprintf(os.Stderr, "[tool result]\n%s\n\n", r)
		}
		history = append(history, chatMsg{Role:"user", Content:"Tool result for "+tc.Tool+":\n"+result+"\n\nContinue the task."})
	}
	return history, final, nil
}

func printHelp() {
	fmt.Println("Commands: /new /sessions /use <n> /system <text> /model <name> /json /tools /help /exit")
}

func runInteractive(model string, system string, autoYes bool, jsonOut bool, sessionID string) error {
	if token() == "" { return fmt.Errorf("not logged in. Run: zynx login") }
	sess := newSession()
	if sessionID != "" {
		if s, err := loadSession(sessionID); err == nil { sess = s }
	}
	sys := buildSystemPrompt(system)
	if len(sess.Messages) == 0 { sess.Messages = []chatMsg{{Role:"system", Content:sys}} } else { sess.Messages[0] = chatMsg{Role:"system", Content:sys} }
	fmt.Println("Zynx Code (Go) v"+version+"  session:", sess.ID)
	fmt.Println("Type message. /help for commands.")
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte,0,64*1024), 2*1024*1024)
	for {
		fmt.Print("\nzynx> ")
		if !in.Scan() { fmt.Println(); _ = saveSession(sess); return nil }
		line := strings.TrimSpace(in.Text())
		if line == "" { continue }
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
func doLogin(tokenArg string) error {
	cfg := loadConfig()
	t := strings.TrimSpace(tokenArg)
	if t == "" {
		fmt.Print("Enter your Zynx API token: ")
		reader := bufio.NewReader(os.Stdin)
		line, _ := reader.ReadString('\n')
		t = strings.TrimSpace(line)
	}
	if t == "" { return fmt.Errorf("token required") }
	cfg.Token = t
	if err := saveConfig(cfg); err != nil { return err }
	me, err := getJSON("/api/cli/me")
	if err != nil { return fmt.Errorf("saved token but verification failed: %w", err) }
	name := "user"
	if u, ok := me["user"].(map[string]any); ok { if n,_ := u["name"].(string); n!="" { name=n } }
	fmt.Println("Logged in as", name)
	return nil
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
				if token() == "" { return fmt.Errorf("not logged in. Run: zynx login") }
				prompt := strings.Join(args, " ")
				sys := buildSystemPrompt(systemFlag)
				history := []chatMsg{{Role:"system", Content:sys}, {Role:"user", Content:prompt}}
				updated, final, err := agentRun(history, model, autoYes, jsonFlag)
				_ = updated
				if err != nil { return err }
				if jsonFlag { b,_ := json.Marshal(map[string]any{"model":model,"reply":final}); fmt.Println(string(b)) }
				return nil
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
