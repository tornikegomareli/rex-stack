package prs

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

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
	head       = 3                // lines above the list: the title, the tabs, the filters
)

// The tabs: the repository's pull requests and issues, and the person's
// pull requests in every repository.
const (
	prTab = iota
	issueTab
	allTab
)

var tabNames = []string{"Pull requests", "Issues", "All repos"}

// filters are each tab's filters, as GitHub has them. The first is the
// tab's default.
var filters = [][]string{
	prTab:    {"All", "Yours", "Assigned to you", "Review requested"},
	issueTab: {"All", "Yours", "Assigned to you"},
	allTab:   {"Yours", "Review requested"},
}

// Run shows the inbox until the person quits.
func Run(o Options) error {
	th := loadTheme() // asks the terminal, so it comes first
	go tree.HoldWidth(o.Self, width)
	m := &model{o: o, th: th, inbox: Cached(), tab: allTab}
	m.allTried = m.inbox.At
	if place, err := rex.Locate(o.Self); err == nil {
		m.session = place.Session
	}
	m.rescope()
	m.loadReviews()
	_, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	return err
}

// item is a pull request or an issue in the list.
type item struct {
	pr    *PR
	issue *Issue
	owner *Pane
}

func (it item) key() string {
	if it.pr != nil {
		return "pr " + it.pr.Key()
	}
	return "issue " + it.issue.Key()
}

func (it item) url() string {
	if it.pr != nil {
		return it.pr.URL
	}
	return it.issue.URL
}

type model struct {
	o       Options
	th      theme
	w, h    int
	session string   // the inbox's Rex session, whose key sets its repository
	repo    string   // the repository it shows, in lower case; empty for none
	scoped  bool     // the scope was read once
	view    RepoView // the repository's pull requests and issues
	inbox   Inbox    // the person's pull requests in every repository
	panes   []Pane

	tab    int
	filter [3]int // each tab's filter
	items  []item
	counts []int // how many entries each filter of the tab shows
	cur    int   // the selected item
	moved  bool  // the person moved the selection, so it stays on its entry
	top    int   // the first item shown

	search string
	typing bool

	loading    bool
	tried      time.Time // the last read of the repository, or its start
	allLoading bool
	allTried   time.Time
	panesBusy  bool
	panesAt    time.Time
	err        string
	allErr     string

	said   string
	sayCol lipgloss.Color
	saidAt time.Time

	send *sending
	ask  *asking

	reviews   map[string]*reviewState // agent reviews, by pull request
	reviewsAt time.Time
	review    *reviewScreen

	leftovers []Leftover // what merged pull requests left in the clones
	cleanup   *cleanupScreen
	help      bool
	issue     *issueScreen
}

// helpKeys are all the inbox's keys, which ? shows.
var helpKeys = [][2]string{
	{"j k", "move"},
	{"tab", "next tab: pull requests, issues, all repositories"},
	{"f F", "next or last filter"},
	{"/", "search"},
	{"enter d", "the pull request's diff, or the issue"},
	{"s", "send the pull request's feedback, or the issue, to an agent"},
	{"c", "go to the pane on the branch, or check it out in a new one"},
	{"R", "an agent reviews the pull request; R again shows what it found"},
	{"m", "merge the pull request, or turn auto-merge on or off"},
	{"x", "clean up what merged pull requests left"},
	{"o", "open on GitHub"},
	{"r", "read GitHub now"},
	{"q", "quit"},
}

// cleanupScreen lists what merged pull requests left, to pick what goes.
type cleanupScreen struct {
	picked []bool
	cur    int
	busy   bool
}

// cleanable counts the leftovers that can go.
func (m *model) cleanable() int {
	n := 0
	for _, l := range m.leftovers {
		if l.Why == "" {
			n++
		}
	}
	return n
}

// reviewState is an agent's review of a pull request, and what it found.
type reviewState struct {
	run      ReviewRun
	findings []Finding
	done     bool
	err      error
}

