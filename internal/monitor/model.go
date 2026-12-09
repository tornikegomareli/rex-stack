// Package monitor shows what each agent in Rex uses of the machine: CPU,
// memory, disk, network and listening ports, for the agent and every process
// it starts.
package monitor

import (
	"math"
	"sort"
	"strconv"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
	"github.com/tornikegomareli/rex-stack/internal/tree"
)

type Options struct {
	Pane string // the pane the monitor opened from; its agent starts open
	Self string // the monitor's own pane
}

const (
	width = 64 // columns the monitor's pane takes

	// Shown numbers and rows move toward their new values, so they change
	// smoothly between readings. Each closes 63% of the gap in this time.
	rowEase = 90 * time.Millisecond
	frame   = time.Second / 20

	// An agent passes the one above it only when it is this much ahead, so
	// rows don't trade places at every sample.
	passBy = 1.25
)

type (
	sampleMsg *snapshot
	frameMsg  time.Time
)

// row is an agent, or with p set, one of its processes.
type row struct {
	a      *agent
	p      *proc
	prefix string
}

func (r row) id() string {
	if r.p == nil {
		return r.a.key
	}
	return r.a.key + "/" + strconv.Itoa(r.p.pid)
}

// metrics are the numbers a row shows: cpu, memory, network and disk.
type metrics [4]float64

func (r row) target() metrics {
	if r.p == nil {
		a := r.a
		return metrics{a.cpu, float64(a.mem), a.in + a.out, a.read + a.write}
	}
	p := r.p
	return metrics{p.cpu, float64(p.mem), p.in + p.out, p.read + p.write}
}

// valueEase is the easing time of each number. Readings come 10 times a
// second, but network rates only once a second, so they glide for longer.
var valueEase = metrics{150, 150, 600, 150}

// shown is where a row is drawn and the numbers it shows now.
type shown struct {
	y float64
	v metrics
}

var sorts = []string{"cpu", "memory", "network", "disk"}

type model struct {
	th           diffview.Theme
	o            Options
	snap         *snapshot
	open         map[string]bool
	order        []string // agents, top first
	rows         []row
	shown        map[string]*shown
	host         [2]float64 // machine cpu share and memory used, as shown
	cursor, top  int
	topY         float64 // the first line drawn, moving toward top
	w, h         int
	selKey       string
	selPid       int
	sortBy       int
	help, picked bool
	ticking      bool
	last         time.Time
}

func Run(o Options) error {
	m := &model{th: diffview.LoadTheme(), o: o, open: map[string]bool{}, shown: map[string]*shown{}}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseCellMotion())
	s := newSampler()
	go func() {
		tick := time.NewTicker(every)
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
		if m.snap == nil {
			m.host = [2]float64{msg.cpu, float64(msg.memUsed)}
		}
		m.snap = msg
		if !m.picked {
			for _, a := range m.snap.agents {
				if a.key == m.o.Pane {
					m.open[a.key], m.selKey, m.picked = true, a.key, true
				}
			}
		}
		m.reorder(false)
		m.flatten()
		m.restore()
	case frameMsg:
		now := time.Time(msg)
		dt := now.Sub(m.last)
		m.last = now
		if m.step(dt) {
			return m, m.frame()
		}
		m.ticking = false
		return m, nil
	case tea.MouseMsg:
		m.mouse(msg)
	case tea.KeyMsg:
		if cmd := m.key(msg); cmd != nil {
			return m, cmd
		}
	}
	return m, m.animate()
}

// animate starts drawing frames, if they are not running.
func (m *model) animate() tea.Cmd {
	if m.ticking || m.snap == nil {
		return nil
	}
	m.ticking = true
	m.last = time.Now()
	return m.frame()
}

func (m *model) frame() tea.Cmd {
	return tea.Tick(frame, func(t time.Time) tea.Msg { return frameMsg(t) })
}

// ease moves v toward target over dt, and says whether it still moves. It
// stops once v is within near of target.
func ease(v *float64, target float64, dt, tau time.Duration, near float64) bool {
	*v += (target - *v) * (1 - math.Exp(-dt.Seconds()/tau.Seconds()))
	if math.Abs(target-*v) <= near {
		*v = target
		return false
	}
	return true
}

