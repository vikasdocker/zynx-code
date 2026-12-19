package main

import (
	"fmt"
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
	ta.Placeholder = "Ask Zynx... (Enter send, Ctrl+J newline, Ctrl+C quit)"
	ta.Focus()
	ta.Prompt = "› "
	ta.CharLimit = 8000
	ta.SetHeight(3)
	ta.ShowLineNumbers = false
	vp := viewport.New(80, 20)
	vp.SetContent("Zynx TUI v"+version+"\n\nHi, welcome to Zynx.\nYour personal coding agent.\n\nType a message and press Enter. Ctrl+C quit.")
	sys := buildSystemPrompt(system)
	return tuiModel{vp:vp, ta:ta, model:model, system:system, autoYes:autoYes, status:"ready", history: []chatMsg{{Role:"system", Content:sys}}}
}

func (m tuiModel) Init() tea.Cmd { return textarea.Blink }

func (m tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.vp.Width = msg.Width
		m.vp.Height = msg.Height - 7
		m.ta.SetWidth(msg.Width)
		m.vp.SetContent(m.renderMessages())
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "enter":
			if m.busy { break }
			text := strings.TrimSpace(m.ta.Value())
			if text == "" { break }
			m.ta.Reset()
			m.history = append(m.history, chatMsg{Role:"user", Content:text})
			m.busy = true
			m.status = "thinking..."
			m.reply.Reset()
			m.vp.SetContent(m.renderMessages())
			m.vp.GotoBottom()
			return m, m.streamCmd(text)
		}
	case streamMsg:
		m.reply.WriteString(string(msg))
		m.status = "streaming..."
		m.vp.SetContent(m.renderMessages() + "\n\nAssistant:\n" + m.reply.String())
		m.vp.GotoBottom()
	case doneMsg:
		m.busy = false
		if msg.err != nil {
			m.status = "error: " + msg.err.Error()
			m.history = append(m.history, chatMsg{Role:"assistant", Content:"[error] "+msg.err.Error()})
		} else {
			m.status = "ready"
			if len(msg.history) > 0 { m.history = msg.history } else { m.history = append(m.history, chatMsg{Role:"assistant", Content:msg.reply}) }
		}
		m.reply.Reset()
		m.vp.SetContent(m.renderMessages())
		m.vp.GotoBottom()
	case statusMsg:
		m.status = string(msg)
	}
	var cmd tea.Cmd
	m.ta, cmd = m.ta.Update(msg)
	cmds = append(cmds, cmd)
	var cmd2 tea.Cmd
	m.vp, cmd2 = m.vp.Update(msg)
	cmds = append(cmds, cmd2)
	return m, tea.Batch(cmds...)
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
	header := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("10")).Render("Zynx") +
		lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render("  model:"+m.model+"  "+m.status)
	b.WriteString(header + "\n\n")
	for _, msg := range m.history {
		if msg.Role == "system" { continue }
		role := "You"
		color := lipgloss.Color("12")
		if msg.Role == "assistant" { role = "Zynx"; color = lipgloss.Color("10") }
		title := lipgloss.NewStyle().Bold(true).Foreground(color).Render(role)
		content := msg.Content
		if len(content) > 4000 { content = content[:4000] + "\n...[truncated]" }
		b.WriteString(title + "\n" + content + "\n\n")
	}
	return b.String()
}

func (m tuiModel) View() string {
	status := lipgloss.NewStyle().Foreground(lipgloss.Color("8")).Render(" " + m.status + "  |  Enter send  Ctrl+C quit  |  zynx doctor  zynx login ")
	return fmt.Sprintf("%s\n%s\n%s", m.vp.View(), m.ta.View(), status)
}

func runTUI(model, system string, autoYes bool) error {
	p := tea.NewProgram(newTUI(model, system, autoYes), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
