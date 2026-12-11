// Package monitor shows what each agent in Rex uses of the machine: CPU,
// memory, power, network, disk and listening ports, for the agent and every
// process it starts. It can end those processes.
package monitor

import (
	"fmt"
	"math"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/tornikegomareli/rex-stack/internal/tree"
)

type Options struct {
	Pane string // the pane the monitor opened from; its agent starts open
	Self string // the monitor's own pane
	PRs  bool   // log what happens to the person's pull requests
}

const (
	width = 72 // columns the monitor's pane takes

	frame      = time.Second / 20
	rowEase    = 90 * time.Millisecond // rows and the cursor glide to their lines
	pointEvery = 250 * time.Millisecond
	points     = 300         // history: 75 seconds
	intro      = time.Second // on launch, the numbers count up from zero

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

// history is a row's readings, four a second, for each metric.
type history [nMetrics][]float64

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
	hist    map[string]*history // keyed by series; "t" is all agents together
	agentV  map[string]*metrics // each agent's numbers, as shown
	rank    map[string]int      // each agent's place in the list, which picks its color
	hostV   float64             // the machine's cpu, as shown
	memV    [4]float64          // app, wired, compressed, cached, as shown
	pointAt time.Time

	events []event
	watch  watch

	cursor, top   int
	topY, selY    float64
	w, h          int
	lay           layout
	introAt       time.Time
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
		shown: map[string]*shown{}, hist: map[string]*history{}, agentV: map[string]*metrics{}, rank: map[string]int{},
		dying: map[ident]*dying{}, paths: map[ident]string{}, started: time.Now(), last: time.Now()}
}

func Run(o Options) error {
	pal := loadPalette() // asks the terminal, so it comes before raw mode
	t, err := openTerm()
	if err != nil {
		return err
	}
	defer t.close()
	m := newModel(pal, o)
	m.resize(t.size())

	input := make(chan any, 64)
	go t.read(input)
	samples := make(chan *snapshot, 1)
	go func() {
		s := newSampler()
		tick := time.NewTicker(every)
		for {
			samples <- s.sample()
			<-tick.C
		}
	}()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	go tree.HoldWidth(o.Self, width)
	prChanges := make(chan []prChange, 1)
	if o.PRs {
		go watchPRs(prChanges)
	}

	tick := time.NewTicker(frame)
	defer tick.Stop()
	for {
		select {
		case s := <-samples:
			m.take(s)
			continue // the next frame shows it
		case cs := <-prChanges:
			for _, c := range cs {
				m.logPR(c)
			}
			continue
		case e, ok := <-input:
			if !ok || m.input(e) {
				return nil
			}
		case <-winch:
			m.resize(t.size())
		case <-stop:
			return nil
		case now := <-tick.C:
			m.step(now.Sub(m.last))
			m.last = now
		}
		t.draw(m.draw())
	}
}

func (m *model) resize(w, h int) {
	m.w, m.h = w, h
	m.lay = plan(w, h)
	m.show()
}

// input handles a key or a click, and says whether to quit.
func (m *model) input(e any) bool {
	switch e := e.(type) {
	case key:
		return m.key(e)
	case click:
		m.mouse(e)
	}
	return false
}

