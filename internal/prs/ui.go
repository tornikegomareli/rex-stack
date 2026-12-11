package prs

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/tornikegomareli/rex-stack/internal/rex"
	"github.com/tornikegomareli/rex-stack/internal/tree"
)

// Options says where the inbox runs.
type Options struct {
	Self string // the inbox's own pane
}

const (
	width      = 72               // columns the inbox's pane takes
	poll       = time.Minute      // how often GitHub is read
	panesEvery = 5 * time.Second  // how often the panes and their branches are read
	sayFor     = 10 * time.Second // how long a line under the list stays
)

// Run shows the inbox until the person quits.
func Run(o Options) error {
	th := loadTheme() // asks the terminal, so it comes first
	go tree.HoldWidth(o.Self, width)
	m := &model{o: o, th: th, inbox: Cached()}
	m.tried = m.inbox.At
	m.build()
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

type item struct {
	header string // a section's title, when pr is nil
	count  int
	pr     *PR
	owner  *Pane
}

type model struct {
	o     Options
	th    theme
	w, h  int
	inbox Inbox
	panes []Pane
	items []item
	cur   int  // the selected item, always a pull request when there is one
	moved bool // the person moved the selection, so it stays on its pull request
	top   int  // the first line shown

	filter string
	typing bool

	loading   bool
	tried     time.Time // the last read of GitHub, or its start
	panesBusy bool
	panesAt   time.Time
	err       string

	said   string
	sayCol lipgloss.Color
	saidAt time.Time

	send *sending
}

// sending is the screen that shows what goes to the agent before it goes.
type sending struct {
	pr       PR
	fb       *Feedback
	fbErr    error
	target   *Target
	tErr     error
	note     string
	noting   bool
	scroll   int
	busy     bool
	sendErr  error
	gathered bool
}

type (
	fetchedMsg struct {
		in  Inbox
		err error
	}
	panesMsg struct {
		panes []Pane
		err   error
	}
	tickMsg     time.Time
	gatheredMsg struct {
		key   string
		fb    Feedback
		fbErr error
		t     Target
		tErr  error
	}
	sentMsg struct {
		key string
		to  string
		err error
	}
	doneMsg struct {
		text string
		err  error
	}
)

func fetch() tea.Msg {
	in, err := Fetch()
	return fetchedMsg{in, err}
}

func readPanes() tea.Msg {
	p, err := Panes()
	return panesMsg{p, err}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *model) Init() tea.Cmd {
	m.panesBusy = true
	cmds := []tea.Cmd{readPanes, tick()}
	if time.Since(m.tried) >= poll {
		m.loading, m.tried = true, time.Now()
		cmds = append(cmds, fetch)
	}
	return tea.Batch(cmds...)
}

func (m *model) say(col lipgloss.Color, text string) {
	m.said, m.sayCol, m.saidAt = text, col, time.Now()
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.reveal()
	case tickMsg:
		cmds := []tea.Cmd{tick()}
		if !m.loading && time.Since(m.tried) >= poll {
			m.loading, m.tried = true, time.Now()
			cmds = append(cmds, fetch)
		}
		if !m.panesBusy && time.Since(m.panesAt) >= panesEvery {
			m.panesBusy = true
			cmds = append(cmds, readPanes)
		}
		return m, tea.Batch(cmds...)
	case fetchedMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err.Error()
			break
		}
		changes := Changes(m.inbox, msg.in)
		m.inbox, m.err = msg.in, ""
		Save(msg.in)
		if len(changes) > 0 {
			c := changes[len(changes)-1]
			m.say(m.kindColor(c.Kind), short(c.PR.Repo)+" "+c.Text)
		}
		m.build()
	case panesMsg:
		m.panesBusy, m.panesAt = false, time.Now()
		if msg.err == nil {
			m.panes = msg.panes
			m.build()
		}
	case gatheredMsg:
		if s := m.send; s != nil && s.pr.Key() == msg.key {
			s.gathered = true
			s.fb, s.fbErr = &msg.fb, msg.fbErr
			s.target, s.tErr = &msg.t, msg.tErr
		}
	case sentMsg:
		if s := m.send; s != nil && s.pr.Key() == msg.key {
			s.busy = false
			if msg.err != nil {
				s.sendErr = msg.err
				break
			}
			m.send = nil
			m.say(m.th.green, fmt.Sprintf("sent #%d to %s", s.pr.Number, msg.to))
		}
	case doneMsg:
		if msg.err != nil {
			m.say(m.th.red, msg.err.Error())
		} else if msg.text != "" {
			m.say(m.th.dim, msg.text)
		}
	case tea.KeyMsg:
		if m.send != nil {
			return m, m.sendKey(msg)
		}
		return m, m.key(msg)
	case tea.MouseMsg:
		m.mouse(msg)
	}
	return m, nil
}

