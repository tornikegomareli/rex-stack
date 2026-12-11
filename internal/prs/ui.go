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

// The inbox has two tabs.
const (
	prTab = iota
	issueTab
)

// Run shows the inbox until the person quits.
func Run(o Options) error {
	th := loadTheme() // asks the terminal, so it comes first
	go tree.HoldWidth(o.Self, width)
	m := &model{o: o, th: th, inbox: Cached(), issues: CachedIssues()}
	m.tried, m.issuesTried = m.inbox.At, m.issues.At
	m.build()
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

// item is a line of the list: a section's header, a pull request or an
// issue.
type item struct {
	header string
	count  int
	pr     *PR
	issue  *Issue
	owner  *Pane
}

func (it item) entry() bool { return it.pr != nil || it.issue != nil }

func (it item) key() string {
	switch {
	case it.pr != nil:
		return "pr " + it.pr.Key()
	case it.issue != nil:
		return "issue " + it.issue.Key()
	}
	return ""
}

func (it item) url() string {
	if it.pr != nil {
		return it.pr.URL
	}
	return it.issue.URL
}

type model struct {
	o      Options
	th     theme
	w, h   int
	inbox  Inbox
	issues Issues
	panes  []Pane
	tab    int
	items  []item
	cur    int  // the selected item, always an entry when there is one
	moved  bool // the person moved the selection, so it stays on its entry
	top    int  // the first line shown

	filter string
	typing bool

	loading       bool
	tried         time.Time // the last read of pull requests, or its start
	issuesLoading bool
	issuesTried   time.Time
	panesBusy     bool
	panesAt       time.Time // zero until the panes were read once
	err           string
	issuesErr     string

	said   string
	sayCol lipgloss.Color
	saidAt time.Time

	send *sending
}

// sending is the screen that shows what goes to an agent, and where, before
// it goes.
type sending struct {
	key, label  string // the entry's key, and "#9" or "issue #12"
	title, repo string
	file        string // where a long message is kept

	gathered bool
	compose  func(note string) string
	count    string // what the message has
	empty    bool   // nothing to fix, so only a note makes it worth sending
	err      error
	targets  []Target
	tErr     error
	ti       int // the chosen target

	note    string
	noting  bool
	scroll  int
	busy    bool
	sendErr error
}

func (s *sending) target() *Target {
	if s.ti < len(s.targets) {
		return &s.targets[s.ti]
	}
	return nil
}

type (
	fetchedMsg struct {
		in  Inbox
		err error
	}
	issuesMsg struct {
		is  Issues
		err error
	}
	panesMsg struct {
		panes []Pane
		err   error
	}
	tickMsg     time.Time
	gatheredMsg struct {
		key     string
		compose func(string) string
		count   string
		empty   bool
		err     error
		targets []Target
		tErr    error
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

func fetchIssues(repos []string) tea.Cmd {
	return func() tea.Msg {
		is, err := FetchIssues(repos)
		return issuesMsg{is, err}
	}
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

// readIssues reads the issues when they are a minute old, or when the panes
// show other repositories than the last read did.
func (m *model) readIssues(now bool) tea.Cmd {
	if m.issuesLoading || m.panesAt.IsZero() {
		return nil
	}
	repos := Repos(m.panes)
	since := time.Since(m.issuesTried)
	if !now && since < poll && (slices.Equal(repos, m.issues.Repos) || since < 10*time.Second) {
		return nil
	}
	m.issuesLoading, m.issuesTried = true, time.Now()
	return fetchIssues(repos)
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
		cmds := []tea.Cmd{tick(), m.readIssues(false)}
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
	case issuesMsg:
		m.issuesLoading = false
		if msg.err != nil {
			m.issuesErr = msg.err.Error()
			break
		}
		m.issues, m.issuesErr = msg.is, ""
		SaveIssues(msg.is)
		m.build()
	case panesMsg:
		m.panesBusy, m.panesAt = false, time.Now()
		if msg.err == nil {
			m.panes = msg.panes
			m.build()
			return m, m.readIssues(false)
		}
	case gatheredMsg:
		if s := m.send; s != nil && s.key == msg.key {
			s.gathered = true
			s.compose, s.count, s.empty, s.err = msg.compose, msg.count, msg.empty, msg.err
			s.targets, s.tErr = msg.targets, msg.tErr
		}
	case sentMsg:
		if s := m.send; s != nil && s.key == msg.key {
			s.busy = false
			if msg.err != nil {
				s.sendErr = msg.err
				break
			}
			m.send = nil
			m.say(m.th.green, "sent "+s.label+" to "+msg.to)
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

// build lists the tab's entries in sections. Pull requests go in three:
// those a pane works on, the person's others, and those that ask for their
// review. Issues go in one section for each repository.
func (m *model) build() {
	var keep string
	if it := m.selected(); it != nil && m.moved {
		keep = it.key()
	}
	m.items = nil
	type section struct {
		title string
		list  []item
	}
	var sections []section
	if m.tab == prTab {
		var own, mine, asked []item
		for i := range m.inbox.Open {
			p := &m.inbox.Open[i]
			if !m.matches(fmt.Sprintf("#%d %s %s %s %s", p.Number, p.Title, p.Repo, p.Branch, p.Author)) {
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
		for _, list := range [][]item{own, mine, asked} {
			slices.SortStableFunc(list, func(a, b item) int { return b.pr.Updated.Compare(a.pr.Updated) })
		}
		sections = []section{{"IN YOUR PANES", own}, {"YOURS", mine}, {"ASKED FOR YOUR REVIEW", asked}}
	} else {
		byRepo := map[string]*section{}
		for i := range m.issues.List {
			is := &m.issues.List[i]
			if !m.matches(fmt.Sprintf("#%d %s %s %s %s %s", is.Number, is.Title, is.Repo, is.Author, strings.Join(is.Labels, " "), strings.Join(is.Assignees, " "))) {
				continue
			}
			s := byRepo[is.Repo]
			if s == nil {
				s = &section{title: is.Repo}
				byRepo[is.Repo] = s
			}
			s.list = append(s.list, item{issue: is})
		}
		for _, s := range byRepo {
			slices.SortStableFunc(s.list, func(a, b item) int { return b.issue.Updated.Compare(a.issue.Updated) })
			sections = append(sections, *s)
		}
		// The repository with the newest issue comes first.
		slices.SortFunc(sections, func(a, b section) int { return b.list[0].issue.Updated.Compare(a.list[0].issue.Updated) })
	}
	for _, s := range sections {
		if len(s.list) > 0 {
			m.items = append(m.items, item{header: s.title, count: len(s.list)})
			m.items = append(m.items, s.list...)
		}
	}
	m.cur = -1
	for i, it := range m.items {
		if it.entry() && (m.cur < 0 || it.key() == keep) {
			m.cur = i
			if it.key() == keep {
				break
			}
		}
	}
	m.reveal()
}

func (m *model) matches(hay string) bool {
	return m.filter == "" || strings.Contains(strings.ToLower(hay), strings.ToLower(m.filter))
}

func (m *model) selected() *item {
	if m.cur < 0 || m.cur >= len(m.items) || !m.items[m.cur].entry() {
		return nil
	}
	return &m.items[m.cur]
}

// lines lists the item on each line of the list: a header takes a line, and
// a blank line before it; an entry takes two lines.
func (m *model) lines() []int {
	var out []int
	for i, it := range m.items {
		if !it.entry() {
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

// reveal scrolls so the selected entry shows, with its header when it is the
// first of its section.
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
	if m.cur > 0 && !m.items[m.cur-1].entry() {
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
		if m.items[i].entry() {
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
	case "tab", "shift+tab":
		m.tab = 1 - m.tab
		m.cur, m.moved, m.top = -1, false, 0
		m.build()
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
		cmds := []tea.Cmd{readPanes, m.readIssues(true)}
		if !m.loading {
			m.loading, m.tried = true, time.Now()
			cmds = append(cmds, fetch)
		}
		return tea.Batch(cmds...)
	case "o":
		if it != nil {
			url := it.url()
			return func() tea.Msg { return doneMsg{err: exec.Command("open", url).Run()} }
		}
	case "enter", "d":
		switch {
		case it == nil:
		case it.pr != nil:
			return m.diff(*it.pr)
		default:
			url := it.url()
			return func() tea.Msg { return doneMsg{err: exec.Command("open", url).Run()} }
		}
	case "s":
		if it != nil {
			return m.startSend(*it)
		}
	}
	return nil
}

// startSend opens the send screen, and reads what to send and where.
func (m *model) startSend(it item) tea.Cmd {
	key, login := it.key(), m.inbox.Login
	if pr := it.pr; pr != nil {
		m.send = &sending{key: key, label: fmt.Sprintf("#%d", pr.Number), title: pr.Title, repo: pr.Repo, file: FileName(pr.Repo, pr.Number)}
		pr := *pr
		return func() tea.Msg {
			msg := gatheredMsg{key: key}
			fb, err := Gather(pr, login)
			if msg.err = err; err == nil {
				msg.compose, msg.count, msg.empty = fb.Message, fb.Count(), fb.Empty()
			}
			t, err := FindTarget(pr)
			if msg.tErr = err; err == nil {
				msg.targets = []Target{t}
			}
			return msg
		}
	}
	is := *it.issue
	m.send = &sending{key: key, label: fmt.Sprintf("issue #%d", is.Number), title: is.Title, repo: is.Repo, file: FileName(is.Repo, is.Number)}
	return func() tea.Msg {
		msg := gatheredMsg{key: key}
		fb, err := GatherIssue(is)
		if msg.err = err; err == nil {
			msg.compose, msg.count = fb.Message, fb.Count()
		}
		msg.targets, msg.tErr = IssueTargets(is)
		return msg
	}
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
		if i := m.top + msg.Y - 2; msg.Y >= 2 && i < len(lines) && i-m.top < m.listH() && lines[i] >= 0 && m.items[lines[i]].entry() {
			m.cur, m.moved = lines[i], true
			m.reveal()
		}
	}
}

func (m *model) canSend() bool {
	s := m.send
	t := s.target()
	return s.gathered && s.err == nil && s.tErr == nil && t != nil && !s.busy && !t.Waiting() &&
		(!s.empty || strings.TrimSpace(s.note) != "")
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
		if s.gathered && s.err == nil {
			s.noting = true
		}
	case "t":
		if len(s.targets) > 1 && !s.busy {
			s.ti = (s.ti + 1) % len(s.targets)
			s.sendErr = nil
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
		key, target, text, file := s.key, *s.target(), s.compose(s.note), s.file
		return func() tea.Msg {
			// The agent may have changed state or ended since the screen opened.
			t, err := target.Refresh()
			if err == nil {
				err = t.Send(text, file)
			}
			return sentMsg{key: key, to: t.Name(), err: err}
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
