package tree

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
)

// Options says where the tree starts.
type Options struct {
	Dir  string
	Self string // the tree's Rex block
}

type row struct {
	n      *Node
	prefix string // the indent markers
}

// prompt asks for a name on the bottom line, or for y or n.
type prompt struct {
	label   string
	line    line
	start   string
	confirm bool
	act     func(text string) (target string, err error)
	after   func(ed *editor, target string) // tells nvim, off the UI, after act succeeds
}

type (
	openReq  struct{ path, how string }
	gitMsg   *gitState
	filesMsg []string
)

type model struct {
	th      diffview.Theme
	o       opener
	root    *Node
	shown   *Node // root, or the filter's tree
	git     *gitState
	watch   *watcher
	rows    []row
	cursor  int
	top     int
	w, h    int
	hidden  bool
	active  string // the file that nvim shows
	ed      *editor
	busy    bool
	queued  *openReq
	pending string
	help    bool
	note    string
	bad     bool
	prompt  *prompt

	filtering bool // typing the filter
	query     line
	files     []string // listed when the filter starts
	listing   bool
	matches   int

	clickRow int
	clickAt  time.Time
}

// Run shows the tree until the person closes it.
func Run(o Options) error {
	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	// Actions that read the pane's folder, such as checkpoints, then get the
	// project's folder.
	os.Chdir(dir)
	m := &model{th: diffview.LoadTheme(), root: newRoot(dir), git: &gitState{}, clickRow: -1}
	if err := m.root.load(); err != nil {
		return err
	}
	m.shown = m.root
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	m.o = opener{self: o.Self, root: dir, send: p.Send}
	m.watch = newWatcher(p.Send)
	go HoldWidth(o.Self, treeWidth)
	m.flatten()
	m.syncWatch()
	_, err = p.Run()
	m.watch.close()
	m.ed.close()
	return err
}

func (m *model) Init() tea.Cmd { return m.loadGit() }

func (m *model) loadGit() tea.Cmd {
	dir := m.root.Path
	return func() tea.Msg { return gitMsg(loadGit(dir)) }
}

func (m *model) listFiles() tea.Cmd {
	dir, hidden, g := m.root.Path, m.hidden, m.git
	m.listing = true
	return func() tea.Msg { return filesMsg(listFiles(dir, hidden, g)) }
}

// syncWatch watches the open folders and .git, for changes made outside the tree.
func (m *model) syncWatch() {
	dirs := m.root.openDirs(nil)
	if m.git.Top != "" {
		if info, err := os.Stat(filepath.Join(m.git.Top, ".git")); err == nil && info.IsDir() {
			dirs = append(dirs, filepath.Join(m.git.Top, ".git"))
		}
	}
	m.watch.set(dirs)
}

// flatten lists the rows to show. The selected node stays selected, or its
// closest shown folder does.
func (m *model) flatten() {
	var sel *Node
	if m.cursor < len(m.rows) {
		sel = m.rows[m.cursor].n
	}
	m.rows = m.rows[:0]
	m.walk(m.shown, "", true)
	m.selectNode(sel)
}

func (m *model) walk(n *Node, acc string, top bool) {
	if !n.Loaded {
		n.load()
	}
	kids := m.visible(n)
	for i, k := range kids {
		mark, cont := "│ ", "│ "
		if i == len(kids)-1 {
			mark, cont = "└ ", "  "
		}
		prefix, next := acc+mark, acc+cont
		if top {
			prefix, next = "", ""
		}
		m.rows = append(m.rows, row{k, prefix})
		if k.Dir && k.Open {
			m.walk(k, next, false)
		}
	}
}

// visible leaves out dotfiles and what git ignores, unless H shows them.
func (m *model) visible(n *Node) []*Node {
	if m.hidden || m.shown != m.root {
		return n.Kids
	}
	out := make([]*Node, 0, len(n.Kids))
	for _, k := range n.Kids {
		if !m.isHidden(k) {
			out = append(out, k)
		}
	}
	return out
}

func (m *model) isHidden(n *Node) bool {
	return strings.HasPrefix(n.Name, ".") || m.git.ignored(n.Path, n.Dir)
}

func (m *model) selectNode(n *Node) {
	for ; n != nil; n = n.Parent {
		for i, r := range m.rows {
			if r.n == n {
				m.moveTo(i)
				return
			}
		}
	}
	m.moveTo(min(m.cursor, len(m.rows)-1))
}

func (m *model) bodyH() int { return max(1, m.h-2) }

