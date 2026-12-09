// Package monitor shows what each agent in Rex uses of the machine: CPU,
// memory, power, network, disk and listening ports, for the agent and every
// process it starts. It can end those processes.
package monitor

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/tornikegomareli/rex-stack/internal/tree"
)

type Options struct {
	Pane string // the pane the monitor opened from; its agent starts open
	Self string // the monitor's own pane
}

const (
	width = 72 // columns the monitor's pane takes

	frame      = time.Second / 20
	rowEase    = 90 * time.Millisecond // rows and the cursor glide to their lines
	pointEvery = 250 * time.Millisecond
	points     = 240 // graph history: a minute

	// An item passes the one above it only when it is this much ahead, so rows
	// don't trade places at every reading.
	passBy = 1.25

	termWait = 3 * time.Second // how long a process may take to end after TERM
)

type view int

const (
	agentsView view = iota
	procsView
)

var viewNames = []string{"Agents", "Processes"}

// The numbers a row shows, in this order.
const (
	mCPU = iota
	mMem
	mWatts
	mNet
	mDisk
	nMetrics
)

var metricNames = []string{"cpu", "memory", "power", "network", "disk"}

// margins are how far ahead an item must also be to pass another.
var margins = [nMetrics]float64{2.5, 16 << 20, 0.3, 1 << 10, 1 << 10}

// eases are how fast each shown number follows its readings. Network rates
// come once a second, so they glide for longer.
var eases = [nMetrics]time.Duration{150 * time.Millisecond, 150 * time.Millisecond, 250 * time.Millisecond, 600 * time.Millisecond, 150 * time.Millisecond}

type metrics [nMetrics]float64

func agentMetrics(a *agent) metrics {
	return metrics{a.cpu, float64(a.mem), a.watts, a.in + a.out, a.read + a.write}
}

func procMetrics(p *proc) metrics {
	return metrics{p.cpu, float64(p.mem), p.watts, p.in + p.out, p.read + p.write}
}

// row is an agent, or with p set, a process.
type row struct {
	a      *agent
	p      *proc
	prefix string // tree lines, in the agents view
}

func (r row) target() metrics {
	if r.p == nil {
		return agentMetrics(r.a)
	}
	return procMetrics(r.p)
}

// series names the history of an agent or a process.
func (r row) series() string {
	if r.p == nil {
		return "a" + r.a.key
	}
	return "p" + procKey(r.p)
}

func procKey(p *proc) string { return strconv.Itoa(p.pid) + ":" + strconv.FormatInt(p.start, 10) }

// shown is where a row is drawn, the numbers it shows now, and when it came.
type shown struct {
	y    float64
	v    metrics
	born time.Time
}

type history struct{ cpu, mem, watts []float64 }

// confirm is a question before a kill.
type confirm struct {
	title, name, about, warn string
	targets                  []*proc // each is ended with everything under it
	sig                      syscall.Signal
	count                    int
	sum                      metrics
	born                     time.Time
}

// dying is a process sent a signal that has not ended yet.
type dying struct {
	name   string
	mem    uint64
	since  time.Time
	sig    syscall.Signal
	warned bool
}

type toast struct {
	icon, text string
	color      rgb
	born       time.Time
}

type model struct {
	p    palette
	o    Options
	snap *snapshot
	view view

	open    map[string]bool   // agents whose processes show
	orders  map[view][]string // the order on screen, for each view
	rows    []row
	shown   map[string]*shown   // keyed by view and row
	hist    map[string]*history // keyed by series
	host    []float64           // the machine's cpu history
	hostV   float64             // the machine's cpu, as shown
	coreV   []float64
	memV    [4]float64 // app, wired, compressed, cached, as shown
	pointAt time.Time

	cursor, top   int
	topY, selY    float64
	tabX          float64
	w, h          int
	selKey        string
	sortBy        [2]int
	filter        string
	filtering     bool
	help          bool
	ask           *confirm
	dying         map[ident]*dying
	toasts        []toast
	paths         map[ident]string
	last, started time.Time
	picked        bool
	cv            *canvas
}

func newModel(p palette, o Options) *model {
	return &model{p: p, o: o, open: map[string]bool{}, orders: map[view][]string{},
		shown: map[string]*shown{}, hist: map[string]*history{}, dying: map[ident]*dying{}, paths: map[ident]string{},
		started: time.Now(), last: time.Now()}
}

