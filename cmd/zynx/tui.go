package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type streamMsg string
type doneMsg struct{ err error; reply string; history []chatMsg }
type statusMsg string
type filesTickMsg time.Time
type editorDoneMsg struct{ err error }

const filesRefresh = 1500 * time.Millisecond

func filesTick() tea.Cmd { return tea.Tick(filesRefresh, func(t time.Time) tea.Msg { return filesTickMsg(t) }) }

type tuiModel struct {
	vp       viewport.Model
	ta       textarea.Model
	messages []chatMsg
	history  []chatMsg
	model    string
	system   string
	autoYes  bool
	busy     bool
	status   string
	width    int
	height   int
	reply    strings.Builder
	// right-hand file explorer
	files      *fileTree
	showFiles  bool
	focusFiles bool
	preview    string // file being previewed in the main pane ("" = chat)
	sideW      int
}

func newTUI(model, system string, autoYes bool) tuiModel {
	ta := textarea.New()
	ta.Placeholder = "Message Zynx... (Enter to send, Ctrl+C to quit)"
	ta.Focus()
	ta.Prompt = "│ "
	ta.CharLimit = 8000
	ta.SetHeight(1)
	ta.ShowLineNumbers = false
	ta.KeyMap.InsertNewline.SetEnabled(false)
	vp := viewport.New(80, 20)
	sys := buildSystemPrompt(system)
	m := model
	if m == "" { m = "auto" }
	cwd, _ := os.Getwd()
	t := tuiModel{vp:vp, ta:ta, model:m, system:system, autoYes:autoYes, status:"ready", history: []chatMsg{{Role:"system", Content:sys}},
		files: newFileTree(cwd), showFiles: os.Getenv("ZYNX_FILES") != "0"}
	t.vp.SetContent(t.renderMessages())
	return t
}

func (m tuiModel) Init() tea.Cmd { return tea.Batch(textarea.Blink, filesTick()) }

// layout sizes the chat viewport and the file panel for the current window.
func (m *tuiModel) layout() {
	if m.width == 0 { return }
	headerH := 3
	footerH := 5
	vpH := m.height - headerH - footerH
	if vpH < 5 { vpH = 5 }
	m.sideW = 0
	if m.showFiles && m.width >= 90 {
		m.sideW = m.width * 30 / 100
		if m.sideW < 28 { m.sideW = 28 }
		if m.sideW > 48 { m.sideW = 48 }
	}
	m.vp.Width = m.width - m.sideW
	m.vp.Height = vpH
	m.ta.SetWidth(m.width - 4)
	m.refreshView(true)
}

// refreshView redraws the main pane: chat history, or a file preview.
func (m *tuiModel) refreshView(bottom bool) {
	if m.preview != "" {
		y := m.vp.YOffset
		m.vp.SetContent(renderPreview(m.files.root, m.preview, m.vp.Width))
		if !bottom { m.vp.SetYOffset(y) }
		return
	}
	m.vp.SetContent(m.renderMessages())
	if bottom { m.vp.GotoBottom() }
}

func (m *tuiModel) setFocusFiles(on bool) {
	m.focusFiles = on && m.sideW > 0
	if m.focusFiles { m.ta.Blur() } else { m.ta.Focus() }
}

// filesKey handles keys while the file panel has focus.
func (m tuiModel) filesKey(k string) (tea.Model, tea.Cmd) {
	t := m.files
	open, shut := true, false
	switch k {
	case "up", "k": t.move(-1)
	case "down", "j": t.move(1)
	case "pgup": t.move(-10)
	case "pgdown": t.move(10)
	case "home", "g": t.cursor = 0; t.clamp()
	case "end", "G": t.cursor = len(t.visible()) - 1; t.clamp()
	case "left", "h": t.toggle(&shut)
	case "right", "l", "enter", " ":
		var e ftEntry
		var isFile bool
		if k == "enter" || k == " " { e, isFile = t.toggle(nil) } else { e, isFile = t.toggle(&open) }
		if isFile {
			m.preview = e.Path
			m.vp.SetContent(renderPreview(t.root, e.Path, m.vp.Width))
			m.vp.GotoTop()
		}
	case "e":
		if e, ok := t.selected(); ok && !e.Dir {
			return m, tea.ExecProcess(editorCmd(filepath.Join(t.root, filepath.FromSlash(e.Path))), func(err error) tea.Msg { return editorDoneMsg{err} })
		}
	case "r": t.scan()
	}
	return m, nil
}

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		if m.focusFiles && m.sideW == 0 { m.setFocusFiles(false) }
		return m, nil
	case filesTickMsg:
		if m.sideW > 0 { m.files.scan() }
		return m, filesTick()
	case editorDoneMsg:
		m.files.scan()
		if msg.err != nil { m.status = "editor: " + msg.err.Error() }
		m.refreshView(false)
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "ctrl+b":
			m.showFiles = !m.showFiles
			if !m.showFiles { m.setFocusFiles(false) }
			m.layout()
			return m, nil
		case "tab":
			if m.sideW > 0 { m.setFocusFiles(!m.focusFiles); return m, nil }
		case "esc":
			if m.preview != "" { m.preview = ""; m.refreshView(true); return m, nil }
			if m.focusFiles { m.setFocusFiles(false); return m, nil }
		case "pgup", "pgdown", "ctrl+u", "ctrl+d":
			if !m.focusFiles || m.preview != "" && (msg.String() == "ctrl+u" || msg.String() == "ctrl+d") {
				var cmd tea.Cmd
				m.vp, cmd = m.vp.Update(msg)
				return m, cmd
			}
		}
		if m.focusFiles { return m.filesKey(msg.String()) }
		switch msg.String() {
		case "enter":
			if m.busy { return m, nil }
			text := strings.TrimSpace(m.ta.Value())
			if text == "" { return m, nil }
			m.ta.Reset()
			m.history = append(m.history, chatMsg{Role:"user", Content:text})
			m.busy = true
			m.status = "thinking..."
			m.reply.Reset()
			m.preview = ""
			m.refreshView(true)
			return m, m.streamCmd(text)
		}
	case doneMsg:
		m.busy = false
		if msg.err != nil {
			m.status = "error"
			m.history = append(m.history, chatMsg{Role:"assistant", Content:"Error: "+msg.err.Error()})
		} else {
			m.status = "ready"
			if len(msg.history) > 0 { m.history = msg.history } else { m.history = append(m.history, chatMsg{Role:"assistant", Content:msg.reply}) }
		}
		m.reply.Reset()
		m.files.scan()
		m.refreshView(m.preview == "")
		return m, nil
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	return m, cmd
}