func (m *model) kindColor(kind string) lipgloss.Color {
	switch kind {
	case "failed", "changes", "closed":
		return m.th.red
	case "passed", "approved", "merged":
		return m.th.green
	case "comments", "asked":
		return m.th.yellow
	}
	return m.th.accent
}

// build sorts the pull requests into sections: those a pane works on, the
// person's others, and those that ask for their review.
func (m *model) build() {
	var keep string
	if it := m.selected(); it != nil && m.moved {
		keep = it.pr.Key()
	}
	var own, mine, asked []item
	for i := range m.inbox.Open {
		p := &m.inbox.Open[i]
		if !m.matches(p) {
			continue
		}
		it := item{pr: p, owner: Owner(*p, m.panes)}
		switch {
		case it.owner != nil:
			own = append(own, it)
		case p.Asked:
			asked = append(asked, it)
		default:
			mine = append(mine, it)
		}
	}
	m.items = nil
	for _, list := range [][]item{own, mine, asked} {
		slices.SortStableFunc(list, func(a, b item) int { return b.pr.Updated.Compare(a.pr.Updated) })
	}
	for _, s := range []struct {
		title string
		list  []item
	}{{"IN YOUR PANES", own}, {"YOURS", mine}, {"ASKED FOR YOUR REVIEW", asked}} {
		if len(s.list) > 0 {
			m.items = append(m.items, item{header: s.title, count: len(s.list)})
			m.items = append(m.items, s.list...)
		}
	}
	m.cur = -1
	for i, it := range m.items {
		if it.pr != nil && (m.cur < 0 || it.pr.Key() == keep) {
			m.cur = i
			if it.pr.Key() == keep {
				break
			}
		}
	}
	m.reveal()
}

func (m *model) matches(p *PR) bool {
	if m.filter == "" {
		return true
	}
	hay := strings.ToLower(fmt.Sprintf("#%d %s %s %s %s", p.Number, p.Title, p.Repo, p.Branch, p.Author))
	return strings.Contains(hay, strings.ToLower(m.filter))
}

func (m *model) selected() *item {
	if m.cur < 0 || m.cur >= len(m.items) || m.items[m.cur].pr == nil {
		return nil
	}
	return &m.items[m.cur]
}

// lines lists the item on each line of the list: a header takes a line, and
// a blank line before it; a pull request takes two lines.
func (m *model) lines() []int {
	var out []int
	for i, it := range m.items {
		if it.pr == nil {
			if i > 0 {
				out = append(out, -1)
			}
			out = append(out, i)
		} else {
			out = append(out, i, i)
		}
	}
	return out
}

func (m *model) listH() int { return max(1, m.h-4) }

// reveal scrolls so the selected pull request shows, with its header when
// it is the first of its section.
func (m *model) reveal() {
	lines := m.lines()
	first, last := -1, -1
	for i, it := range lines {
		if it == m.cur {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		m.top = 0
		return
	}
	if m.cur > 0 && m.items[m.cur-1].pr == nil {
		first-- // the header
	}
	h := m.listH()
	if first < m.top {
		m.top = first
	}
	if last >= m.top+h {
		m.top = last - h + 1
	}
	m.top = max(0, min(m.top, len(lines)-h))
}

func (m *model) move(d int) {
	m.moved = true
	for i := m.cur + d; i >= 0 && i < len(m.items); i += d {
		if m.items[i].pr != nil {
			m.cur = i
			break
		}
	}
	m.reveal()
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	if m.typing {
		switch k {
		case "enter":
			m.typing = false
		case "esc":
			m.typing, m.filter = false, ""
		case "backspace":
			m.filter = dropLast(m.filter)
		case "ctrl+u":
			m.filter = ""
		case "ctrl+c":
			return tea.Quit
		default:
			if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
				m.filter += string(msg.Runes)
			}
		}
		m.build()
		return nil
	}
	it := m.selected()
	switch k {
	case "q", "ctrl+c":
		return tea.Quit
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "g", "home":
		m.cur = -1
		m.move(1)
	case "G", "end":
		m.cur = len(m.items)
		m.move(-1)
	case "pgdown", "ctrl+d":
		for range m.listH() / 4 {
			m.move(1)
		}
	case "pgup", "ctrl+u":
		for range m.listH() / 4 {
			m.move(-1)
		}
	case "/":
		m.typing = true
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.build()
		}
	case "r":
		if !m.loading {
			m.loading, m.tried = true, time.Now()
			return tea.Batch(fetch, readPanes)
		}
	case "o":
		if it != nil {
			url := it.pr.URL
			return func() tea.Msg { return doneMsg{err: exec.Command("open", url).Run()} }
		}
	case "enter", "d":
		if it != nil {
			return m.diff(*it.pr)
		}
	case "s":
		if it != nil {
			m.send = &sending{pr: *it.pr}
			pr, login := *it.pr, m.inbox.Login
			return func() tea.Msg {
				msg := gatheredMsg{key: pr.Key()}
				msg.fb, msg.fbErr = Gather(pr, login)
				msg.t, msg.tErr = FindTarget(pr)
				return msg
			}
		}
	}
	return nil
}

