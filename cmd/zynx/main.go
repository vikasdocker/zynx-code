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
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/net/websocket"
)

const version = "2.0.0"

type Config struct {
	APIURL string `json:"apiUrl"`
	Token  string `json:"token"`
}

func configPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".zynx", "config.json")
}
func loadConfig() Config {
	b, err := os.ReadFile(configPath())
	if err != nil {
		return Config{APIURL: "https://zynx.blueflutex.in"}
	}
	var c Config
	_ = json.Unmarshal(b, &c)
	if c.APIURL == "" {
		c.APIURL = "https://zynx.blueflutex.in"
	}
	c.APIURL = strings.TrimRight(c.APIURL, "/")
	return c
}
func saveConfig(c Config) error {
	p := configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(c, "", "  ")
	return os.WriteFile(p, b, 0o600)
}
func apiURL() string { return loadConfig().APIURL }
func token() string  { return strings.TrimSpace(loadConfig().Token) }

func apiRequest(method, path string, body any, auth bool) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, apiURL()+path, r)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		t := token()
		if t == "" {
			return nil, fmt.Errorf("not logged in. Run: zynx login")
		}
		req.Header.Set("Authorization", "Bearer "+t)
	}
	client := &http.Client{Timeout: 0}
	return client.Do(req)
}