func Run(o Options) error {
	m := newModel(loadPalette(o.Self), o)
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

type (
	sampleMsg *snapshot
	frameMsg  time.Time
)

func (m *model) Init() tea.Cmd { return m.frame() }

func (m *model) frame() tea.Cmd {
	return tea.Tick(frame, func(t time.Time) tea.Msg { return frameMsg(t) })
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.show()
	case sampleMsg:
		m.take(msg)
	case frameMsg:
		now := time.Time(msg)
		m.step(now.Sub(m.last))
		m.last = now
		return m, m.frame()
	case tea.MouseMsg:
		m.mouse(msg)
	case tea.KeyMsg:
		return m, m.key(msg)
	}
	return m, nil
}

// take uses a new reading: it records history, finds ended processes, and
// rebuilds the rows.
func (m *model) take(s *snapshot) {
	if m.snap == nil {
		m.hostV = s.cpu
		m.memV = [4]float64{float64(s.mem.app), float64(s.mem.wired), float64(s.mem.compressed), float64(s.mem.cached)}
	}
	m.snap = s
	if !m.picked {
		for _, a := range s.agents {
			if a.key == m.o.Pane {
				m.open[a.key], m.selKey, m.picked = true, "a"+a.key, true
			}
		}
	}
	m.record(s)
	m.reap(s)
	m.rebuild(false)
}

func push(h []float64, v float64) []float64 {
	h = append(h, v)
	if len(h) > points {
		h = h[len(h)-points:]
	}
	return h
}

// record adds a point to each history four times a second.
func (m *model) record(s *snapshot) {
	if s.at.Sub(m.pointAt) < pointEvery {
		return
	}
	m.pointAt = s.at
	m.host = push(m.host, s.cpu)
	seen := map[string]bool{}
	add := func(key string, v metrics) {
		seen[key] = true
		h := m.hist[key]
		if h == nil {
			h = &history{}
			m.hist[key] = h
		}
		h.cpu, h.mem, h.watts = push(h.cpu, v[mCPU]), push(h.mem, v[mMem]), push(h.watts, v[mWatts])
	}
	for _, a := range s.agents {
		add("a"+a.key, agentMetrics(a))
		walk(a.root, func(p *proc) { add("p"+procKey(p), procMetrics(p)) })
	}
	for k := range m.hist {
		if !seen[k] {
			delete(m.hist, k)
		}
	}
}

func walk(p *proc, f func(*proc)) {
	f(p)
	for _, k := range p.kids {
		walk(k, f)
	}
}

// reap finds processes that were sent a signal and have ended, or that are
// still running after TERM.
func (m *model) reap(s *snapshot) {
	alive := map[ident]bool{}
	for _, a := range s.agents {
		walk(a.root, func(p *proc) { alive[p.id()] = true })
	}
	for id, d := range m.dying {
		switch {
		case !alive[id]:
			delete(m.dying, id)
			m.say("✓", d.name+" ended · freed "+size(float64(d.mem)), m.p.green)
		case d.sig == syscall.SIGTERM && !d.warned && time.Since(d.since) > termWait:
			d.warned = true
			m.say("!", d.name+" is still running · X forces it", m.p.yellow)
		}
	}
}

func (m *model) say(icon, text string, color rgb) {
	m.toasts = append(m.toasts, toast{icon: icon, text: text, color: color, born: time.Now()})
	if len(m.toasts) > 3 {
		m.toasts = m.toasts[len(m.toasts)-3:]
	}
}

// metric is the shown value an item sorts by.
func (m *model) metric(key string, v metrics) float64 {
	if s := m.shown[key]; s != nil {
		return s.v[m.sortBy[m.view]]
	}
	return v[m.sortBy[m.view]]
}