// diff opens the pull request's diff in a floating pane, from a clone that a
// pane has open. Without one, it opens the diff in the browser.
func (m *model) diff(pr PR) tea.Cmd {
	dir, remote := Checkout(pr.Repo, m.panes)
	if dir == "" {
		return func() tea.Msg {
			err := exec.Command("open", pr.URL+"/files").Run()
			return doneMsg{text: "No pane has a clone of " + pr.Repo + ", so the diff opened in the browser", err: err}
		}
	}
	self := m.o.Self
	return func() tea.Msg {
		exe, err := os.Executable()
		if err != nil {
			return doneMsg{err: err}
		}
		place, err := rex.Locate(self)
		if err != nil {
			return doneMsg{err: err}
		}
		cmd := []string{exe, "prs", "diff", "--dir", dir, "--remote", remote, pr.Repo, fmt.Sprint(pr.Number)}
		_, err = rex.Float(place, [4]float64{0.04, 0.04, 0.92, 0.92}, fmt.Sprintf("#%d", pr.Number), cmd, true)
		return doneMsg{err: err}
	}
}

func (m *model) mouse(msg tea.MouseMsg) {
	if msg.Action != tea.MouseActionPress {
		return
	}
	if s := m.send; s != nil {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			s.scroll = max(0, s.scroll-3)
		case tea.MouseButtonWheelDown:
			s.scroll += 3
		}
		return
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.move(-1)
	case tea.MouseButtonWheelDown:
		m.move(1)
	case tea.MouseButtonLeft:
		lines := m.lines()
		if i := m.top + msg.Y - 2; msg.Y >= 2 && i < len(lines) && i-m.top < m.listH() && lines[i] >= 0 && m.items[lines[i]].pr != nil {
			m.cur, m.moved = lines[i], true
			m.reveal()
		}
	}
}

func (m *model) canSend() bool {
	s := m.send
	return s.gathered && s.fbErr == nil && s.tErr == nil && !s.busy && !s.target.Waiting() &&
		(!s.fb.Empty() || strings.TrimSpace(s.note) != "")
}

func (m *model) sendKey(msg tea.KeyMsg) tea.Cmd {
	s, k := m.send, msg.String()
	if s.noting {
		switch k {
		case "enter", "esc":
			s.noting = false
		case "backspace":
			s.note = dropLast(s.note)
		case "ctrl+u":
			s.note = ""
		case "ctrl+c":
			return tea.Quit
		default:
			if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
				s.note += string(msg.Runes)
			}
		}
		return nil
	}
	switch k {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q":
		m.send = nil
	case "n":
		if s.gathered && s.fbErr == nil {
			s.noting = true
		}
	case "j", "down":
		s.scroll++
	case "k", "up":
		s.scroll = max(0, s.scroll-1)
	case "pgdown", "ctrl+d", " ":
		s.scroll += max(1, m.h/2)
	case "pgup", "ctrl+u":
		s.scroll = max(0, s.scroll-max(1, m.h/2))
	case "enter":
		if !m.canSend() {
			return nil
		}
		s.busy, s.sendErr = true, nil
		pr, text := s.pr, s.fb.Message(s.note)
		return func() tea.Msg {
			// The panes may have changed since the screen opened.
			t, err := FindTarget(pr)
			if err == nil {
				err = t.Send(text, pr)
			}
			return sentMsg{key: pr.Key(), to: t.Name(), err: err}
		}
	}
	return nil
}

func dropLast(s string) string {
	_, n := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-n]
}

// short is a repository's name without its owner.
func short(repo string) string {
	_, name, _ := strings.Cut(repo, "/")
	return name
}

func age(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dw", int(d.Hours()/24/7))
	}
	return t.Format("Jan 2")
}