func (m *model) moveTo(i int) {
	if len(m.rows) == 0 {
		m.cursor, m.top = 0, 0
		return
	}
	m.cursor = max(0, min(i, len(m.rows)-1))
	h := m.bodyH()
	off := min(3, (h-1)/2)
	if m.cursor < m.top+off {
		m.top = m.cursor - off
	}
	if m.cursor > m.top+h-1-off {
		m.top = m.cursor - h + 1 + off
	}
	m.top = max(0, min(m.top, len(m.rows)-h))
}

func (m *model) cur() *Node {
	if m.cursor < len(m.rows) {
		return m.rows[m.cursor].n
	}
	return nil
}

func (m *model) fail(err error) {
	m.note, m.bad = err.Error(), true
}

func (m *model) say(s string) {
	m.note, m.bad = s, false
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.o.width = msg.Width
		m.moveTo(m.cursor)
	case gitMsg:
		m.git = msg
		m.flatten()
		m.syncWatch()
	case filesMsg:
		m.files, m.listing = msg, false
		if m.filtering || m.shown != m.root {
			m.applyFilter()
		}
	case changedMsg:
		m.root.refresh()
		m.files = nil
		if m.shown == m.root {
			m.flatten()
		}
		m.syncWatch()
		return m, m.loadGit()
	case wroteMsg:
		return m, m.loadGit()
	case bufMsg:
		m.follow(string(msg))
	case openedMsg:
		m.busy = false
		m.ed = msg.ed
		if msg.err != nil {
			m.fail(msg.err)
		}
		if q := m.queued; q != nil {
			m.queued = nil
			return m, m.openFile(q.path, q.how)
		}
	case tea.MouseMsg:
		return m.mouse(msg)
	case tea.KeyMsg:
		m.note = ""
		if m.prompt != nil {
			return m.promptKey(msg)
		}
		if m.filtering {
			return m.filterKey(msg)
		}
		// Keys typed fast, or sent by a script, can arrive together.
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste {
			var cmds []tea.Cmd
			for _, r := range msg.Runes {
				_, cmd := m.key(string(r))
				cmds = append(cmds, cmd)
				if m.prompt != nil || m.filtering {
					break
				}
			}
			return m, tea.Batch(cmds...)
		}
		return m.key(msg.String())
	}
	return m, nil
}

// follow shows the file that nvim shows, as neo-tree's follow_current_file does.
func (m *model) follow(path string) {
	m.active = path
	if m.shown != m.root || !within(path, m.root.Path) {
		return
	}
	if n := m.root.find(path); n != nil {
		m.flatten()
		m.selectNode(n)
		m.syncWatch()
	}
}

func (m *model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.prompt != nil || m.help || msg.Action != tea.MouseActionPress {
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelDown:
		m.moveTo(m.cursor + 3)
	case tea.MouseButtonWheelUp:
		m.moveTo(m.cursor - 3)
	case tea.MouseButtonLeft:
		i := m.top + msg.Y - 1
		if msg.Y < 1 || msg.Y > m.bodyH() || i >= len(m.rows) {
			return m, nil
		}
		double := i == m.clickRow && time.Since(m.clickAt) < 400*time.Millisecond
		m.clickRow, m.clickAt = i, time.Now()
		m.moveTo(i)
		// A click opens or closes a folder. A file opens with a double click.
		if n := m.rows[i].n; n.Dir || double {
			m.clickRow = -1
			return m, m.activate(n, "edit")
		}
	}
	return m, nil
}