// reviewScreen shows a review's findings, to pick the ones to post.
type reviewScreen struct {
	key    string
	picked []bool
	cur    int
}

// asking is a question that waits for y before anything goes to GitHub or
// changes files. It reads what it needs first.
type asking struct {
	title string
	text  string // the question, or what is being read
	warn  string
	err   error // why it can't be done
	run   func() error
	done  string // what to say after
	ready bool
	busy  bool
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
	repoMsg struct {
		repo string
		v    RepoView
		err  error
	}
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
	askReadyMsg struct {
		title, text, warn, done string
		run                     func() error
		err                     error
	}
	askDoneMsg struct {
		title, done string
		err         error
	}
	reviewMsg struct {
		key string
		run ReviewRun
		err error
	}
	leftoversMsg struct {
		repo string
		list []Leftover
	}
	cleanedMsg struct {
		text string
		err  error
	}
)

// findLeftovers looks for what the repository's merged pull requests left.
func (m *model) findLeftovers() tea.Cmd {
	repo, merged, panes := m.repo, m.view.Merged, m.panes
	if repo == "" || len(merged) == 0 || len(panes) == 0 {
		m.leftovers = nil
		return nil
	}
	return func() tea.Msg { return leftoversMsg{repo, Leftovers(repo, merged, panes)} }
}

func fetchAll() tea.Msg {
	in, err := Fetch()
	return fetchedMsg{in, err}
}

func fetchRepo(repo string) tea.Cmd {
	return func() tea.Msg {
		v, err := FetchRepo(repo)
		return repoMsg{repo, v, err}
	}
}

func readPanes() tea.Msg {
	p, err := Panes()
	return panesMsg{p, err}
}

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// rescope reads the repository that the key last set, and shows it from
// the last saved read until GitHub is read again.
func (m *model) rescope() {
	repo := Scope(m.session)
	if m.scoped && repo == m.repo {
		return // the key was pressed in the same repository, or not at all
	}
	m.scoped = true
	m.repo, m.err, m.loading = repo, "", false
	m.filter = [3]int{} // a repository opens on GitHub's default: all
	m.view = RepoView{}
	m.tab = allTab
	if repo != "" {
		m.view = CachedRepo(repo)
		m.tab = prTab
	}
	m.tried = m.view.At
	m.cur, m.moved, m.top = 0, false, 0
	m.build()
}

// reads starts the reads of GitHub that are due: the repository's every
// minute, and every repository's while its tab shows.
func (m *model) reads() tea.Cmd {
	var cmds []tea.Cmd
	if m.repo != "" && !m.loading && time.Since(m.tried) >= poll {
		m.loading, m.tried = true, time.Now()
		cmds = append(cmds, fetchRepo(m.repo))
	}
	if m.tab == allTab && !m.allLoading && time.Since(m.allTried) >= poll {
		m.allLoading, m.allTried = true, time.Now()
		cmds = append(cmds, fetchAll)
	}
	return tea.Batch(cmds...)
}

func (m *model) Init() tea.Cmd {
	m.panesBusy = true
	return tea.Batch(readPanes, tick(), m.reads())
}

func (m *model) say(col lipgloss.Color, text string) {
	m.said, m.sayCol, m.saidAt = text, col, time.Now()
}

