package main

// Right-hand file explorer for the Zynx TUI: shows the working directory,
// marks files the agent created (+) or changed (●) during this session, and
// lets the user preview a file or open it in $EDITOR.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
)

const (
	ftMaxEntries   = 3000
	ftMaxDepth     = 10
	ftPreviewBytes = 256 * 1024
)

var ftSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, ".next": true, ".nuxt": true,
	"target": true, "__pycache__": true, ".venv": true, "venv": true, ".idea": true, ".cache": true, "coverage": true,
	".gradle": true, ".terraform": true, ".svelte-kit": true, ".turbo": true,
}

type ftEntry struct {
	Path  string // slash-separated, relative to root
	Name  string
	Dir   bool
	Depth int
	Mod   time.Time
	Size  int64
}

type ftState int

const (
	ftSame ftState = iota
	ftNew
	ftChanged
)

type fileTree struct {
	root      string
	entries   []ftEntry
	baseline  map[string]time.Time // modtimes when the TUI started
	expanded  map[string]bool
	autoOpen  map[string]bool // dirs auto-expanded for changed files (only once)
	cursor    int
	offset    int
	truncated bool
	lastScan  time.Time
	ready     bool // baseline recorded
}

func newFileTree(root string) *fileTree {
	t := &fileTree{root: root, baseline: map[string]time.Time{}, expanded: map[string]bool{}, autoOpen: map[string]bool{}}
	t.scan()
	for _, e := range t.entries {
		t.baseline[e.Path] = e.Mod
	}
	t.ready = true
	return t
}

func (t *fileTree) scan() {
	var out []ftEntry
	t.truncated = false
	var walk func(rel string, depth int)
	walk = func(rel string, depth int) {
		if depth > ftMaxDepth || len(out) >= ftMaxEntries {
			return
		}
		list, err := os.ReadDir(filepath.Join(t.root, filepath.FromSlash(rel)))
		if err != nil {
			return
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].IsDir() != list[j].IsDir() {
				return list[i].IsDir()
			}
			return strings.ToLower(list[i].Name()) < strings.ToLower(list[j].Name())
		})
		for _, d := range list {
			name := d.Name()
			if name == ".DS_Store" || (d.IsDir() && ftSkipDirs[name]) || d.Type()&os.ModeSymlink != 0 {
				continue
			}
			if len(out) >= ftMaxEntries {
				t.truncated = true
				return
			}
			info, err := d.Info()
			if err != nil {
				continue
			}
			p := name
			if rel != "" {
				p = rel + "/" + name
			}
			out = append(out, ftEntry{Path: p, Name: name, Dir: d.IsDir(), Depth: depth, Mod: info.ModTime(), Size: info.Size()})
			if d.IsDir() {
				walk(p, depth+1)
			}
		}
	}
	walk("", 0)
	t.entries = out
	t.lastScan = time.Now()
	// reveal files the agent touched: expand their parent folders once
	for _, e := range t.entries {
		if !t.ready || e.Dir || t.state(e) == ftSame {
			continue
		}
		for d := ftParent(e.Path); d != ""; d = ftParent(d) {
			if !t.autoOpen[d] {
				t.autoOpen[d] = true
				t.expanded[d] = true
			}
		}
	}
	t.clamp()
}

func ftParent(p string) string {
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[:i]
	}
	return ""
}

func (t *fileTree) state(e ftEntry) ftState {
	if e.Dir {
		return ftSame
	}
	old, ok := t.baseline[e.Path]
	if !ok {
		return ftNew
	}
	if !old.Equal(e.Mod) {
		return ftChanged
	}
	return ftSame
}

// changedCount returns how many files were created / modified this session.
func (t *fileTree) changedCount() (created, changed int) {
	for _, e := range t.entries {
		switch t.state(e) {
		case ftNew:
			created++
		case ftChanged:
			changed++
		}
	}
	return
}

// visible returns the entries whose ancestors are all expanded.
func (t *fileTree) visible() []ftEntry {
	vis := make([]ftEntry, 0, len(t.entries))
	for _, e := range t.entries {
		ok := true
		for d := ftParent(e.Path); d != ""; d = ftParent(d) {
			if !t.expanded[d] {
				ok = false
				break
			}
		}
		if ok {
			vis = append(vis, e)
		}
	}
	return vis
}

func (t *fileTree) clamp() {
	n := len(t.visible())
	if t.cursor >= n {
		t.cursor = n - 1
	}
	if t.cursor < 0 {
		t.cursor = 0
	}
}

func (t *fileTree) move(delta int) { t.cursor += delta; t.clamp() }

func (t *fileTree) selected() (ftEntry, bool) {
	vis := t.visible()
	if t.cursor < 0 || t.cursor >= len(vis) {
		return ftEntry{}, false
	}
	return vis[t.cursor], true
}

// toggle expands/collapses the selected dir; returns the file if a file is selected.
func (t *fileTree) toggle(open *bool) (ftEntry, bool) {
	e, ok := t.selected()
	if !ok {
		return e, false
	}
	if e.Dir {
		if open != nil {
			if !*open && !t.expanded[e.Path] && ftParent(e.Path) != "" {
				// collapse on a closed folder jumps to its parent, like VS Code
				t.selectPath(ftParent(e.Path))
				return e, false
			}
			t.expanded[e.Path] = *open
		} else {
			t.expanded[e.Path] = !t.expanded[e.Path]
		}
		t.clamp()
		return e, false
	}
	if open != nil && !*open {
		if p := ftParent(e.Path); p != "" {
			t.selectPath(p)
		}
		return e, false
	}
	return e, true
}

