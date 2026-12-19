package main

import (
	"strings"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type streamMsg string
type doneMsg struct{ err error; reply string; history []chatMsg }
type statusMsg string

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
	t := tuiModel{vp:vp, ta:ta, model:m, system:system, autoYes:autoYes, status:"ready", history: []chatMsg{{Role:"system", Content:sys}}}
	vp.SetContent(t.renderMessages())
	return t
}

func (m tuiModel) Init() tea.Cmd { return textarea.Blink }

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		headerH := 3
		footerH := 5
		vpH := msg.Height - headerH - footerH
		if vpH < 5 { vpH = 5 }
		m.vp.Width = msg.Width
		m.vp.Height = vpH
		m.ta.SetWidth(msg.Width - 4)
		m.vp.SetContent(m.renderMessages())
		m.vp.GotoBottom()
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "enter":
			if m.busy { return m, nil }
			text := strings.TrimSpace(m.ta.Value())
			if text == "" { return m, nil }
			m.ta.Reset()
			m.history = append(m.history, chatMsg{Role:"user", Content:text})
			m.busy = true
			m.status = "thinking..."
			m.reply.Reset()
			m.vp.SetContent(m.renderMessages())
			m.vp.GotoBottom()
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
		m.vp.SetContent(m.renderMessages())
		m.vp.GotoBottom()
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
	header := lipgloss.NewStyle().BorderStyle(lipgloss.NormalBorder()).BorderBottom(true).BorderForeground(line).Width(w).Render(brand + "  " + model + "  " + st)

	inputBox := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(line).Padding(0,1).Width(w-2).Render(m.ta.View())
	help := lipgloss.NewStyle().Foreground(muted).Render(" enter send • ctrl+c quit • zynx login • zynx doctor")

	return header + "\n" + m.vp.View() + "\n" + inputBox + "\n" + help
}

func runTUI(model, system string, autoYes bool) error {
	p := tea.NewProgram(newTUI(model, system, autoYes), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