func (m tuiModel) streamCmd(_ string) tea.Cmd {
	history := trimMessages(append([]chatMsg{}, m.history...), 24000)
	model := m.model
	autoYes := m.autoYes
	return func() tea.Msg {
		updated, final, err := agentRunWith(history, model, autoYes, false, func(s string){})
		return doneMsg{err: err, reply: final, history: updated}
	}
}

func (m tuiModel) renderMessages() string {
	var b strings.Builder
	accent := lipgloss.Color("#B1F55A")
	muted := lipgloss.Color("#7A7A7A")
	userC := lipgloss.Color("#7DD3FC")
	asstC := lipgloss.Color("#B1F55A")
	// welcome block when no user messages
	hasUser := false
	for _, msg := range m.history { if msg.Role == "user" { hasUser = true; break } }
	if !hasUser {
		logo := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("⚡ Zynx")
		sub := lipgloss.NewStyle().Foreground(muted).Render("Your personal coding agent")
		tip := lipgloss.NewStyle().Foreground(lipgloss.Color("#A1A1A1")).Render("Ask anything. Type a prompt below to start.")
		hints := lipgloss.NewStyle().Foreground(muted).Render("tips:  zynx \"fix this bug\"   •   /init   •   zynx login   •   zynx doctor")
		box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("#2A2A2A")).Padding(1,2).Render(logo + "\n" + sub + "\n\n" + tip + "\n" + hints)
		b.WriteString(box + "\n")
		return b.String()
	}

	for _, msg := range m.history {
		if msg.Role == "system" { continue }
		role := "you"
		color := userC
		if msg.Role == "assistant" { role = "zynx"; color = asstC }
		title := lipgloss.NewStyle().Bold(true).Foreground(color).Render(role)
		content := strings.TrimSpace(msg.Content)
		if len(content) > 6000 { content = content[:6000] + "\n...[truncated]" }
		// indent content
		lines := strings.Split(content, "\n")
		for i := range lines { lines[i] = "  " + lines[i] }
		b.WriteString(title + "\n" + strings.Join(lines, "\n") + "\n\n")
	}
	return b.String()
}

func (m tuiModel) View() string {
	accent := lipgloss.Color("#B1F55A")
	muted := lipgloss.Color("#6B6B6B")
	line := lipgloss.Color("#2A2A2A")
	w := m.width
	if w <= 0 { w = 80 }

	brand := lipgloss.NewStyle().Bold(true).Foreground(accent).Render(" Zynx ")
	model := lipgloss.NewStyle().Foreground(muted).Render("model: " + m.model)
	status := m.status
	statusColor := lipgloss.Color("#7A7A7A")
	if status == "thinking..." { statusColor = lipgloss.Color("#FBBF24") }
	if status == "error" { statusColor = lipgloss.Color("#F87171") }
	st := lipgloss.NewStyle().Foreground(statusColor).Render("● " + status)
	view := ""
	if m.preview != "" {
		view = "  " + lipgloss.NewStyle().Foreground(lipgloss.Color("#7DD3FC")).Render("preview: "+m.preview) + lipgloss.NewStyle().Foreground(muted).Render("  (esc back to chat)")
	}
	header := lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderBottom(true).BorderForeground(line).Width(w).Render(brand + "  " + model + "  " + st + view)

	inputBox := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0,1).Width(w-2).Render(m.ta.View())
	helpText := " enter send • ctrl+c quit • zynx login • zynx doctor"
	if m.sideW > 0 {
		helpText = " enter send • tab files • ctrl+b hide files • pgup/pgdn scroll • ctrl+c quit"
	} else if m.width > 0 && m.width < 90 && m.showFiles {
		helpText = " enter send • ctrl+c quit • widen the terminal to see files"
	} else if !m.showFiles {
		helpText = " enter send • ctrl+b show files • ctrl+c quit • zynx doctor"
	}
	help := lipgloss.NewStyle().Foreground(muted).Render(helpText)

	body := m.vp.View()
	if m.sideW > 0 {
		borderC := line
		if m.focusFiles { borderC = accent }
		panel := lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderLeft(true).BorderForeground(borderC).
			Width(m.sideW - 1).Height(m.vp.Height).MaxHeight(m.vp.Height).
			Render(m.files.render(m.sideW-1, m.vp.Height, m.focusFiles))
		left := lipgloss.NewStyle().Width(m.vp.Width).Height(m.vp.Height).MaxHeight(m.vp.Height).Render(body)
		body = lipgloss.JoinHorizontal(lipgloss.Top, left, panel)
	}

	return header + "\n" + body + "\n" + inputBox + "\n" + help
}

func runTUI(model, system string, autoYes bool) error {
	p := tea.NewProgram(newTUI(model, system, autoYes), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