// take uses a new reading: it records history, finds ended processes, and
// rebuilds the rows.
func (m *model) take(s *snapshot) {
	if m.snap == nil {
		m.introAt = time.Now()
	}
	m.prune(s)
	m.notice(s)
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
	seen := map[string]bool{}
	add := func(key string, v metrics) {
		seen[key] = true
		h := m.hist[key]
		if h == nil {
			h = &history{}
			m.hist[key] = h
		}
		for i := range v {
			h[i] = push(h[i], v[i])
		}
	}
	var total metrics
	for _, a := range s.agents {
		v := agentMetrics(a)
		for i := range v {
			total[i] += v[i]
		}
		add("a"+a.key, v)
		walk(a.root, func(p *proc) { add("p"+procKey(p), procMetrics(p)) })
	}
	add("t", total)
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
			m.log("✓", m.p.green, d.name, "ended · freed "+size(float64(d.mem)))
		case d.sig == syscall.SIGTERM && !d.warned && time.Since(d.since) > termWait:
			d.warned = true
			m.say("!", d.name+" is still running · X forces it", m.p.yellow)
			m.log("▲", m.p.yellow, d.name, "still runs after TERM")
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
		born := now
		if now.Sub(m.introAt) < intro {
			born = now.Add(time.Duration(i) * 25 * time.Millisecond) // rows arrive one after another
		}
		m.shown[k] = &shown{y: y, v: r.target(), born: born}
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

// counting says how far the launch count-up is, eased, and whether it still
// runs. While it runs, numbers are their readings times this share.
func (m *model) counting() (float64, bool) {
	t := float64(time.Since(m.introAt)) / float64(intro)
	if m.introAt.IsZero() || t >= 1 {
		return 1, false
	}
	return 1 - math.Pow(1-t, 3), true
}

// follow moves a shown number toward its reading, or counts it up on launch.
func (m *model) follow(v *float64, target float64, dt, tau time.Duration, near float64) {
	if e, ok := m.counting(); ok {
		*v = target * e
		return
	}
	ease(v, target, dt, tau, near)
}

// step moves rows, numbers and the cursor one frame on.
func (m *model) step(dt time.Duration) {
	for i, r := range m.rows {
		s := m.shown[m.rowKey(r)]
		if s == nil {
			continue
		}
		ease(&s.y, float64(i), dt, rowEase, 0.01)
		t := r.target()
		for k := range t {
			m.follow(&s.v[k], t[k], dt, eases[k], near(t[k], k))
		}
	}
	ease(&m.topY, float64(m.top), dt, rowEase, 0.01)
	ease(&m.selY, float64(m.cursor), dt, rowEase, 0.01)
	if s := m.snap; s != nil {
		m.follow(&m.hostV, s.cpu, dt, 150*time.Millisecond, 0.0005)
		mem := [4]uint64{s.mem.app, s.mem.wired, s.mem.compressed, s.mem.cached}
		for i := range mem {
			m.follow(&m.memV[i], float64(mem[i]), dt, 250*time.Millisecond, 1<<20)
		}
		for _, a := range s.agents {
			v := m.agentV[a.key]
			if v == nil {
				v = &metrics{}
				m.agentV[a.key] = v
			}
			t := agentMetrics(a)
			for k := range t {
				m.follow(&v[k], t[k], dt, eases[k], near(t[k], k))
			}
		}
	}
	for len(m.toasts) > 0 && time.Since(m.toasts[0].born) > 4*time.Second {
		m.toasts = m.toasts[1:]
	}
}

// key handles a key press, and says whether to quit.
func (m *model) key(k key) bool {
	if m.ask != nil {
		switch k {
		case "y", "enter":
			m.kill(m.ask.targets, m.ask.sig)
			m.ask = nil
		case "n", "esc", "q":
			m.ask = nil
		}
		return false
	}
	if m.help {
		m.help = false
		return false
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
			if utf8.RuneCountInString(string(k)) == 1 {
				m.filter += string(k)
			}
		}
		m.rebuild(false)
		return false
	}
	half := max(1, m.listHeight()/2)
	switch k {
	case "q", "ctrl+c":
		return true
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
	case "tab", "shift+tab", "1", "2":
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
		m.sortOn((m.sortBy[m.view] + 1) % nMetrics)
	case "/":
		m.filtering = true
	case "x":
		m.askKill(syscall.SIGTERM)
	case "X":
		m.askKill(syscall.SIGKILL)
	case "?":
		m.help = true
	}
	return false
}

func (m *model) sortOn(metric int) {
	m.sortBy[m.view] = metric
	m.rebuild(true)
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

// mouse handles a click: the title switches views, a number on top sorts by
// it, and a row is selected, then opened.
func (m *model) mouse(e click) {
	switch {
	case m.ask != nil || m.help:
	case e.button == 65:
		m.moveTo(m.cursor + 3)
	case e.button == 64:
		m.moveTo(m.cursor - 3)
	case e.button == 0:
		if e.y == m.lay.header.y && e.x < 24 {
			m.switchTo((m.view + 1) % 2)
			return
		}
		if k := m.lay.kpi; e.y >= k.y && e.y < k.y+k.h {
			if i := e.x * m.kpiCount() / max(1, m.w); i < m.kpiCount() {
				m.sortOn(i)
			}
			return
		}
		i := m.rowAt(e.y - m.listTop())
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
	what, count := "", fmt.Sprintf(" to %d %s", sent, plural(sent, "process", "processes"))
	if len(targets) == 1 {
		what = targets[0].name
		if sent == 1 {
			count = ""
		}
	}
	switch {
	case refused > 0 && sent == 0:
		m.say("✕", "macOS refused the signal", m.p.red)
		m.log("✕", m.p.red, what, "macOS refused "+name)
	case refused > 0:
		m.say("!", fmt.Sprintf("sent %s to %d · %d refused", name, sent, refused), m.p.yellow)
		m.log("▲", m.p.yellow, what, fmt.Sprintf("%s to %d · %d refused", name, sent, refused))
	case sent > 0:
		m.say("→", fmt.Sprintf("sent %s to %d %s", name, sent, plural(sent, "process", "processes")), m.p.accent)
		m.log("→", m.p.accent, what, "sent "+name+count)
	default:
		m.say("✓", "it had ended already", m.p.green)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