// settle orders items. Unless full is set, it starts from the order on screen
// and moves an item up only past one it clearly leads.
func (m *model) settle(keys []string, value func(string) float64, full bool) []string {
	present := map[string]bool{}
	for _, k := range keys {
		present[k] = true
	}
	var order []string
	have := map[string]bool{}
	if !full {
		for _, k := range m.orders[m.view] {
			if present[k] && !have[k] {
				order = append(order, k)
				have[k] = true
			}
		}
	}
	var added []string
	for _, k := range keys {
		if !have[k] {
			added = append(added, k)
		}
	}
	sort.SliceStable(added, func(i, j int) bool { return value(added[i]) > value(added[j]) })
	// A new item goes in at its place, above the first item it leads.
	for _, k := range added {
		i := sort.Search(len(order), func(i int) bool { return value(order[i]) < value(k) })
		order = append(order[:i], append([]string{k}, order[i:]...)...)
	}
	if !full {
		margin := margins[m.sortBy[m.view]]
		for range order {
			swapped := false
			for i := 0; i+1 < len(order); i++ {
				if value(order[i+1]) > value(order[i])*passBy+margin {
					order[i], order[i+1] = order[i+1], order[i]
					swapped = true
				}
			}
			if !swapped {
				break
			}
		}
	}
	m.orders[m.view] = order
	return order
}

// matches says whether a row passes the filter.
func (m *model) matches(texts ...string) bool {
	if m.filter == "" {
		return true
	}
	f := strings.ToLower(m.filter)
	for _, t := range texts {
		if strings.Contains(strings.ToLower(t), f) {
			return true
		}
	}
	return false
}

// rebuild orders and lists the rows of the current view, then keeps the
// cursor on the same row.
func (m *model) rebuild(full bool) {
	m.rows = m.rows[:0]
	if m.snap == nil {
		return
	}
	if m.view == agentsView {
		byKey := map[string]*agent{}
		var keys []string
		for _, a := range m.snap.agents {
			if m.matches(a.app, a.folder, a.session) {
				byKey[a.key] = a
				keys = append(keys, a.key)
			}
		}
		order := m.settle(keys, func(k string) float64 { return m.metric(m.rowKey(row{a: byKey[k]}), agentMetrics(byKey[k])) }, full)
		for _, k := range order {
			a := byKey[k]
			m.rows = append(m.rows, row{a: a})
			if m.open[a.key] {
				m.tree(a, a.root, "", false, true)
			}
		}
	} else {
		byKey := map[string]row{}
		var keys []string
		for _, a := range m.snap.agents {
			walk(a.root, func(p *proc) {
				if m.matches(p.name, a.folder, a.app, strconv.Itoa(p.pid)) {
					k := procKey(p)
					byKey[k] = row{a: a, p: p}
					keys = append(keys, k)
				}
			})
		}
		order := m.settle(keys, func(k string) float64 { return m.metric(m.rowKey(byKey[k]), procMetrics(byKey[k].p)) }, full)
		for _, k := range order {
			m.rows = append(m.rows, byKey[k])
		}
	}
	m.place()
	m.restore()
}

func (m *model) tree(a *agent, p *proc, indent string, last, root bool) {
	prefix, next := "", indent
	if !root {
		prefix, next = indent+"├ ", indent+"│ "
		if last {
			prefix, next = indent+"└ ", indent+"  "
		}
	}
	m.rows = append(m.rows, row{a: a, p: p, prefix: prefix})
	for i, k := range p.kids {
		m.tree(a, k, next, i == len(p.kids)-1, false)
	}
}

// rowKey names a row on screen. Rows of the two views have their own names,
// so a view's rows fade in when it opens.
func (m *model) rowKey(r row) string {
	if m.view == procsView {
		return "P" + procKey(r.p)
	}
	if r.p == nil {
		return "a" + r.a.key
	}
	return "a" + r.a.key + "/" + procKey(r.p)
}

// place gives new rows a start: a process unfolds from its agent's line, and
// other rows fade in where they belong. Rows that are gone are forgotten.
func (m *model) place() {
	now := time.Now()
	seen := map[string]bool{}
	for i, r := range m.rows {
		k := m.rowKey(r)
		seen[k] = true
		if m.shown[k] != nil {
			continue
		}
		y := float64(i)
		if parent := m.shown["a"+r.a.key]; m.view == agentsView && r.p != nil && parent != nil {
			y = parent.y
		}
		m.shown[k] = &shown{y: y, v: r.target(), born: now}
	}
	for k := range m.shown {
		if !seen[k] {
			delete(m.shown, k)
		}
	}
}

// ease moves v toward target over dt, and stops once within near.
func ease(v *float64, target float64, dt, tau time.Duration, near float64) {
	*v += (target - *v) * (1 - math.Exp(-dt.Seconds()/tau.Seconds()))
	if math.Abs(target-*v) <= near {
		*v = target
	}
}

