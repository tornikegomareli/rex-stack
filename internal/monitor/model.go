// Package monitor shows what each agent in Rex uses of the machine: CPU,
// memory, disk, network and listening ports, for the agent and every process
// it starts.
package monitor

import (
	"sort"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
	"github.com/tornikegomareli/rex-stack/internal/tree"
)

type Options struct {
	Pane string // the pane the monitor opened from; its agent starts open
	Self string // the monitor's own pane
}

const width = 64 // columns the monitor's pane takes

type sampleMsg *snapshot

// row is an agent, or with p set, one of its processes.
type row struct {
	a      *agent
	p      *proc
	prefix string
}

var sorts = []string{"cpu", "memory", "network", "disk"}

type model struct {
	th           diffview.Theme
	o            Options
	snap         *snapshot
	open         map[string]bool
	rows         []row
	cursor, top  int
	w, h         int
	selKey       string
	selPid       int
	sortBy       int
	help, picked bool
}

func Run(o Options) error {
	m := &model{th: diffview.LoadTheme(), o: o, open: map[string]bool{}}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	s := newSampler()
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			p.Send(sampleMsg(s.sample()))
			<-tick.C
		}
	}()
	go tree.HoldWidth(o.Self, width)
	_, err := p.Run()
	return err
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.show()
	case sampleMsg:
		m.snap = msg
		m.sortAgents()
		if !m.picked {
			for _, a := range m.snap.agents {
				if a.key == m.o.Pane {
					m.open[a.key], m.selKey, m.picked = true, a.key, true
				}
			}
		}
		m.flatten()
		m.restore()
	case tea.MouseMsg:
		m.mouse(msg)
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	if m.help {
		m.help = false
		return nil
	}
	half := max(1, m.listHeight()/2)
	switch msg.String() {
	case "q", "ctrl+c":
		return tea.Quit
	case "j", "down", "ctrl+n":
		m.moveTo(m.cursor + 1)
	case "k", "up", "ctrl+p":
		m.moveTo(m.cursor - 1)
	case "ctrl+d", "pgdown":
		m.moveTo(m.cursor + half)
	case "ctrl+u", "pgup":
		m.moveTo(m.cursor - half)
	case "g", "home":
		m.moveTo(0)
	case "G", "end":
		m.moveTo(len(m.rows) - 1)
	case "l", "right":
		m.setOpen(true)
	case "h", "left":
		m.setOpen(false)
	case "enter", " ":
		if r, ok := m.current(); ok && r.p == nil {
			m.open[r.a.key] = !m.open[r.a.key]
			m.reopen(r.a.key)
		}
	case "s":
		m.sortBy = (m.sortBy + 1) % len(sorts)
		m.sortAgents()
		m.flatten()
		m.restore()
	case "?":
		m.help = true
	}
	return nil
}

func (m *model) mouse(msg tea.MouseMsg) {
	switch {
	case msg.Button == tea.MouseButtonWheelDown:
		m.moveTo(m.cursor + 3)
	case msg.Button == tea.MouseButtonWheelUp:
		m.moveTo(m.cursor - 3)
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft:
		i := m.top + msg.Y - headerLines
		if msg.Y < headerLines || i >= len(m.rows) || i >= m.top+m.listHeight() {
			return
		}
		if i == m.cursor && m.rows[i].p == nil {
			m.open[m.rows[i].a.key] = !m.open[m.rows[i].a.key]
			m.reopen(m.rows[i].a.key)
			return
		}
		m.moveTo(i)
	}
}

func (m *model) current() (row, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return row{}, false
	}
	return m.rows[m.cursor], true
}

// setOpen shows or hides the processes of the agent under the cursor. h on a
// process goes back to its agent.
func (m *model) setOpen(open bool) {
	r, ok := m.current()
	if !ok || (open && r.p != nil) {
		return
	}
	m.open[r.a.key] = open
	m.reopen(r.a.key)
}

// reopen rebuilds the rows and puts the cursor on the agent's row.
func (m *model) reopen(key string) {
	m.selKey, m.selPid = key, 0
	m.flatten()
	m.restore()
}

func (m *model) metric(a *agent) float64 {
	switch m.sortBy {
	case 1:
		return float64(a.mem)
	case 2:
		return a.in + a.out
	case 3:
		return a.read + a.write
	}
	return a.cpu
}

func (m *model) sortAgents() {
	if m.snap == nil {
		return
	}
	sort.SliceStable(m.snap.agents, func(i, j int) bool {
		a, b := m.snap.agents[i], m.snap.agents[j]
		if x, y := m.metric(a), m.metric(b); x != y {
			return x > y
		}
		return a.key < b.key
	})
}

func (m *model) flatten() {
	m.rows = m.rows[:0]
	if m.snap == nil {
		return
	}
	for _, a := range m.snap.agents {
		m.rows = append(m.rows, row{a: a})
		if m.open[a.key] {
			m.walk(a, a.root, "", false, true)
		}
	}
}

func (m *model) walk(a *agent, p *proc, indent string, last, root bool) {
	prefix, next := "", indent
	if !root {
		prefix = indent + "├ "
		next = indent + "│ "
		if last {
			prefix, next = indent+"└ ", indent+"  "
		}
	}
	m.rows = append(m.rows, row{a: a, p: p, prefix: prefix})
	for i, k := range p.kids {
		m.walk(a, k, next, i == len(p.kids)-1, false)
	}
}

// restore keeps the cursor on the same agent or process after a new sample.
func (m *model) restore() {
	agentRow := -1
	for i, r := range m.rows {
		if r.a.key != m.selKey {
			continue
		}
		if r.p == nil && agentRow < 0 {
			agentRow = i
		}
		if (r.p == nil && m.selPid == 0) || (r.p != nil && r.p.pid == m.selPid) {
			m.cursor = i
			m.show()
			return
		}
	}
	if agentRow >= 0 {
		m.cursor = agentRow
	}
	m.moveTo(m.cursor)
}

func (m *model) moveTo(i int) {
	m.cursor = max(0, min(i, len(m.rows)-1))
	if r, ok := m.current(); ok {
		m.selKey, m.selPid = r.a.key, 0
		if r.p != nil {
			m.selPid = r.p.pid
		}
	}
	m.show()
}

// show scrolls so that the cursor is on screen.
func (m *model) show() {
	h := m.listHeight()
	if m.cursor < m.top {
		m.top = m.cursor
	}
	if m.cursor >= m.top+h {
		m.top = m.cursor - h + 1
	}
	m.top = max(0, min(m.top, len(m.rows)-h))
}