func (m *model) key(k string) (tea.Model, tea.Cmd) {
	if m.help {
		if k == "?" || k == "q" || k == "esc" || k == "ctrl+c" {
			m.help = false
		}
		return m, nil
	}
	if p := m.pending; p != "" {
		m.pending = ""
		switch p + k {
		case "gg":
			m.moveTo(0)
		case "]g":
			m.jumpGit(1)
		case "[g":
			m.jumpGit(-1)
		}
		return m, nil
	}
	n := m.cur()
	half := m.bodyH() / 2
	switch k {
	case "j", "down", "ctrl+n":
		m.moveTo(m.cursor + 1)
	case "k", "up", "ctrl+p":
		m.moveTo(m.cursor - 1)
	case "ctrl+d":
		m.moveTo(m.cursor + half)
	case "ctrl+u":
		m.moveTo(m.cursor - half)
	case "ctrl+f", "ctrl+v", "pgdown":
		m.moveTo(m.cursor + m.bodyH())
	case "ctrl+b", "alt+v", "pgup":
		m.moveTo(m.cursor - m.bodyH())
	case "G", "alt+>", "end":
		m.moveTo(len(m.rows) - 1)
	case "alt+<", "home":
		m.moveTo(0)
	case "g", "[", "]":
		m.pending = k
	case "enter", "o", "l":
		if n != nil {
			return m, m.activate(n, "edit")
		}
	case "s", "S", "t":
		if n != nil && !n.Dir {
			return m, m.openFile(n.Path, map[string]string{"s": "vsplit", "S": "split", "t": "tab"}[k])
		}
	case "h":
		m.closeNode(n)
	case "z":
		m.shown.closeAll()
		for n != nil && n.Parent != nil && n.Parent != m.shown {
			n = n.Parent
		}
		m.flatten()
		m.selectNode(n)
		m.syncWatch()
	case "H":
		m.hidden = !m.hidden
		m.files = nil
		m.flatten()
		if m.hidden {
			m.say("showing hidden files")
		} else {
			m.say("hiding hidden files")
		}
	case "R":
		m.root.refresh()
		m.files = nil
		m.flatten()
		m.syncWatch()
		return m, m.loadGit()
	case ".":
		if n != nil {
			dir := n.Path
			if !n.Dir {
				dir = filepath.Dir(dir)
			}
			return m, m.setRoot(dir)
		}
	case "backspace", "-":
		return m, m.rootUp()
	case "/":
		m.filtering = true
		m.query = line{}
		if m.files == nil && !m.listing {
			return m, m.listFiles()
		}
	case "esc":
		if m.shown != m.root {
			m.clearFilter()
		}
	case "a", "A":
		m.askAdd(n, k == "A")
	case "r", "m", "c":
		if n != nil {
			m.askMove(n, k)
		}
	case "d":
		if n != nil {
			m.askTrash(n)
		}
	case "?":
		m.help = true
	case "q", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

// activate opens or closes a folder, or opens a file in nvim.
func (m *model) activate(n *Node, how string) tea.Cmd {
	if !n.Dir {
		return m.openFile(n.Path, how)
	}
	n.Open = !n.Open
	if n.Open && !n.Loaded {
		if err := n.load(); err != nil {
			m.fail(err)
		}
	}
	m.flatten()
	m.syncWatch()
	return nil
}

// openFile opens a file in nvim off the UI. Files chosen meanwhile wait.
func (m *model) openFile(path, how string) tea.Cmd {
	if m.busy {
		m.queued = &openReq{path, how}
		return nil
	}
	m.busy = true
	o, ed := m.o, m.ed
	return func() tea.Msg { return o.open(ed, path, how) }
}

// closeNode closes the folder, or the folder that holds the file, as h does in LazyVim.
func (m *model) closeNode(n *Node) {
	if n == nil {
		return
	}
	if !(n.Dir && n.Open) {
		if n.Parent == nil || n.Parent == m.shown {
			return
		}
		n = n.Parent
	}
	n.Open = false
	m.flatten()
	m.selectNode(n)
	m.syncWatch()
}

func (m *model) jumpGit(dir int) {
	for i := m.cursor + dir; i >= 0 && i < len(m.rows); i += dir {
		if e, _ := m.git.of(m.rows[i].n.Path, m.rows[i].n.Dir); e.mark >= untracked {
			m.moveTo(i)
			return
		}
	}
}

// setRoot shows dir at the top. A folder inside the tree keeps its open folders.
func (m *model) setRoot(dir string) tea.Cmd {
	if dir == m.root.Path {
		return nil
	}
	m.clearFilter()
	n := m.root.find(dir)
	if n == nil {
		n = newRoot(dir)
	}
	n.Parent, n.Open = nil, true
	return m.changeRoot(n, nil)
}

// rootUp shows the parent folder at the top, with the old top open in it.
func (m *model) rootUp() tea.Cmd {
	up := filepath.Dir(m.root.Path)
	if up == m.root.Path {
		return nil
	}
	m.clearFilter()
	old := m.root
	n := newRoot(up)
	if err := n.load(); err != nil {
		m.fail(err)
		return nil
	}
	for i, k := range n.Kids {
		if k.Name == old.Name && k.Dir {
			old.Parent = n
			n.Kids[i] = old
		}
	}
	return m.changeRoot(n, old)
}

func (m *model) changeRoot(n, sel *Node) tea.Cmd {
	m.root, m.shown = n, n
	m.o.root = n.Path
	m.files = nil
	if !n.Loaded {
		n.load()
	}
	m.rows = nil
	m.flatten()
	m.selectNode(sel)
	m.syncWatch()
	return m.loadGit()
}

func (m *model) applyFilter() {
	if len(m.query.text) == 0 || m.files == nil {
		m.shown, m.matches = m.root, 0
		m.flatten()
		return
	}
	m.shown, m.matches = filtered(m.root.Path, m.files, m.query.String())
	m.rows = nil
	m.flatten()
	for i, r := range m.rows {
		if !r.n.Dir {
			m.moveTo(i)
			break
		}
	}
}

// clearFilter goes back to the tree, at the file the filter was on.
func (m *model) clearFilter() {
	m.filtering = false
	m.query = line{}
	if m.shown == m.root {
		return
	}
	sel := m.cur()
	m.shown = m.root
	m.rows = nil
	var n *Node
	if sel != nil {
		n = m.root.find(sel.Path)
	}
	m.flatten()
	m.selectNode(n)
	m.syncWatch()
}

func (m *model) filterKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "ctrl+c", "ctrl+g":
		m.clearFilter()
	case "enter":
		m.filtering = false
		if len(m.query.text) == 0 {
			m.clearFilter()
		}
	case "down", "ctrl+n":
		m.moveTo(m.cursor + 1)
	case "up", "ctrl+p":
		m.moveTo(m.cursor - 1)
	default:
		if m.query.edit(msg) {
			m.applyFilter()
		}
	}
	return m, nil
}

