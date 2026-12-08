// Package diffview shows diffs in a terminal, with the keys of Vim and Emacs.
package diffview

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// Manifest says what to show. It is manifest.json in the view's folder.
type Manifest struct {
	// Mode is "review", to accept or reject one file, or "view", to read.
	Mode     string `json:"mode"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Editor   string `json:"editor,omitempty"`
	// GraceMS ignores keys for a moment, in case the view took the focus
	// while the person was typing somewhere else.
	GraceMS int        `json:"grace_ms,omitempty"`
	Files   []FileSpec `json:"files"`
}

// FileSpec names a file's two sides, as files in the view's folder.
type FileSpec struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Old    string `json:"old"`
	New    string `json:"new"`
}

// Review results, written to the file result in the view's folder.
const (
	Accepted = "accept"
	Rejected = "reject"
)

type rowKind int

const (
	rowLine rowKind = iota
	rowFold
	rowFile
	rowGap
)

type row struct {
	kind             rowKind
	file, line, fold int
}

type fold struct {
	file, start, end int
	open             bool
}

type editedMsg struct{ err error }

type model struct {
	dir    string
	man    Manifest
	th     Theme
	files  []File
	folds  []fold
	rows   []row
	numW   int
	cursor int
	top    int
	w, h   int
	placed bool

	pending string
	cmd     *string
	help    bool
	start   time.Time
	edited  bool
	note    string
	result  string
}

// Run shows the view in dir and returns the review result, if any.
func Run(dir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return "", err
	}
	m := &model{dir: dir, start: time.Now()}
	if err := json.Unmarshal(raw, &m.man); err != nil {
		return "", err
	}
	if err := m.load(); err != nil {
		return "", err
	}
	m.th = LoadTheme()

	// Closing the pane sends SIGHUP. A review that ends that way is a rejection.
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP, syscall.SIGTERM)
	go func() {
		<-hup
		m.finish(Rejected)
		os.Exit(0)
	}()

	final, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	if err != nil {
		return "", err
	}
	res := final.(*model).result
	if m.man.Mode == "review" && res == "" {
		res = Rejected
	}
	m.finish(res)
	return res, nil
}

func (m *model) finish(res string) {
	if m.man.Mode != "review" || res == "" {
		return
	}
	tmp := filepath.Join(m.dir, "result.tmp")
	if os.WriteFile(tmp, []byte(res), 0o600) == nil {
		os.Rename(tmp, filepath.Join(m.dir, "result"))
	}
}

func (m *model) load() error {
	m.files = nil
	for _, f := range m.man.Files {
		read := func(name string) (string, error) {
			if name == "" {
				return "", nil
			}
			b, err := os.ReadFile(filepath.Join(m.dir, name))
			return string(b), err
		}
		a, err := read(f.Old)
		if err != nil {
			return err
		}
		b, err := read(f.New)
		if err != nil {
			return err
		}
		m.files = append(m.files, Build(f.Path, f.Status, a, b))
	}
	m.numW = 3
	for _, f := range m.files {
		for _, l := range f.Lines {
			m.numW = max(m.numW, len(strconv.Itoa(max(l.Old, l.New))))
		}
	}
	m.computeFolds()
	m.buildRows()
	return nil
}

func (m *model) multi() bool { return len(m.files) > 1 || m.man.Mode == "view" }

// computeFolds hides unchanged lines further than three lines from a change.
func (m *model) computeFolds() {
	m.folds = nil
	for fi, f := range m.files {
		near := make([]bool, len(f.Lines))
		for i, l := range f.Lines {
			if l.Kind == Equal {
				continue
			}
			for j := max(0, i-context); j <= min(len(f.Lines)-1, i+context); j++ {
				near[j] = true
			}
		}
		for i := 0; i < len(f.Lines); {
			if f.Lines[i].Kind != Equal || near[i] {
				i++
				continue
			}
			j := i
			for j < len(f.Lines) && f.Lines[j].Kind == Equal && !near[j] {
				j++
			}
			if j-i >= 4 {
				m.folds = append(m.folds, fold{file: fi, start: i, end: j})
			}
			i = j
		}
	}
}

func (m *model) buildRows() {
	foldAt := map[[2]int]int{}
	for k, f := range m.folds {
		foldAt[[2]int{f.file, f.start}] = k
	}
	m.rows = m.rows[:0]
	for fi, f := range m.files {
		if m.multi() {
			if fi > 0 {
				m.rows = append(m.rows, row{kind: rowGap, file: fi})
			}
			m.rows = append(m.rows, row{kind: rowFile, file: fi})
		}
		for i := 0; i < len(f.Lines); i++ {
			if k, ok := foldAt[[2]int{fi, i}]; ok && !m.folds[k].open {
				m.rows = append(m.rows, row{kind: rowFold, file: fi, line: i, fold: k})
				i = m.folds[k].end - 1
				continue
			}
			m.rows = append(m.rows, row{kind: rowLine, file: fi, line: i})
		}
	}
	m.cursor = min(m.cursor, max(0, len(m.rows)-1))
}

func (m *model) isChange(i int) bool {
	if i < 0 || i >= len(m.rows) || m.rows[i].kind != rowLine {
		return false
	}
	r := m.rows[i]
	return m.files[r.file].Lines[r.line].Kind != Equal
}

func (m *model) hunkStarts() []int {
	var out []int
	for i := range m.rows {
		if m.isChange(i) && !m.isChange(i-1) {
			out = append(out, i)
		}
	}
	return out
}

func (m *model) bodyH() int { return max(1, m.h-4) }

func (m *model) moveTo(i int) {
	m.cursor = max(0, min(i, len(m.rows)-1))
	const off = 3
	h := m.bodyH()
	if m.cursor < m.top+off {
		m.top = m.cursor - off
	}
	if m.cursor >= m.top+h-off {
		m.top = m.cursor - h + off + 1
	}
	m.top = max(0, min(m.top, len(m.rows)-h))
	m.top = max(0, m.top)
}

func (m *model) jumpHunk(dir int) {
	starts := m.hunkStarts()
	if dir > 0 {
		for _, s := range starts {
			if s > m.cursor {
				m.moveTo(s)
				return
			}
		}
		return
	}
	for k := len(starts) - 1; k >= 0; k-- {
		if starts[k] < m.cursor {
			m.moveTo(starts[k])
			return
		}
	}
}

func (m *model) jumpFile(dir int) {
	for i := m.cursor + dir; i >= 0 && i < len(m.rows); i += dir {
		if m.rows[i].kind == rowFile {
			m.moveTo(i)
			return
		}
	}
}

// foldUnder finds the fold that holds the cursor, open or closed.
func (m *model) foldUnder() int {
	r := m.rows[m.cursor]
	if r.kind == rowFold {
		return r.fold
	}
	for k, f := range m.folds {
		if f.file == r.file && r.line >= f.start && r.line < f.end && r.kind == rowLine {
			return k
		}
	}
	return -1
}

func (m *model) setFold(k int, open bool) {
	if k < 0 {
		return
	}
	f := m.folds[k]
	m.folds[k].open = open
	m.buildRows()
	// Keep the cursor on the fold's first line.
	for i, r := range m.rows {
		if r.file == f.file && (r.kind == rowLine || r.kind == rowFold) && r.line == f.start {
			m.moveTo(i)
			return
		}
	}
}

func (m *model) setAllFolds(open bool) {
	for k := range m.folds {
		m.folds[k].open = open
	}
	m.buildRows()
	m.moveTo(m.cursor)
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		if !m.placed {
			m.placed = true
			if s := m.hunkStarts(); len(s) > 0 {
				// Show the top, with the file's name, when the first change fits.
				if s[0] >= m.bodyH()-4 {
					m.top = s[0] - 4
				}
				m.moveTo(s[0])
			}
		}
		m.moveTo(m.cursor)
	case tea.MouseMsg:
		switch msg.Button {
		case tea.MouseButtonWheelDown:
			m.moveTo(m.cursor + 3)
		case tea.MouseButtonWheelUp:
			m.moveTo(m.cursor - 3)
		}
	case editedMsg:
		m.edited = msg.err == nil
		if msg.err != nil {
			m.note = "editor: " + msg.err.Error()
		}
		m.load()
		m.moveTo(m.cursor)
	case tea.KeyMsg:
		if time.Since(m.start) < time.Duration(m.man.GraceMS)*time.Millisecond {
			return m, nil
		}
		m.note = ""
		// Keys typed fast, or sent by a script, can arrive together.
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste {
			var cmd tea.Cmd
			for _, r := range msg.Runes {
				if _, cmd = m.key(string(r)); cmd != nil {
					return m, cmd
				}
			}
			return m, nil
		}
		return m.key(msg.String())
	}
	return m, nil
}

func (m *model) review() bool { return m.man.Mode == "review" }

func (m *model) decide(res string) (tea.Model, tea.Cmd) {
	if !m.review() {
		return m, tea.Quit
	}
	m.result = res
	return m, tea.Quit
}

func (m *model) edit() (tea.Model, tea.Cmd) {
	if !m.review() || len(m.man.Files) == 0 {
		return m, nil
	}
	editor := m.man.Editor
	if editor == "" {
		editor = "vi"
	}
	path := filepath.Join(m.dir, m.man.Files[0].New)
	line := 1
	if r := m.rows[m.cursor]; r.kind == rowLine {
		line = max(1, m.files[r.file].Lines[r.line].New)
	}
	c := exec.Command(editor, "+"+strconv.Itoa(line), path)
	return m, tea.ExecProcess(c, func(err error) tea.Msg { return editedMsg{err} })
}

func (m *model) key(k string) (tea.Model, tea.Cmd) {
	if m.cmd != nil {
		return m.cmdKey(k)
	}
	if m.help {
		if k == "?" || k == "q" || k == "esc" || k == "ctrl+g" {
			m.help = false
		}
		return m, nil
	}
	half := m.bodyH() / 2
	if p := m.pending; p != "" {
		m.pending = ""
		switch p + " " + k {
		case "g g":
			m.moveTo(0)
		case "] c":
			m.jumpHunk(1)
		case "[ c":
			m.jumpHunk(-1)
		case "] f":
			m.jumpFile(1)
		case "[ f":
			m.jumpFile(-1)
		case "z o":
			m.setFold(m.foldUnder(), true)
		case "z c":
			m.setFold(m.foldUnder(), false)
		case "z a":
			if f := m.foldUnder(); f >= 0 {
				m.setFold(f, !m.folds[f].open)
			}
		case "z R":
			m.setAllFolds(true)
		case "z M":
			m.setAllFolds(false)
		case "C-c ctrl+c":
			return m.decide(Accepted)
		case "C-c ctrl+k":
			return m.decide(Rejected)
		}
		return m, nil
	}
	switch k {
	case "j", "down", "ctrl+n":
		m.moveTo(m.cursor + 1)
	case "k", "up", "ctrl+p":
		m.moveTo(m.cursor - 1)
	case "ctrl+d":
		m.top += half
		m.moveTo(m.cursor + half)
	case "ctrl+u":
		m.top -= half
		m.moveTo(m.cursor - half)
	case "ctrl+f", "pgdown", "ctrl+v", " ":
		m.top += m.bodyH()
		m.moveTo(m.cursor + m.bodyH())
	case "ctrl+b", "pgup", "alt+v":
		m.top -= m.bodyH()
		m.moveTo(m.cursor - m.bodyH())
	case "G", "end", "alt+>":
		m.moveTo(len(m.rows) - 1)
	case "home", "alt+<":
		m.moveTo(0)
	case "alt+n":
		m.jumpHunk(1)
	case "alt+p":
		m.jumpHunk(-1)
	case "alt+}":
		m.jumpFile(1)
	case "alt+{":
		m.jumpFile(-1)
	case "g", "]", "[", "z":
		m.pending = k
	case "ctrl+c":
		m.pending = "C-c"
	case "tab", "enter":
		if f := m.foldUnder(); f >= 0 {
			m.setFold(f, !m.folds[f].open)
		}
	case "n":
		if m.review() {
			return m.decide(Rejected)
		}
		m.jumpHunk(1)
	case "p", "N":
		m.jumpHunk(-1)
	case "y":
		if m.review() {
			return m.decide(Accepted)
		}
	case "e":
		return m.edit()
	case "q":
		return m.decide(Rejected)
	case ":":
		s := ""
		m.cmd = &s
	case "?":
		m.help = true
	}
	return m, nil
}

func (m *model) cmdKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "ctrl+c", "ctrl+g":
		m.cmd = nil
	case "backspace":
		if *m.cmd == "" {
			m.cmd = nil
		} else {
			r := []rune(*m.cmd)
			s := string(r[:len(r)-1])
			m.cmd = &s
		}
	case "enter":
		c := strings.TrimSpace(*m.cmd)
		m.cmd = nil
		switch c {
		case "w", "wq", "x", "write":
			if m.review() {
				return m.decide(Accepted)
			}
		case "q", "q!", "quit", "cq", "qa":
			return m.decide(Rejected)
		case "e", "edit":
			return m.edit()
		case "":
		default:
			if n, err := strconv.Atoi(c); err == nil {
				m.gotoLine(n)
			} else {
				m.note = "unknown command: " + c
			}
		}
	default:
		if len([]rune(k)) == 1 || k == "space" {
			if k == "space" {
				k = " "
			}
			s := *m.cmd + k
			m.cmd = &s
		}
	}
	return m, nil
}

func (m *model) gotoLine(n int) {
	for i, r := range m.rows {
		if r.kind == rowLine && r.file == m.rows[m.cursor].file {
			if l := m.files[r.file].Lines[r.line]; l.New >= n || (l.New == 0 && l.Old >= n) {
				m.moveTo(i)
				return
			}
		}
	}
}

// View draws the whole screen.

func (m *model) View() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	lines := []string{m.header(), ""}
	h := m.bodyH()
	if m.help {
		lines = append(lines, strings.Split(m.helpBox(h), "\n")...)
	} else {
		for i := 0; i < h; i++ {
			if r := m.top + i; r < len(m.rows) {
				lines = append(lines, m.renderRow(r))
			} else {
				lines = append(lines, "")
			}
		}
	}
	lines = append(lines[:2+h], m.statusline(), m.cmdline())
	return strings.Join(lines, "\n")
}

func (m *model) style() lipgloss.Style { return lipgloss.NewStyle() }

func (m *model) header() string {
	left := ""
	if m.review() && len(m.files) == 1 {
		dir, base := filepath.Split(m.files[0].Path)
		left = m.style().Foreground(m.th.Dim).Render(" "+dir) + m.style().Bold(true).Render(base)
	} else {
		left = m.style().Bold(true).Render(" " + m.man.Title)
	}
	right := m.man.Subtitle
	if m.edited {
		right += " · edited"
	}
	r := m.style().Foreground(m.th.Dim).Render(right + " ")
	return fill(left, r, m.w)
}

// fill puts left and right on one line of width w.
func fill(left, right string, w int) string {
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return truncate(left, w)
	}
	return left + strings.Repeat(" ", gap) + right
}

func truncate(s string, w int) string {
	return lipgloss.NewStyle().MaxWidth(w).Render(s)
}

func (m *model) renderRow(i int) string {
	r := m.rows[i]
	cur := i == m.cursor
	th := m.th
	switch r.kind {
	case rowGap:
		return ""
	case rowFile:
		f := m.files[r.file]
		s := m.style().Background(th.Panel)
		mark := "  "
		if cur {
			mark = m.style().Background(th.Panel).Foreground(th.Accent).Render("▎") + s.Render(" ")
		} else {
			mark = s.Render(mark)
		}
		left := mark + s.Bold(true).Render(f.Path) + s.Render("  ") +
			s.Foreground(th.Green).Render(fmt.Sprintf("+%d", f.Adds)) + s.Render(" ") +
			s.Foreground(th.Red).Render(fmt.Sprintf("−%d", f.Dels))
		right := s.Foreground(th.Dim).Render(f.Status + " ")
		gap := max(1, m.w-lipgloss.Width(left)-lipgloss.Width(right))
		return truncate(left+s.Render(strings.Repeat(" ", gap))+right, m.w)
	}

	var bg lipgloss.Color
	if cur {
		bg = th.Cursor
	}
	base := m.style()
	if bg != "" {
		base = base.Background(bg)
	}
	bar := base.Render(" ")
	if cur {
		bar = base.Foreground(th.Accent).Render("▎")
	}
	num := func(n int) string {
		if n == 0 {
			return strings.Repeat(" ", m.numW)
		}
		return fmt.Sprintf("%*d", m.numW, n)
	}
	numStyle := base.Foreground(th.Dim)
	if cur {
		numStyle = base.Bold(true)
	}

	if r.kind == rowFold {
		f := m.folds[r.fold]
		g := bar + base.Render(" "+strings.Repeat(" ", m.numW*2+2)) + base.Foreground(th.Dim).Render(" ┊  ")
		t := base.Foreground(th.Dim).Italic(true).Render(fmt.Sprintf("··· %d unchanged lines", f.end-f.start))
		return g + t + base.Render(strings.Repeat(" ", max(0, m.w-lipgloss.Width(g)-lipgloss.Width(t))))
	}

	l := m.files[r.file].Lines[r.line]
	gutter := bar + numStyle.Render(" "+num(l.Old)+"  "+num(l.New)) + base.Foreground(th.Dim).Render(" │")
	sign, lineBg, emphBg, signColor := " ", bg, lipgloss.Color(""), lipgloss.Color("")
	switch l.Kind {
	case Add:
		sign, lineBg, emphBg, signColor = "+", th.Add, th.AddEmph, th.Green
	case Del:
		sign, lineBg, emphBg, signColor = "-", th.Del, th.DelEmph, th.Red
	}
	ls := m.style()
	if lineBg != "" {
		ls = ls.Background(lineBg)
	}
	signStr := ls.Render(" ") + ls.Foreground(signColor).Render(sign) + ls.Render(" ")
	avail := m.w - lipgloss.Width(gutter) - 3
	return gutter + signStr + m.code(l, avail, ls, emphBg)
}

// code draws a line's text with its syntax colors, its tint and its changed
// words, cut or padded to avail cells.
func (m *model) code(l Line, avail int, ls lipgloss.Style, emphBg lipgloss.Color) string {
	total := 0
	for _, sp := range l.Spans {
		total += runewidth.StringWidth(sp.Text)
	}
	limit := avail
	if total > avail {
		limit = avail - 1 // room for the …
	}
	emph := func(pos int) bool {
		for _, e := range l.Emph {
			if pos >= e[0] && pos < e[1] {
				return true
			}
		}
		return false
	}
	var sb strings.Builder
	used, off := 0, 0
	full := false
	for _, sp := range l.Spans {
		color, italic := syntaxColor(sp.Type)
		st := ls.Italic(italic)
		if color != "" {
			st = st.Foreground(lipgloss.Color(color))
		}
		var seg strings.Builder
		segEmph := emph(off)
		flush := func() {
			if seg.Len() == 0 {
				return
			}
			s := st
			if segEmph && emphBg != "" {
				s = s.Background(emphBg)
			}
			sb.WriteString(s.Render(seg.String()))
			seg.Reset()
		}
		for _, r := range sp.Text {
			rw := runewidth.RuneWidth(r)
			if used+rw > limit {
				full = true
				break
			}
			if e := emph(off); e != segEmph {
				flush()
				segEmph = e
			}
			seg.WriteRune(r)
			used += rw
			off += len(string(r))
		}
		flush()
		if full {
			break
		}
	}
	if total > avail && avail > 0 {
		sb.WriteString(ls.Foreground(m.th.Dim).Render("…"))
		used++
	}
	return sb.String() + ls.Render(strings.Repeat(" ", max(0, avail-used)))
}

func (m *model) statusline() string {
	th := m.th
	s := m.style().Background(th.Panel)
	mode := " REVIEW "
	if !m.review() {
		mode = " DIFF "
	}
	pill := m.style().Background(th.Accent).Foreground(th.Bg).Bold(true).Render(mode)

	fi := 0
	if len(m.rows) > 0 {
		fi = m.rows[m.cursor].file
	}
	var name string
	var adds, dels int
	if len(m.files) > 0 {
		name = filepath.Base(m.files[fi].Path)
		adds, dels = m.files[fi].Adds, m.files[fi].Dels
	}
	left := pill + s.Render(" ") + s.Bold(true).Render(name) + s.Render("  ") +
		s.Foreground(th.Green).Render(fmt.Sprintf("+%d", adds)) + s.Render(" ") +
		s.Foreground(th.Red).Render(fmt.Sprintf("−%d", dels))
	if starts := m.hunkStarts(); len(starts) > 0 {
		at := 0
		for k, st := range starts {
			if st <= m.cursor {
				at = k + 1
			}
		}
		pos := "–"
		if at > 0 {
			pos = strconv.Itoa(at)
		}
		left += s.Foreground(th.Dim).Render(fmt.Sprintf("  hunk %s/%d", pos, len(starts)))
	}

	ln := ""
	if len(m.rows) > 0 {
		if r := m.rows[m.cursor]; r.kind == rowLine || r.kind == rowFold {
			l := m.files[r.file].Lines[r.line]
			ln = fmt.Sprintf("ln %d", max(l.New, l.Old))
		}
	}
	h := m.bodyH()
	pos := "All"
	switch {
	case len(m.rows) <= h:
	case m.top == 0:
		pos = "Top"
	case m.top+h >= len(m.rows):
		pos = "Bot"
	default:
		pos = fmt.Sprintf("%d%%", m.top*100/(len(m.rows)-h))
	}
	right := s.Foreground(th.Dim).Render(ln+"  ") + s.Render(pos+" ")
	gap := max(1, m.w-lipgloss.Width(left)-lipgloss.Width(right))
	return truncate(left+s.Render(strings.Repeat(" ", gap))+right, m.w)
}

func (m *model) cmdline() string {
	th := m.th
	dim := m.style().Foreground(th.Dim)
	if m.cmd != nil {
		return " :" + *m.cmd + m.style().Reverse(true).Render(" ")
	}
	if m.note != "" {
		return " " + m.style().Foreground(th.Red).Render(m.note)
	}
	hints := [][2]string{{"]c", "next"}, {"[c", "prev"}, {"]f", "file"}, {"q", "close"}, {"?", "keys"}}
	if m.review() {
		hints = [][2]string{{"y", "accept"}, {"n", "reject"}, {"e", "edit"}, {"]c", "next"}, {"[c", "prev"}, {"?", "keys"}}
	}
	var parts []string
	for _, h := range hints {
		parts = append(parts, h[0]+" "+dim.Render(h[1]))
	}
	right := ""
	if m.pending != "" {
		right = dim.Render(m.pending+"-") + " "
	}
	return fill(" "+strings.Join(parts, "   "), right, m.w)
}

func (m *model) helpBox(h int) string {
	dim := m.style().Foreground(m.th.Dim)
	head := m.style().Bold(true)
	rows := [][3]string{
		{"down / up", "j  k", "C-n  C-p"},
		{"half page", "C-d  C-u", ""},
		{"page", "C-f  C-b", "C-v  M-v"},
		{"top / bottom", "gg  G", "M‑<  M‑>"},
		{"next / prev change", "]c  [c", "M-n  M-p"},
		{"next / prev file", "]f  [f", "M-}  M-{"},
		{"open / close fold", "zo  zc  za", "TAB"},
		{"all folds", "zR  zM", ""},
		{"go to line", ":42", ""},
	}
	if m.review() {
		rows = append([][3]string{
			{"accept", "y   :w", "C-c C-c"},
			{"reject", "n   :q", "C-c C-k"},
			{"edit, then accept", "e", ""},
		}, rows...)
	} else {
		rows = append(rows, [3]string{"close", "q   :q", ""})
	}
	pad := func(t string, n int) string { return t + strings.Repeat(" ", max(0, n-runewidth.StringWidth(t))) }
	var b strings.Builder
	b.WriteString(head.Render(pad("keys", 22)) + head.Render(pad("vim", 14)) + head.Render("emacs") + "\n\n")
	for _, r := range rows {
		b.WriteString(pad(r[0], 22) + pad(r[1], 14) + dim.Render(r[2]) + "\n")
	}
	b.WriteString("\n" + dim.Render("? or esc to close"))
	box := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(m.th.Dim).Padding(1, 3).Render(b.String())
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, box)
}