func getJSON(path string) (map[string]any, error) {
	resp, err := apiRequest("GET", path, nil, true)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if resp.StatusCode >= 400 {
		if e, ok := m["error"].(string); ok && e != "" {
			return nil, fmt.Errorf("%s", e)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return m, nil
}

type chatMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

func streamChat(messages []chatMsg, onDelta func(string)) error {
	payload := map[string]any{"messages": messages, "stream": true}
	resp, err := apiRequest("POST", "/api/cli/chat", payload, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		if e, ok := m["error"].(string); ok && e != "" {
			return fmt.Errorf("%s", e)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			if data == "[DONE]" {
				return nil
			}
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			continue
		}
		if t, _ := ev["type"].(string); t == "error" {
			if e, _ := ev["error"].(string); e != "" {
				return fmt.Errorf("%s", e)
			}
		}
		choices, _ := ev["choices"].([]any)
		if len(choices) > 0 {
			ch, _ := choices[0].(map[string]any)
			delta, _ := ch["delta"].(map[string]any)
			if txt, _ := delta["content"].(string); txt != "" {
				onDelta(txt)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}

func runInteractive() error {
	if token() == "" {
		return fmt.Errorf("not logged in. Run: zynx login")
	}
	fmt.Println("Zynx Code (Go) v" + version)
	fmt.Println("Type your message. Commands: /new /exit /help")
	history := []chatMsg{}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for {
		fmt.Print("\nzynx> ")
		if !in.Scan() {
			fmt.Println()
			return nil
		}
		line := strings.TrimSpace(in.Text())
		if line == "" {
			continue
		}
		switch line {
		case "/exit", "/quit":
			return nil
		case "/new", "/clear":
			history = nil
			fmt.Println("New session.")
			continue
		case "/help":
			fmt.Println("Commands: /new /exit /help")
			continue
		}
		history = append(history, chatMsg{Role: "user", Content: line})
		fmt.Println()
		var reply strings.Builder
		err := streamChat(history, func(s string) {
			fmt.Print(s)
			reply.WriteString(s)
		})
		fmt.Println()
		if err != nil {
			fmt.Fprintln(os.Stderr, "Error:", err)
			// remove failed user turn from history
			if len(history) > 0 {
				history = history[:len(history)-1]
			}
			continue
		}
		if reply.Len() > 0 {
			history = append(history, chatMsg{Role: "assistant", Content: reply.String()})
		}
		// keep history bounded
		if len(history) > 60 {
			history = history[len(history)-60:]
		}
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
	if t == "" {
		return fmt.Errorf("token required")
	}
	cfg.Token = t
	if err := saveConfig(cfg); err != nil {
		return err
	}
	me, err := getJSON("/api/cli/me")
	if err != nil {
		return fmt.Errorf("saved token but verification failed: %w", err)
	}
	name := ""
	if u, ok := me["user"].(map[string]any); ok {
		name, _ = u["name"].(string)
	}
	if name == "" {
		name = "user"
	}
	fmt.Println("Logged in as", name)
	return nil
}

func doConnect() error {
	if token() == "" {
		return fmt.Errorf("not logged in. Run: zynx login")
	}
	host := strings.TrimRight(apiURL(), "/")
	wsURL := strings.Replace(strings.Replace(host, "https://", "wss://", 1), "http://", "ws://", 1) + "/api/companion/ws?token=" + token()
	origin := host
	conn, err := websocket.Dial(wsURL, "", origin)
	if err != nil {
		return fmt.Errorf("connect failed: %w", err)
	}
	defer conn.Close()

	hn, _ := os.Hostname()
	deviceID := "go-" + hn
	reg := map[string]any{
		"type":     "register",
		"deviceId": deviceID,
		"name":     hn,
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
		"capabilities": []string{"shell"},
	}
	if err := websocket.JSON.Send(conn, reg); err != nil {
		return err
	}
	var ack map[string]any
	if err := websocket.JSON.Receive(conn, &ack); err != nil {
		return err
	}
	fmt.Println("Zynx companion connected as", deviceID)
	fmt.Println("Waiting for commands... (Ctrl+C to stop)")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() { <-sig; fmt.Println("\nDisconnected."); os.Exit(0) }()

	for {
		var msg map[string]any
		if err := websocket.JSON.Receive(conn, &msg); err != nil {
			return err
		}
		typ, _ := msg["type"].(string)
		switch typ {
		case "ping":
			_ = websocket.JSON.Send(conn, map[string]any{"type": "pong"})
		case "command":
			id, _ := msg["id"].(string)
			command, _ := msg["command"].(string)
			fmt.Println("\n> ", command)
			out, code := runShell(command)
			fmt.Println(out)
			_ = websocket.JSON.Send(conn, map[string]any{
				"type":     "result",
				"id":       id,
				"output":   out,
				"exitCode": code,
			})
		}
	}
}

func runShell(command string) (string, int) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("powershell", "-NoProfile", "-Command", command)
	} else {
		cmd = exec.Command("bash", "-lc", command)
	}
	b, err := cmd.CombinedOutput()
	out := string(b)
	if len(out) > 50000 {
		out = out[:50000]
	}
	if err == nil {
		return out, 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return out, ee.ExitCode()
	}
	if out == "" {
		out = err.Error()
	}
	return out, 1
}

func main() {
	root := &cobra.Command{
		Use:   "zynx",
		Short: "Zynx Code CLI",
		Long:  "Zynx Code - terminal coding agent powered by Zynx (Blueflutex)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				// one-shot prompt
				if token() == "" {
					return fmt.Errorf("not logged in. Run: zynx login")
				}
				prompt := strings.Join(args, " ")
				msgs := []chatMsg{{Role: "user", Content: prompt}}
				return streamChat(msgs, func(s string) { fmt.Print(s) })
			}
			return runInteractive()
		},
	}

	root.AddCommand(&cobra.Command{
		Use:   "login",
		Short: "Save your Zynx API token",
		RunE: func(cmd *cobra.Command, args []string) error {
			t, _ := cmd.Flags().GetString("token")
			return doLogin(t)
		},
	})
	root.Commands()[len(root.Commands())-1].Flags().String("token", "", "API token (zynx_...)")

	root.AddCommand(&cobra.Command{
		Use:   "logout",
		Short: "Remove saved token",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			cfg.Token = ""
			if err := saveConfig(cfg); err != nil {
				return err
			}
			fmt.Println("Logged out.")
			return nil
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "status",
		Short: "Show login and config status",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadConfig()
			fmt.Println("API:", cfg.APIURL)
			if cfg.Token == "" {
				fmt.Println("Auth: not logged in")
				return nil
			}
			me, err := getJSON("/api/cli/me")
			if err != nil {
				fmt.Println("Auth: token saved (verification failed:", err.Error()+")")
				return nil
			}
			if u, ok := me["user"].(map[string]any); ok {
				fmt.Println("User:", u["name"], "<"+fmt.Sprint(u["email"])+">")
			}
			return nil
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "usage",
		Short: "Show free-plan usage",
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := getJSON("/api/usage")
			if err != nil {
				return err
			}
			b, _ := json.MarshalIndent(m, "", "  ")
			fmt.Println(string(b))
			return nil
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "connect",
		Short: "Connect this machine as a Zynx companion (WebSocket)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return doConnect()
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "version",
		Short: "Print version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Println("zynx", version)
		},
	})

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