func near(target float64, i int) float64 {
	if i == mCPU {
		return 0.02
	}
	return max(0.001, math.Abs(target)*0.001)
}

// step moves rows, numbers, the cursor and the tab marker one frame on.
func (m *model) step(dt time.Duration) {
	for i, r := range m.rows {
		s := m.shown[m.rowKey(r)]
		if s == nil {
			continue
		}
		ease(&s.y, float64(i), dt, rowEase, 0.01)
		t := r.target()
		for k := range t {
			ease(&s.v[k], t[k], dt, eases[k], near(t[k], k))
		}
	}
	ease(&m.topY, float64(m.top), dt, rowEase, 0.01)
	ease(&m.selY, float64(m.cursor), dt, rowEase, 0.01)
	ease(&m.tabX, float64(m.view), dt, 120*time.Millisecond, 0.005)
	if s := m.snap; s != nil {
		ease(&m.hostV, s.cpu, dt, 150*time.Millisecond, 0.0005)
		for i, v := range s.cores {
			if i >= len(m.coreV) {
				m.coreV = append(m.coreV, v)
			}
			ease(&m.coreV[i], v, dt, 150*time.Millisecond, 0.002)
		}
		mem := [4]uint64{s.mem.app, s.mem.wired, s.mem.compressed, s.mem.cached}
		for i := range mem {
			ease(&m.memV[i], float64(mem[i]), dt, 250*time.Millisecond, 1<<20)
		}
	}
	for len(m.toasts) > 0 && time.Since(m.toasts[0].born) > 4*time.Second {
		m.toasts = m.toasts[1:]
	}
}

func (m *model) key(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	if m.ask != nil {
		switch k {
		case "y", "enter":
			m.kill(m.ask.targets, m.ask.sig)
			m.ask = nil
		case "n", "esc", "q":
			m.ask = nil
		}
		return nil
	}
	if m.help {
		m.help = false
		return nil
	}
	if m.filtering {
		switch k {
		case "esc":
			m.filter, m.filtering = "", false
		case "enter":
			m.filtering = false
		case "backspace":
			if r := []rune(m.filter); len(r) > 0 {
				m.filter = string(r[:len(r)-1])
			}
		case "ctrl+u":
			m.filter = ""
		default:
			if msg.Type == tea.KeyRunes || k == " " {
				m.filter += string(msg.Runes)
			}
		}
		m.rebuild(false)
		return nil
	}
	half := max(1, m.listHeight()/2)
	switch k {
	case "q", "ctrl+c":
		return tea.Quit
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.rebuild(false)
		}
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
	case "tab", "1", "2":
		next := (m.view + 1) % 2
		if k == "1" || k == "2" {
			next = view(k[0] - '1')
		}
		m.switchTo(next)
	case "l", "right":
		m.setOpen(true)
	case "h", "left":
		m.setOpen(false)
	case "enter", " ":
		if r, ok := m.current(); ok && r.p == nil {
			m.open[r.a.key] = !m.open[r.a.key]
			m.selKey = m.rowKey(r)
			m.rebuild(false)
		}
	case "s":
		m.sortBy[m.view] = (m.sortBy[m.view] + 1) % nMetrics
		m.rebuild(true)
	case "/":
		m.filtering = true
	case "x":
		m.askKill(syscall.SIGTERM)
	case "X":
		m.askKill(syscall.SIGKILL)
	case "?":
		m.help = true
	}
	return nil
}

func (m *model) switchTo(v view) {
	if v == m.view {
		return
	}
	// The selection carries over where it can: the process, or the agent's
	// own process.
	r, ok := m.current()
	m.view = v
	m.filter, m.filtering = "", false
	if ok {
		switch {
		case v == procsView && r.p != nil:
			m.selKey = "P" + procKey(r.p)
		case v == procsView:
			m.selKey = "P" + procKey(r.a.root)
		case r.p != nil && m.open[r.a.key]:
			m.selKey = "a" + r.a.key + "/" + procKey(r.p)
		default:
			m.selKey = "a" + r.a.key
		}
	}
	m.rebuild(false)
}

