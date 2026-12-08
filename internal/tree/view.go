package tree

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// Glyphs from neo-tree, with LazyVim's choices.
const (
	expanderClosed  = ""
	expanderOpen    = ""
	folderClosed    = ""
	folderOpen      = ""
	folderEmpty     = "\U000f0256"
	folderEmptyOpen = "\U000f0dcf"
	branchGlyph     = ""

	gitAdded     = "✚"
	gitDeleted   = "✖"
	gitRenamed   = "\U000f0055"
	gitUntracked = ""
	gitIgnored   = ""
	gitUnstaged  = "\U000f0131"
	gitStaged    = "\U000f0c52"
	gitConflict  = ""
	gitInside    = ""
)

func (m *model) View() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	lines := []string{m.header()}
	h := m.bodyH()
	if m.help {
		lines = append(lines, m.helpLines(h)...)
	} else {
		for i := 0; i < h; i++ {
			if r := m.top + i; r < len(m.rows) {
				lines = append(lines, m.renderRow(r))
			} else {
				lines = append(lines, "")
			}
		}
		if len(m.rows) == 0 {
			empty := "  empty folder"
			if m.shown != m.root {
				empty = "  no file matches"
			}
			lines[1] = m.dim().Render(empty)
		}
	}
	lines = append(lines[:1+h], m.bottom())
	return strings.Join(lines, "\n")
}

func (m *model) dim() lipgloss.Style { return lipgloss.NewStyle().Foreground(m.th.Dim) }

func (m *model) header() string {
	s := " " + lipgloss.NewStyle().Foreground(m.th.Accent).Render(folderOpen) + " " +
		lipgloss.NewStyle().Bold(true).Render(m.root.Name)
	return lipgloss.NewStyle().MaxWidth(m.w).Render(s)
}

func iconOf(n *Node) icon {
	if ic, ok := fileIcons[n.Name]; ok {
		return ic
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(n.Name), "."))
	if ic, ok := extIcons[ext]; ok {
		return ic
	}
	return defaultIcon
}

func (m *model) renderRow(i int) string {
	r := m.rows[i]
	n := r.n
	base := lipgloss.NewStyle()
	if i == m.cursor {
		base = base.Background(m.th.Cursor)
	}
	fg := func(c lipgloss.TerminalColor) lipgloss.Style { return base.Foreground(c) }

	var glyph string
	var glyphColor lipgloss.TerminalColor
	left := base.Render(" ") + fg(m.th.Dim).Render(r.prefix)
	if n.Dir {
		exp, folder := expanderClosed, folderClosed
		empty := n.Loaded && len(m.visible(n)) == 0
		switch {
		case n.Open && empty:
			exp, folder = expanderOpen, folderEmptyOpen
		case n.Open:
			exp, folder = expanderOpen, folderOpen
		case empty:
			folder = folderEmpty
		}
		left += fg(m.th.Dim).Render(exp + " ")
		glyph, glyphColor = folder, m.th.Accent
	} else {
		ic := iconOf(n)
		left += base.Render("  ")
		glyph, glyphColor = ic.glyph, lipgloss.Color(ic.color)
	}
	left += fg(glyphColor).Render(glyph + " ")

	name := base
	switch {
	case m.isHidden(n):
		name = name.Foreground(m.th.Dim)
	case n.Dir:
		name = name.Foreground(m.th.Accent)
	}
	e, inside := m.git.of(n.Path, n.Dir)
	markText := ""
	if e.mark != clean {
		c := m.markColor(e)
		if e.mark >= untracked {
			name = name.Foreground(c)
		}
		markText = fg(c).Render(markGlyph(e, inside))
	}
	if e.mark == untracked && !inside {
		name = name.Italic(true)
	}
	if n.Path == m.active {
		name = name.Bold(true)
	}

	right := markText + base.Render(" ")
	room := m.w - lipgloss.Width(left) - lipgloss.Width(right) - 1
	label := cut(n.Name, max(1, room))
	gap := max(1, m.w-lipgloss.Width(left)-runewidth.StringWidth(label)-lipgloss.Width(right))
	return lipgloss.NewStyle().MaxWidth(m.w).Render(left + name.Render(label) + base.Render(strings.Repeat(" ", gap)) + right)
}

func cut(s string, w int) string {
	if runewidth.StringWidth(s) <= w {
		return s
	}
	return runewidth.Truncate(s, w, "…")
}

func markGlyph(e entry, inside bool) string {
	if inside {
		return gitInside
	}
	switch e.mark {
	case ignored:
		return gitIgnored
	case untracked:
		return gitUntracked
	case conflict:
		return gitConflict
	}
	s := map[byte]string{'A': gitAdded, 'D': gitDeleted, 'R': gitRenamed}[e.change]
	if e.mark == staged {
		return s + gitStaged
	}
	return s + gitUnstaged
}

func (m *model) markColor(e entry) lipgloss.TerminalColor {
	switch {
	case e.mark == ignored:
		return m.th.Dim
	case e.mark == conflict || e.change == 'D':
		return m.th.Red
	case e.mark == untracked:
		return lipgloss.Color("208")
	case e.mark == staged || e.change == 'A':
		return m.th.Green
	}
	return lipgloss.Color("3")
}