func (m *model) login() string {
	if m.view.Login != "" {
		return m.view.Login
	}
	return m.inbox.Login
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.reveal()
	case tickMsg:
		m.rescope()
		m.readReviews()
		cmds := []tea.Cmd{tick(), m.reads()}
		if !m.panesBusy && time.Since(m.panesAt) >= panesEvery {
			m.panesBusy = true
			cmds = append(cmds, readPanes)
		}
		return m, tea.Batch(cmds...)
	case repoMsg:
		if msg.repo != m.repo {
			break // the key set another repository since
		}
		m.loading = false
		if msg.err != nil {
			m.err = msg.err.Error()
			break
		}
		changes := Changes(Inbox{At: m.view.At, Open: m.view.PRs}, Inbox{At: msg.v.At, Open: msg.v.PRs})
		m.view, m.err = msg.v, ""
		SaveRepo(msg.v)
		if len(changes) > 0 {
			c := changes[len(changes)-1]
			m.say(m.kindColor(c.Kind), c.Text)
		}
		m.build()
		return m, m.findLeftovers()
	case leftoversMsg:
		if msg.repo == m.repo && m.cleanup == nil {
			m.leftovers = msg.list
		}
	case cleanedMsg:
		m.cleanup = nil
		if msg.err != nil {
			m.say(m.th.red, strings.TrimPrefix(msg.text+"; ", "; ")+msg.err.Error())
		} else {
			m.say(m.th.green, msg.text)
		}
		return m, tea.Batch(readPanes, m.findLeftovers())
	case fetchedMsg:
		m.allLoading = false
		if msg.err != nil {
			m.allErr = msg.err.Error()
			break
		}
		m.inbox, m.allErr = msg.in, ""
		Save(msg.in)
		m.build()
	case panesMsg:
		first := m.panes == nil
		m.panesBusy, m.panesAt = false, time.Now()
		if msg.err == nil {
			m.panes = msg.panes
			m.build()
			if first {
				return m, m.findLeftovers()
			}
		}
	case issueReadMsg:
		if v := m.issue; v != nil && v.issue.Key() == msg.key {
			v.read, v.fb, v.err = true, msg.fb, msg.err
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
	case askReadyMsg:
		if a := m.ask; a != nil && a.title == msg.title {
			a.ready, a.text, a.warn, a.done, a.run, a.err = true, msg.text, msg.warn, msg.done, msg.run, msg.err
		}
	case askDoneMsg:
		if a := m.ask; a != nil && a.title == msg.title {
			a.busy = false
			if msg.err != nil {
				a.err = msg.err
				break
			}
			m.ask, m.review = nil, nil
			m.say(m.th.green, msg.done)
			m.loadReviews()
			m.tried, m.allTried = time.Time{}, time.Time{} // read GitHub again now
			return m, m.reads()
		}
	case reviewMsg:
		if msg.err != nil {
			m.say(m.th.red, msg.err.Error())
			break
		}
		m.reviews[msg.key] = &reviewState{run: msg.run}
		m.say(m.th.accent, fmt.Sprintf("an agent reviews #%d in a new pane", msg.run.Number))
	case tea.KeyMsg:
		if m.ask != nil {
			return m, m.askKey(msg)
		}
		if m.review != nil {
			return m, m.reviewKey(msg)
		}
		if m.cleanup != nil {
			return m, m.cleanupKey(msg)
		}
		if m.help {
			m.help = msg.String() == "ctrl+c"
			if m.help {
				return m, tea.Quit
			}
			return m, nil
		}
		if m.send != nil {
			return m, m.sendKey(msg)
		}
		if m.issue != nil {
			return m, m.issueKey(msg)
		}
		return m, m.key(msg)
	case tea.MouseMsg:
		return m, m.mouse(msg)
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

// keeps says whether filter f of the tab keeps a pull request.
func (m *model) keepsPR(f int, p *PR) bool {
	switch filters[m.tab][f] {
	case "Yours":
		return p.Author == m.login() && !(m.tab == allTab && p.Asked)
	case "Assigned to you":
		return slices.Contains(p.Assignees, m.login())
	case "Review requested":
		return p.Asked
	}
	return true
}

func (m *model) keepsIssue(f int, is *Issue) bool {
	switch filters[m.tab][f] {
	case "Yours":
		return is.Author == m.login()
	case "Assigned to you":
		return slices.Contains(is.Assignees, m.login())
	}
	return true
}

// build lists the tab's entries that its filter and the search keep, the
// newest first, as GitHub lists them, and counts what each filter keeps.
func (m *model) build() {
	var keep string
	if it := m.selected(); it != nil && m.moved {
		keep = it.key()
	}
	m.items = nil
	m.counts = make([]int, len(filters[m.tab]))
	add := func(it item, keeps func(f int) bool) {
		for f := range m.counts {
			if keeps(f) {
				m.counts[f]++
			}
		}
		if keeps(m.filter[m.tab]) {
			m.items = append(m.items, it)
		}
	}
	switch m.tab {
	case prTab, allTab:
		list := m.view.PRs
		if m.tab == allTab {
			list = m.inbox.Open
		}
		for i := range list {
			p := &list[i]
			if m.matches(fmt.Sprintf("#%d %s %s %s %s", p.Number, p.Title, p.Repo, p.Branch, p.Author)) {
				add(item{pr: p, owner: Owner(*p, m.panes)}, func(f int) bool { return m.keepsPR(f, p) })
			}
		}
		slices.SortStableFunc(m.items, func(a, b item) int { return b.pr.Created.Compare(a.pr.Created) })
	case issueTab:
		for i := range m.view.Issues {
			is := &m.view.Issues[i]
			if m.matches(fmt.Sprintf("#%d %s %s %s %s", is.Number, is.Title, is.Author, strings.Join(is.Labels, " "), strings.Join(is.Assignees, " "))) {
				add(item{issue: is}, func(f int) bool { return m.keepsIssue(f, is) })
			}
		}
		slices.SortStableFunc(m.items, func(a, b item) int { return b.issue.Created.Compare(a.issue.Created) })
	}
	m.cur = 0
	for i, it := range m.items {
		if it.key() == keep {
			m.cur = i
		}
	}
	m.reveal()
}

func (m *model) matches(hay string) bool {
	return m.search == "" || strings.Contains(strings.ToLower(hay), strings.ToLower(m.search))
}

func (m *model) selected() *item {
	if m.cur < 0 || m.cur >= len(m.items) {
		return nil
	}
	return &m.items[m.cur]
}

// listH is how many items the list shows. Each takes two lines.
func (m *model) listH() int { return max(1, (m.h-head-2)/2) }

// reveal scrolls so the selected item shows.
func (m *model) reveal() {
	h := m.listH()
	if m.cur < m.top {
		m.top = m.cur
	}
	if m.cur >= m.top+h {
		m.top = m.cur - h + 1
	}
	m.top = max(0, min(m.top, len(m.items)-h))
}

func (m *model) move(d int) {
	m.moved = true
	m.cur = max(0, min(len(m.items)-1, m.cur+d))
	m.reveal()
}

// tabs are the tabs that can show: the repository's only when there is one.
func (m *model) tabs() []int {
	if m.repo == "" {
		return []int{allTab}
	}
	return []int{prTab, issueTab, allTab}
}

func (m *model) setTab(tab int) tea.Cmd {
	if !slices.Contains(m.tabs(), tab) || tab == m.tab {
		return nil
	}
	m.tab, m.cur, m.moved, m.top = tab, 0, false, 0
	m.build()
	return m.reads()
}

func (m *model) setFilter(f int) {
	n := len(filters[m.tab])
	m.filter[m.tab] = (f%n + n) % n
	m.cur, m.moved, m.top = 0, false, 0
	m.build()
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	if m.typing {
		switch k {
		case "enter":
			m.typing = false
		case "esc":
			m.typing, m.search = false, ""
		case "backspace":
			m.search = dropLast(m.search)
		case "ctrl+u":
			m.search = ""
		case "ctrl+c":
			return tea.Quit
		default:
			if msg.Type == tea.KeyRunes || msg.Type == tea.KeySpace {
				m.search += string(msg.Runes)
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
		tabs := m.tabs()
		i := slices.Index(tabs, m.tab)
		if k == "tab" {
			i++
		} else {
			i += len(tabs) - 1
		}
		return m.setTab(tabs[i%len(tabs)])
	case "f":
		m.setFilter(m.filter[m.tab] + 1)
	case "F":
		m.setFilter(m.filter[m.tab] - 1)
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "g", "home":
		m.move(-len(m.items))
	case "G", "end":
		m.move(len(m.items))
	case "pgdown", "ctrl+d":
		m.move(m.listH() / 2)
	case "pgup", "ctrl+u":
		m.move(-m.listH() / 2)
	case "/":
		m.typing = true
	case "esc":
		if m.search != "" {
			m.search = ""
			m.build()
		}
	case "r":
		m.tried, m.allTried = time.Time{}, time.Time{}
		return tea.Batch(readPanes, m.reads())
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
			return m.openIssue(*it.issue)
		}
	case "s":
		if it != nil {
			return m.startSend(*it)
		}
	case "m":
		if it != nil && it.pr != nil {
			return m.startMerge(*it.pr)
		}
	case "c":
		if it != nil && it.pr != nil {
			return m.checkout(*it.pr, it.owner)
		}
	case "R":
		if it != nil && it.pr != nil {
			return m.startReview(*it.pr, false)
		}
	case "?":
		m.help = true
	case "x":
		if len(m.leftovers) > 0 {
			m.cleanup = &cleanupScreen{picked: make([]bool, len(m.leftovers))}
			for i, l := range m.leftovers {
				m.cleanup.picked[i] = l.Why == ""
			}
		}
	}
	return nil
}

func (m *model) cleanupKey(msg tea.KeyMsg) tea.Cmd {
	c := m.cleanup
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q":
		if !c.busy {
			m.cleanup = nil
		}
	case "j", "down":
		c.cur = min(c.cur+1, len(m.leftovers)-1)
	case "k", "up":
		c.cur = max(c.cur-1, 0)
	case " ":
		if m.leftovers[c.cur].Why == "" {
			c.picked[c.cur] = !c.picked[c.cur]
		}
	case "enter":
		var list []Leftover
		for i, ok := range c.picked {
			if ok {
				list = append(list, m.leftovers[i])
			}
		}
		if len(list) == 0 || c.busy {
			return nil
		}
		c.busy = true
		return func() tea.Msg {
			text, err := CleanAll(list)
			return cleanedMsg{text, err}
		}
	}
	return nil
}

// showInHunk moves the review's Hunk window to a finding, and focuses it.
func showInHunk(run ReviewRun, f Finding) tea.Cmd {
	return func() tea.Msg {
		args := []string{"session", "navigate", "--repo", run.Dir}
		if f.Note != "" {
			args = append(args, "--comment", f.Note)
		} else {
			args = append(args, "--file", f.Path, "--new-line", fmt.Sprint(f.Line))
		}
		if _, err := runHunk(args...); err != nil {
			return doneMsg{err: fmt.Errorf("hunk session navigate: %w", err)}
		}
		place, err := rex.Locate(run.Hunk)
		if err != nil {
			return doneMsg{err: errors.New("the review's Hunk pane closed")}
		}
		return doneMsg{err: rex.Focus(place.Session, run.Hunk)}
	}
}

// findPR finds a pull request the inbox has read.
func (m *model) findPR(key string) *PR {
	for _, list := range [][]PR{m.view.PRs, m.inbox.Open} {
		for i := range list {
			if list[i].Key() == key {
				return &list[i]
			}
		}
	}
	return nil
}

func (m *model) loadReviews() {
	m.reviews = map[string]*reviewState{}
	for key, run := range Reviews() {
		m.reviews[key] = &reviewState{run: run}
	}
	m.reviewsAt = time.Time{}
	m.readReviews()
}

// readReviews reads, every few seconds, the findings of the reviews that
// still run.
func (m *model) readReviews() {
	if time.Since(m.reviewsAt) < 3*time.Second {
		return
	}
	m.reviewsAt = time.Now()
	for key, rs := range m.reviews {
		// Notes in Hunk can change after the agent ends, as the person adds
		// or deletes some, so those are read until the review is posted. The
		// list stays still while its screen is open.
		if rs.run.Posted || rs.done && rs.run.Hunk == "" || m.review != nil && m.review.key == key {
			continue
		}
		rs.findings, rs.done, rs.err = ReadFindings(rs.run)
	}
}

// startReview opens the findings of the pull request's review, focuses the
// review's pane while it runs, or starts a review.
func (m *model) startReview(pr PR, again bool) tea.Cmd {
	key := pr.Key()
	rs := m.reviews[key]
	switch {
	case rs == nil || rs.run.Posted || again:
	case rs.err != nil:
		m.say(m.th.red, rs.err.Error())
		return nil
	case !rs.done:
		block := rs.run.Block
		return func() tea.Msg {
			place, err := rex.Locate(block)
			if err != nil {
				return doneMsg{err: fmt.Errorf("the review's pane closed before it ended; R again starts a new review")}
			}
			return doneMsg{text: fmt.Sprintf("the review of #%d still runs", pr.Number), err: rex.Focus(place.Session, block)}
		}
	default:
		m.review = &reviewScreen{key: key, picked: make([]bool, len(rs.findings))}
		for i := range m.review.picked {
			m.review.picked[i] = true
		}
		return nil
	}
	panes, session := m.panes, m.session
	m.say(m.th.dim, fmt.Sprintf("starting a review of #%d…", pr.Number))
	return func() tea.Msg {
		run, err := StartReview(pr, panes, session)
		return reviewMsg{key: key, run: run, err: err}
	}
}

func (m *model) reviewKey(msg tea.KeyMsg) tea.Cmd {
	r := m.review
	rs := m.reviews[r.key]
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q":
		m.review = nil
	case "j", "down":
		r.cur = min(r.cur+1, len(r.picked)-1)
	case "k", "up":
		r.cur = max(r.cur-1, 0)
	case " ", "x":
		if r.cur < len(r.picked) {
			r.picked[r.cur] = !r.picked[r.cur]
		}
	case "a":
		all := !slices.Contains(r.picked, false)
		for i := range r.picked {
			r.picked[i] = !all
		}
	case "n":
		if pr := m.findPR(r.key); pr != nil {
			m.review = nil
			return m.startReview(*pr, true)
		}
	case "enter":
		if rs.run.Hunk != "" && r.cur < len(rs.findings) {
			return showInHunk(rs.run, rs.findings[r.cur])
		}
	case "p":
		var picked []Finding
		for i, ok := range r.picked {
			if ok {
				picked = append(picked, rs.findings[i])
			}
		}
		if len(picked) == 0 {
			return nil
		}
		run := rs.run
		m.ask = &asking{
			title: fmt.Sprintf("Post the review of #%d", run.Number),
			text:  fmt.Sprintf("Post %s on #%d in %s to GitHub, as %s?", plural(len(picked), "comment", "comments"), run.Number, run.Repo, m.login()),
			ready: true,
			run:   func() error { return PostReview(run, picked) },
			done:  fmt.Sprintf("posted the review of #%d", run.Number),
		}
	}
	return nil
}

// checkout focuses the pane that is on the pull request's branch, or opens
// the person's shell in a new pane, in a worktree of the branch.
func (m *model) checkout(pr PR, owner *Pane) tea.Cmd {
	if owner != nil {
		o := *owner
		return func() tea.Msg {
			return doneMsg{text: fmt.Sprintf("#%d is open in %s", pr.Number, o.Folder()), err: rex.Focus(o.SessionID, o.Block)}
		}
	}
	panes, session := m.panes, m.session
	m.say(m.th.dim, fmt.Sprintf("checking out #%d…", pr.Number))
	return func() tea.Msg {
		dir, anchor, err := Worktree(pr, panes, session)
		if err != nil {
			return doneMsg{err: err}
		}
		if _, err := rex.SplitShell(anchor.SessionID, anchor.Block, fmt.Sprintf("#%d", pr.Number), dir, nil, true); err != nil {
			return doneMsg{err: err}
		}
		return doneMsg{text: fmt.Sprintf("#%d is checked out in %s", pr.Number, dir)}
	}
}

// startMerge reads how the pull request can merge, and asks first.
func (m *model) startMerge(pr PR) tea.Cmd {
	title := fmt.Sprintf("Merge #%d", pr.Number)
	m.ask = &asking{title: title, text: fmt.Sprintf("Reading how #%d can merge…", pr.Number)}
	return func() tea.Msg {
		st, err := ReadMergeState(pr)
		if err != nil {
			return askReadyMsg{title: title, err: err}
		}
		plan, err := PlanMerge(pr, st)
		return askReadyMsg{title: title, text: plan.Ask, warn: plan.Warn, done: plan.Done, run: plan.Run, err: err}
	}
}

func (m *model) askKey(msg tea.KeyMsg) tea.Cmd {
	a := m.ask
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "n", "q":
		if !a.busy {
			m.ask = nil
		}
	case "y":
		if !a.ready || a.err != nil || a.busy || a.run == nil {
			return nil
		}
		a.busy = true
		title, run, done := a.title, a.run, a.done
		return func() tea.Msg { return askDoneMsg{title: title, done: done, err: run()} }
	}
	return nil
}