// near is how close a shown number must come to stop moving: well below what
// the view can show.
func near(target float64, i int) float64 {
	if i == 0 {
		return 0.02 // cpu, shown to 0.1%
	}
	return max(0.5, math.Abs(target)*0.001)
}

// step moves every row and number one frame on, and says whether any still
// moves.
func (m *model) step(dt time.Duration) bool {
	moving := false
	for i, r := range m.rows {
		s := m.shown[r.id()]
		if s == nil {
			continue
		}
		moving = ease(&s.y, float64(i), dt, rowEase, 0.01) || moving
		t := r.target()
		for k := range t {
			moving = ease(&s.v[k], t[k], dt, time.Duration(valueEase[k])*time.Millisecond, near(t[k], k)) || moving
		}
	}
	moving = ease(&m.topY, float64(m.top), dt, rowEase, 0.01) || moving
	if m.snap != nil {
		moving = ease(&m.host[0], m.snap.cpu, dt, 150*time.Millisecond, 0.001) || moving
		moving = ease(&m.host[1], float64(m.snap.memUsed), dt, 150*time.Millisecond, 1<<20) || moving
	}
	return moving
}

// place gives each new row its start: a process unfolds from its agent's row,
// and other rows start where they belong. Rows that are gone are forgotten.
func (m *model) place() {
	seen := map[string]bool{}
	for i, r := range m.rows {
		id := r.id()
		seen[id] = true
		if m.shown[id] != nil {
			continue
		}
		y := float64(i)
		if parent := m.shown[r.a.key]; r.p != nil && parent != nil {
			y = parent.y
		}
		m.shown[id] = &shown{y: y, v: r.target()}
	}
	for id := range m.shown {
		if !seen[id] {
			delete(m.shown, id)
		}
	}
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
		m.reorder(true)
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
		i := m.rowAt(msg.Y - headerLines)
		if i < 0 {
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

// line is the list line a row is drawn on now.
func (m *model) line(r row) (int, bool) {
	s := m.shown[r.id()]
	if s == nil {
		return 0, false
	}
	return int(math.Round(s.y - m.topY)), true
}

// rowAt finds the row drawn on line y of the list.
func (m *model) rowAt(y int) int {
	if y < 0 || y >= m.listHeight() {
		return -1
	}
	for i, r := range m.rows {
		if l, ok := m.line(r); ok && l == y {
			return i
		}
	}
	return -1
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

// metric is the shown value that agents sort by.
func (m *model) metric(a *agent) float64 {
	if s := m.shown[a.key]; s != nil {
		return s.v[m.sortBy]
	}
	return row{a: a}.target()[m.sortBy]
}

// margin is how far ahead an agent must also be to pass another: 2.5% of a
// core, 16 MB, or 1 KB a second. Idle agents then keep their places.
func (m *model) margin() float64 {
	return []float64{2.5, 16 << 20, 1 << 10, 1 << 10}[m.sortBy]
}

// reorder sorts the agents. Unless full is set, it starts from the order on
// screen and moves an agent up only past one it is clearly ahead of.
func (m *model) reorder(full bool) {
	if m.snap == nil {
		return
	}
	byKey := map[string]*agent{}
	for _, a := range m.snap.agents {
		byKey[a.key] = a
	}
	var order []*agent
	if !full {
		for _, k := range m.order {
			if a := byKey[k]; a != nil {
				order = append(order, a)
				delete(byKey, k)
			}
		}
	}
	var added []*agent
	for _, a := range m.snap.agents {
		if byKey[a.key] != nil {
			added = append(added, a)
		}
	}
	sort.SliceStable(added, func(i, j int) bool { return m.metric(added[i]) > m.metric(added[j]) })
	order = append(order, added...)
	if !full {
		for range order {
			swapped := false
			for i := 0; i+1 < len(order); i++ {
				if m.metric(order[i+1]) > m.metric(order[i])*passBy+m.margin() {
					order[i], order[i+1] = order[i+1], order[i]
					swapped = true
				}
			}
			if !swapped {
				break
			}
		}
	}
	m.order = m.order[:0]
	for _, a := range order {
		m.order = append(m.order, a.key)
	}
	m.snap.agents = order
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
	m.place()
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

// restore keeps the cursor on the same agent or process after the rows change.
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