// bottom is the tree's last line: a prompt, the filter, a message, or the branch.
func (m *model) bottom() string {
	dim := m.dim()
	right := ""
	var left string
	switch {
	case m.prompt != nil && m.prompt.confirm:
		left = " " + m.prompt.label
	case m.prompt != nil:
		label := m.prompt.label + ": "
		left = " " + dim.Render(label) + m.prompt.line.view(m.w-2-runewidth.StringWidth(label))
	case m.filtering || m.shown != m.root:
		count := fmt.Sprint(m.matches)
		if m.listing {
			count = "…"
		}
		right = dim.Render(count) + " "
		if m.filtering {
			left = " /" + m.query.view(m.w-3-lipgloss.Width(right))
		} else {
			left = " " + dim.Render("/"+m.query.String())
			right = dim.Render("esc") + " "
		}
	case m.note != "":
		c := m.th.Dim
		if m.bad {
			c = m.th.Red
		}
		left = " " + lipgloss.NewStyle().Foreground(c).Render(cut(m.note, m.w-2))
	default:
		if m.git.Branch != "" {
			left = " " + dim.Render(branchGlyph+" "+m.git.Branch)
		}
		right = dim.Render("? keys") + " "
	}
	if m.pending != "" {
		right = dim.Render(m.pending+"-") + " "
	}
	gap := m.w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return lipgloss.NewStyle().MaxWidth(m.w).Render(left)
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m *model) helpLines(h int) []string {
	keys := [][2]string{
		{"l enter", "open"},
		{"h", "close folder"},
		{"s S t", "vsplit, split, tab"},
		{"a A", "add file, folder"},
		{"r", "rename"},
		{"m c", "move, copy"},
		{"d", "move to Trash"},
		{"/", "filter"},
		{"H", "hidden files"},
		{". -", "set top, go up"},
		{"[g ]g", "git changes"},
		{"z", "close all"},
		{"R", "refresh"},
		{"q", "close tree"},
	}
	acc := lipgloss.NewStyle().Foreground(m.th.Accent)
	out := []string{"", " " + lipgloss.NewStyle().Bold(true).Render("keys"), ""}
	for _, k := range keys {
		out = append(out, " "+acc.Render(k[0]+strings.Repeat(" ", max(1, 9-runewidth.StringWidth(k[0]))))+k[1])
	}
	out = append(out, "", " "+m.dim().Render("? or esc to close"))
	for len(out) < h {
		out = append(out, "")
	}
	for i := range out {
		out[i] = lipgloss.NewStyle().MaxWidth(m.w).Render(out[i])
	}
	return out[:h]
}

// line is one line of text being typed, with a cursor.
type line struct {
	text []rune
	pos  int
}

func (l *line) set(s string) { l.text, l.pos = []rune(s), len([]rune(s)) }

func (l *line) String() string { return string(l.text) }

// edit applies an editing key and says whether it was one.
func (l *line) edit(msg tea.KeyMsg) bool {
	if msg.Alt {
		return false
	}
	switch msg.Type {
	case tea.KeyRunes, tea.KeySpace:
		in := msg.Runes
		if msg.Type == tea.KeySpace {
			in = []rune{' '}
		}
		l.text = append(l.text[:l.pos], append(append([]rune{}, in...), l.text[l.pos:]...)...)
		l.pos += len(in)
	case tea.KeyBackspace:
		if l.pos > 0 {
			l.text = append(l.text[:l.pos-1], l.text[l.pos:]...)
			l.pos--
		}
	case tea.KeyDelete, tea.KeyCtrlD:
		if l.pos < len(l.text) {
			l.text = append(l.text[:l.pos], l.text[l.pos+1:]...)
		}
	case tea.KeyLeft, tea.KeyCtrlB:
		l.pos = max(0, l.pos-1)
	case tea.KeyRight, tea.KeyCtrlF:
		l.pos = min(len(l.text), l.pos+1)
	case tea.KeyHome, tea.KeyCtrlA:
		l.pos = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		l.pos = len(l.text)
	case tea.KeyCtrlU:
		l.text, l.pos = l.text[l.pos:], 0
	case tea.KeyCtrlW:
		// The word before the cursor, or the last part of a path.
		i := l.pos
		for i > 0 && (l.text[i-1] == ' ' || l.text[i-1] == '/') {
			i--
		}
		for i > 0 && l.text[i-1] != ' ' && l.text[i-1] != '/' {
			i--
		}
		l.text, l.pos = append(l.text[:i], l.text[l.pos:]...), i
	default:
		return false
	}
	return true
}

// view shows the line in w columns, with the cursor, keeping the cursor in view.
func (l *line) view(w int) string {
	before, at, after := string(l.text[:l.pos]), " ", ""
	if l.pos < len(l.text) {
		at, after = string(l.text[l.pos]), string(l.text[l.pos+1:])
	}
	for w > 1 && runewidth.StringWidth(before)+1 > w {
		_, size := utf8.DecodeRuneInString(before)
		before = before[size:]
	}
	room := max(0, w-runewidth.StringWidth(before)-1)
	return before + lipgloss.NewStyle().Reverse(true).Render(at) + runewidth.Truncate(after, room, "")
}