func (m *model) mouse(msg tea.MouseMsg) {
	switch {
	case msg.Button == tea.MouseButtonWheelDown:
		m.moveTo(m.cursor + 3)
	case msg.Button == tea.MouseButtonWheelUp:
		m.moveTo(m.cursor - 3)
	case msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft:
		if msg.Y == 0 {
			for v, span := range m.tabSpans() {
				if msg.X >= span[0] && msg.X < span[1] {
					m.switchTo(view(v))
				}
			}
			return
		}
		i := m.rowAt(msg.Y - m.listTop())
		if i < 0 {
			return
		}
		if i == m.cursor && m.rows[i].p == nil {
			m.open[m.rows[i].a.key] = !m.open[m.rows[i].a.key]
			m.rebuild(false)
			return
		}
		m.moveTo(i)
	}
}

// line is the list line a row is drawn on now.
func (m *model) line(r row) (int, bool) {
	s := m.shown[m.rowKey(r)]
	if s == nil {
		return 0, false
	}
	return int(math.Round(s.y - m.topY)), true
}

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

// setOpen shows or hides an agent's processes. h on a process goes back to
// its agent.
func (m *model) setOpen(open bool) {
	r, ok := m.current()
	if !ok || m.view != agentsView || (open && r.p != nil) {
		return
	}
	m.open[r.a.key] = open
	m.selKey = "a" + r.a.key
	m.rebuild(false)
}

// restore keeps the cursor on the same row after the rows change. If that row
// is gone, the cursor stays on the same line.
func (m *model) restore() {
	for i, r := range m.rows {
		if m.rowKey(r) == m.selKey {
			m.cursor = i
			m.show()
			return
		}
	}
	m.moveTo(m.cursor)
}

func (m *model) moveTo(i int) {
	m.cursor = max(0, min(i, len(m.rows)-1))
	if r, ok := m.current(); ok {
		m.selKey = m.rowKey(r)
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

// askKill asks before ending the process under the cursor and every process
// under it. On an agent, it ends everything the agent started and keeps the
// agent. A process already sent TERM is forced at once.
func (m *model) askKill(sig syscall.Signal) {
	r, ok := m.current()
	if !ok {
		return
	}
	c := &confirm{sig: sig, born: time.Now()}
	if r.p == nil {
		c.targets = r.a.root.kids
		if len(c.targets) == 0 {
			m.say("·", r.a.app+" in "+r.a.folder+" has started no processes", m.p.dim)
			return
		}
		c.title = "Stop what " + r.a.app + " started"
		c.name = r.a.app + " · " + r.a.folder
		c.warn = "The agent keeps running."
	} else {
		if m.dying[r.p.id()] != nil && sig == syscall.SIGKILL {
			m.kill([]*proc{r.p}, sig)
			return
		}
		c.targets = []*proc{r.p}
		c.title = "End process"
		c.name = r.p.name + " · pid " + strconv.Itoa(r.p.pid)
		if r.p == r.a.root {
			c.warn = "This ends the " + r.a.app + " session in " + r.a.folder + "."
		}
	}
	if sig == syscall.SIGKILL {
		c.title = "Force: " + strings.ToLower(c.title[:1]) + c.title[1:]
	}
	for _, t := range c.targets {
		walk(t, func(p *proc) {
			c.count++
			v := procMetrics(p)
			for i := range v {
				c.sum[i] += v[i]
			}
		})
	}
	if r.p == nil {
		c.about = fmt.Sprintf("%d %s", c.count, plural(c.count, "process", "processes"))
	} else if c.count > 1 {
		c.about = fmt.Sprintf("and %d under it", c.count-1)
	}
	m.ask = c
}

// kill sends sig to each target and everything under it.
func (m *model) kill(targets []*proc, sig syscall.Signal) {
	sent, refused := 0, 0
	for _, t := range targets {
		s, r := signalTree(t, sig)
		sent, refused = sent+s, refused+r
		if s > 0 {
			var mem uint64
			walk(t, func(p *proc) { mem += p.mem })
			m.dying[t.id()] = &dying{name: t.name, mem: mem, since: time.Now(), sig: sig}
		}
	}
	name := map[syscall.Signal]string{syscall.SIGTERM: "TERM", syscall.SIGKILL: "KILL"}[sig]
	switch {
	case refused > 0 && sent == 0:
		m.say("✕", "macOS refused the signal", m.p.red)
	case refused > 0:
		m.say("!", fmt.Sprintf("sent %s to %d · %d refused", name, sent, refused), m.p.yellow)
	case sent > 0:
		m.say("→", fmt.Sprintf("sent %s to %d %s", name, sent, plural(sent, "process", "processes")), m.p.accent)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