// startSend opens the send screen, and reads what to send and where.
func (m *model) startSend(it item) tea.Cmd {
	key, login := it.key(), m.login()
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
	if dir == "" && hunkPath() == "" {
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
		cmd := []string{exe, "github", "diff", pr.Repo, fmt.Sprint(pr.Number)}
		if dir != "" {
			cmd = []string{exe, "github", "diff", "--dir", dir, "--remote", remote, pr.Repo, fmt.Sprint(pr.Number)}
		}
		_, err = rex.Float(place, [4]float64{0.04, 0.04, 0.92, 0.92}, fmt.Sprintf("#%d", pr.Number), cmd, true)
		return doneMsg{err: err}
	}
}

// spans places labels on a line as the view draws them: after a space, with
// sep between them. It returns where each one starts and ends.
func spans(labels []string, sep int) [][2]int {
	out := make([][2]int, len(labels))
	x := 1
	for i, l := range labels {
		w := runewidth.StringWidth(l)
		out[i] = [2]int{x, x + w}
		x += w + sep
	}
	return out
}

func (m *model) mouse(msg tea.MouseMsg) tea.Cmd {
	if msg.Action != tea.MouseActionPress {
		return nil
	}
	if m.ask != nil || m.review != nil || m.cleanup != nil {
		return nil
	}
	if s := m.send; s != nil {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			s.scroll = max(0, s.scroll-3)
		case tea.MouseButtonWheelDown:
			s.scroll += 3
		}
		return nil
	}
	if v := m.issue; v != nil {
		switch msg.Button {
		case tea.MouseButtonWheelUp:
			v.scroll = max(0, v.scroll-3)
		case tea.MouseButtonWheelDown:
			v.scroll += 3
		}
		return nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		m.move(-1)
	case tea.MouseButtonWheelDown:
		m.move(1)
	case tea.MouseButtonLeft:
		switch {
		case msg.Y == 1:
			for i, sp := range spans(m.tabLabels(), tabGap) {
				if msg.X >= sp[0] && msg.X < sp[1] {
					return m.setTab(m.tabs()[i])
				}
			}
		case msg.Y == 2 && !m.typing && m.search == "":
			for i, sp := range spans(m.filterLabels(), runewidth.StringWidth(filterSep)) {
				if msg.X >= sp[0] && msg.X < sp[1] {
					m.setFilter(i)
				}
			}
		case msg.Y >= head:
			if i := m.top + (msg.Y-head)/2; i < len(m.items) && (msg.Y-head)/2 < m.listH() {
				m.cur, m.moved = i, true
				m.reveal()
			}
		}
	}
	return nil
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