func (t *fileTree) selectPath(p string) {
	for i, e := range t.visible() {
		if e.Path == p {
			t.cursor = i
			return
		}
	}
}

func (t *fileTree) render(width, height int, focused bool) string {
	accent := lipgloss.Color("#B1F55A")
	muted := lipgloss.Color("#6B6B6B")
	text := lipgloss.Color("#D4D4D4")
	dirC := lipgloss.Color("#7DD3FC")
	newC := lipgloss.Color("#4ADE80")
	chgC := lipgloss.Color("#FBBF24")
	if width < 10 {
		width = 10
	}
	titleColor := muted
	if focused {
		titleColor = accent
	}
	created, changed := t.changedCount()
	title := lipgloss.NewStyle().Bold(true).Foreground(titleColor).Render(" FILES")
	summary := ""
	if created+changed > 0 {
		summary = lipgloss.NewStyle().Foreground(newC).Render(fmt.Sprintf(" +%d", created)) + lipgloss.NewStyle().Foreground(chgC).Render(fmt.Sprintf(" ●%d", changed))
	}
	rootName := filepath.Base(t.root)
	lines := []string{title + summary, lipgloss.NewStyle().Foreground(muted).Render(" " + ftTrunc(rootName+"/", width-2))}

	body := height - len(lines) - 1
	if body < 1 {
		body = 1
	}
	vis := t.visible()
	if t.cursor < t.offset {
		t.offset = t.cursor
	}
	if t.cursor >= t.offset+body {
		t.offset = t.cursor - body + 1
	}
	if t.offset > len(vis)-body {
		t.offset = len(vis) - body
	}
	if t.offset < 0 {
		t.offset = 0
	}
	if len(vis) == 0 {
		lines = append(lines, lipgloss.NewStyle().Foreground(muted).Render("  (empty folder)"))
	}
	for i := t.offset; i < len(vis) && i < t.offset+body; i++ {
		e := vis[i]
		indent := strings.Repeat("  ", e.Depth)
		icon := "  "
		color := text
		if e.Dir {
			icon = "▸ "
			if t.expanded[e.Path] {
				icon = "▾ "
			}
			color = dirC
		}
		mark := " "
		markStyle := lipgloss.NewStyle()
		switch t.state(e) {
		case ftNew:
			mark, markStyle = "+", markStyle.Foreground(newC)
		case ftChanged:
			mark, markStyle = "●", markStyle.Foreground(chgC)
		}
		name := ftTrunc(e.Name, width-3-len([]rune(indent))-2)
		row := " " + indent + icon + name
		pad := width - 2 - lipgloss.Width(row)
		if pad < 0 {
			pad = 0
		}
		style := lipgloss.NewStyle().Foreground(color)
		if mark != " " && !e.Dir {
			style = style.Foreground(markStyle.GetForeground())
		}
		if i == t.cursor && focused {
			style = style.Background(lipgloss.Color("#2A2F22")).Bold(true)
		} else if i == t.cursor {
			style = style.Background(lipgloss.Color("#1E1E1E"))
		}
		lines = append(lines, style.Render(row+strings.Repeat(" ", pad))+markStyle.Render(mark))
	}
	if t.truncated {
		lines = append(lines, lipgloss.NewStyle().Foreground(muted).Render(fmt.Sprintf("  … first %d entries", ftMaxEntries)))
	}
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	if len(lines) > height-1 {
		lines = lines[:height-1]
	}
	hint := "tab focus · ctrl+b hide"
	if focused {
		hint = "↑↓ move · ⏎ open · e edit · esc back"
	}
	lines = append(lines, lipgloss.NewStyle().Foreground(muted).Render(" "+ftTrunc(hint, width-2)))
	return strings.Join(lines, "\n")
}

func ftTrunc(s string, n int) string {
	if n < 2 {
		n = 2
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// renderPreview returns a read-only view of a file with line numbers.
func renderPreview(root, rel string, width int) string {
	muted := lipgloss.Color("#5A5A5A")
	path := filepath.Join(root, filepath.FromSlash(rel))
	f, err := os.Open(path)
	if err != nil {
		return "  cannot open " + rel + ": " + err.Error()
	}
	defer f.Close()
	buf := make([]byte, ftPreviewBytes+1)
	n, _ := f.Read(buf)
	buf = buf[:n]
	truncated := n > ftPreviewBytes
	if truncated {
		buf = buf[:ftPreviewBytes]
	}
	if bytes.IndexByte(buf, 0) >= 0 {
		return "  " + rel + " is a binary file."
	}
	lines := strings.Split(strings.ReplaceAll(string(buf), "\t", "  "), "\n")
	numW := len(fmt.Sprint(len(lines)))
	var b strings.Builder
	numStyle := lipgloss.NewStyle().Foreground(muted)
	for i, l := range lines {
		if width > numW+4 {
			l = ftTrunc(l, width-numW-4)
		}
		b.WriteString(numStyle.Render(fmt.Sprintf(" %*d ", numW, i+1)) + " " + l + "\n")
	}
	if truncated {
		b.WriteString(numStyle.Render(fmt.Sprintf("\n  … preview limited to %d KB", ftPreviewBytes/1024)))
	}
	return b.String()
}

// editorCmd builds the command that opens a file in the user's editor.
func editorCmd(path string) *exec.Cmd {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	if ed == "" {
		if runtime.GOOS == "windows" {
			ed = "notepad"
		} else if _, err := exec.LookPath("nano"); err == nil {
			ed = "nano"
		} else {
			ed = "vi"
		}
	}
	parts := strings.Fields(ed)
	return exec.Command(parts[0], append(parts[1:], path)...)
}