func (m *model) promptKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	p := m.prompt
	k := msg.String()
	if p.confirm {
		m.prompt = nil
		if k == "y" {
			return m, m.finish(p, "")
		}
		return m, nil
	}
	switch k {
	case "esc", "ctrl+c", "ctrl+g":
		m.prompt = nil
	case "enter":
		m.prompt = nil
		if text := p.line.String(); text != "" && text != p.start {
			return m, m.finish(p, text)
		}
	default:
		p.line.edit(msg)
	}
	return m, nil
}

// finish runs a file operation, then shows its result in the tree.
func (m *model) finish(p *prompt, text string) tea.Cmd {
	target, err := p.act(text)
	if err != nil {
		m.fail(err)
		return nil
	}
	m.clearFilter()
	m.root.refresh()
	m.files = nil
	m.flatten()
	if n := m.root.find(target); n != nil {
		m.flatten()
		m.selectNode(n)
	}
	m.syncWatch()
	cmds := []tea.Cmd{m.loadGit()}
	if ed := m.ed; p.after != nil && ed != nil {
		cmds = append(cmds, func() tea.Msg { p.after(ed, target); return nil })
	}
	return tea.Batch(cmds...)
}

// resolve reads a path typed in a prompt: relative to the top of the tree, or
// absolute, or under ~.
func (m *model) resolve(text string) string {
	if strings.HasPrefix(text, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, text[2:])
		}
	}
	if filepath.IsAbs(text) {
		return filepath.Clean(text)
	}
	return filepath.Join(m.root.Path, text)
}

func (m *model) rel(path string) string {
	r, err := filepath.Rel(m.root.Path, path)
	if err != nil || r == "." {
		return ""
	}
	return r
}

func (m *model) askAdd(n *Node, dir bool) {
	base := m.root.Path
	if n != nil {
		base = n.Path
		if !n.Dir {
			base = filepath.Dir(base)
		}
	}
	start := m.rel(base)
	if start != "" {
		start += "/"
	}
	label := "add"
	if dir {
		label = "add folder"
	}
	p := &prompt{label: label, start: start}
	p.line.set(start)
	p.act = func(text string) (string, error) {
		path := m.resolve(text)
		return path, create(path, dir || strings.HasSuffix(text, "/"))
	}
	m.prompt = p
}

func (m *model) askMove(n *Node, k string) {
	from := n.Path
	p := &prompt{}
	switch k {
	case "r":
		p.label, p.start = "rename", n.Name
	case "m":
		p.label, p.start = "move", m.rel(from)
	case "c":
		p.label, p.start = "copy", m.rel(from)
	}
	p.line.set(p.start)
	p.act = func(text string) (string, error) {
		to := m.resolve(text)
		if k == "r" {
			to = filepath.Join(filepath.Dir(from), text)
		}
		if k == "c" {
			return to, copyPath(from, to)
		}
		return to, move(from, to)
	}
	if k != "c" {
		p.after = func(ed *editor, to string) {
			var x any
			ed.lua(renameLua, &x, from, to)
		}
	}
	m.prompt = p
}

func (m *model) askTrash(n *Node) {
	path := n.Path
	m.prompt = &prompt{
		label:   "trash " + n.Name + "? y/n",
		confirm: true,
		act: func(string) (string, error) {
			return filepath.Dir(path), trash(path)
		},
		after: func(ed *editor, _ string) {
			var x any
			ed.lua(trashLua, &x, path)
		},
	}
}
