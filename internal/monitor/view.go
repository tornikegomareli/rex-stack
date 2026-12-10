package monitor

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mattn/go-runewidth"
)

var (
	bars    = []rune(" ▁▂▃▄▅▆▇█") // eighths of a cell, from the bottom
	eighths = []rune(" ▏▎▍▌▋▊▉█") // eighths of a cell, from the left
	dotBits = [2][4]int{{0x01, 0x02, 0x04, 0x40}, {0x08, 0x10, 0x20, 0x80}}
)

// rect is a part of the screen.
type rect struct{ x, y, w, h int }

func (r rect) inset() rect { return rect{r.x + 1, r.y + 1, r.w - 2, r.h - 2} }

// layout is where each part goes. A part with no height is not shown.
type layout struct {
	header, kpi, cpu, mem, list, detail, events rect
	bar                                         int // the height of the two bars
}

// plan lays the parts out from the top: the title, the totals, the CPU and
// memory bars, the list, the selected row, the events and the keys. A short
// pane drops the parts that matter least, and the list takes the rest.
func plan(w, h int) layout {
	l := layout{bar: 1}
	if h >= 46 {
		l.bar = 2
	}
	left := h - 2 - 1 - 1 - 7 // the title and its rule, the keys, a blank line, a list of five rows
	take := func(n int) int {
		if left >= n {
			left -= n
			return n
		}
		return 0
	}
	kpi := take(4)
	detail := take(10)
	cpu := take(3 + l.bar)
	mem := 0
	if cpu > 0 {
		mem = take(3 + l.bar)
	}
	events := take(7)

	l.header = rect{0, 0, w, 2}
	y := 2
	if kpi > 0 {
		l.kpi = rect{0, y + 1, w, 3}
		y += kpi
	}
	if cpu > 0 {
		l.cpu = rect{0, y + 1, w, 2 + l.bar}
		y += cpu
	}
	if mem > 0 {
		l.mem = rect{0, y + 1, w, 2 + l.bar}
		y += mem
	}
	list := h - 1 - detail - events - y - 1
	l.list = rect{0, y + 1, w, list}
	y += 1 + list
	if detail > 0 {
		l.detail = rect{0, y, w, detail}
		y += detail
	}
	if events > 0 {
		l.events = rect{0, y, w, events}
	}
	return l
}

func (m *model) listTop() int    { return m.lay.list.y + 1 }
func (m *model) listHeight() int { return max(1, m.lay.list.h-2) }

// pulse runs from 0 to 1 and back, once a period.
func (m *model) pulse(period time.Duration) float64 {
	t := float64(time.Since(m.started)%period) / float64(period)
	return 0.5 + 0.5*math.Sin(2*math.Pi*t)
}

// appear says how far a part has faded in on launch. Parts come in one after
// another, from the top.
func (m *model) appear(delay time.Duration) float64 {
	t := max(0, min(1, float64(time.Since(m.introAt)-delay)/float64(350*time.Millisecond)))
	return 1 - (1-t)*(1-t)
}

func (m *model) draw() *canvas {
	if m.cv == nil || m.cv.w != m.w || m.cv.h != m.h {
		m.cv = newCanvas(m.w, m.h, m.p.bg)
	}
	c := m.cv
	c.clear()
	if m.w < 30 || m.h < 12 {
		return c
	}
	if m.snap == nil {
		c.text(2, 1, "reading processes…", fg(m.p.dim))
		return c
	}
	clear(m.rank)
	for i, a := range m.agentsInOrder() {
		m.rank[a.key] = i
	}
	l := m.lay
	parts := []struct {
		r     rect
		delay time.Duration
		draw  func(*canvas, rect)
	}{
		{l.header, 0, m.drawHeader},
		{l.kpi, 80, m.drawKPI},
		{l.cpu, 160, m.drawCPU},
		{l.mem, 220, m.drawMem},
		{l.list, 280, m.drawList},
		{l.detail, 360, m.drawDetail},
		{l.events, 440, m.drawEvents},
		{rect{0, m.h - 1, m.w, 1}, 500, m.drawKeys},
	}
	for _, p := range parts {
		if p.r.h > 0 {
			p.draw(c, p.r)
			c.fadeRect(p.r, 1-m.appear(p.delay*time.Millisecond))
		}
	}
	m.drawToasts(c)
	switch {
	case m.ask != nil:
		m.drawConfirm(c)
	case m.help:
		m.drawHelp(c)
	}
	return c
}

// status is the state the title shows at the right, most urgent first.
func (m *model) status() (mark, text string, col rgb, pulse bool) {
	p, s := m.p, m.snap
	working, waiting := 0, 0
	for _, a := range s.agents {
		switch a.state {
		case "working":
			working++
		case "blocked", "waiting":
			waiting++
		}
	}
	switch {
	case s.mem.pressure == 4:
		return "▲", "MEMORY CRITICAL", p.red, true
	case waiting > 0:
		return "▲", fmt.Sprintf("%d WAITING", waiting), p.yellow, true
	case s.mem.pressure == 2:
		return "▲", "MEMORY PRESSURE", p.yellow, false
	case m.watch.cpuHigh:
		return "▲", "CPU HIGH", p.yellow, false
	case working > 0:
		return "●", fmt.Sprintf("%d WORKING", working), p.green, true
	}
	return "●", "IDLE", p.dim, false
}

func (m *model) drawHeader(c *canvas, r rect) {
	p, s := m.p, m.snap
	procs := 0
	for _, a := range s.agents {
		procs += a.procs
	}
	title := "AGENTS"
	sub := fmt.Sprintf("%d %s · %d %s", len(s.agents), plural(len(s.agents), "agent", "agents"), procs, plural(procs, "process", "processes"))
	if m.view == procsView {
		title = "PROCESSES"
		sub = fmt.Sprintf("%d under %d %s", procs, len(s.agents), plural(len(s.agents), "agent", "agents"))
	}
	mark, text, col, pulse := m.status()
	pill := runewidth.StringWidth(text) + 5
	px := r.w - 1 - pill
	x := 1 + c.text(1, r.y, title, fg(p.fg).strong())
	x += c.text(x, r.y, " / ", fg(p.faint))
	c.text(x, r.y, sub, fg(p.dim), px-x-1)

	bg := p.bg.mix(col, 0.14)
	dot := col
	if pulse {
		dot = bg.mix(col, 0.35+0.65*m.pulse(1600*time.Millisecond))
	}
	c.fill(px, r.y, pill, 1, bg)
	c.text(px+1, r.y, mark, style{fg: dot, bg: bg, hasBg: true})
	c.text(px+3, r.y, text, style{fg: col, bg: bg, hasBg: true, bold: true})
	for x := 0; x < r.w; x++ {
		c.set(x, r.y+1, '─', fg(p.line))
	}
}

// totals are the agents' numbers added up, as shown.
func (m *model) totals() metrics {
	var t metrics
	for _, a := range m.snap.agents {
		if v := m.agentV[a.key]; v != nil {
			for i := range v {
				t[i] += v[i]
			}
		}
	}
	return t
}

var kpiNames = []string{"CPU", "MEMORY", "POWER", "NETWORK", "DISK"}

// kpiCount is how many totals fit across the top.
func (m *model) kpiCount() int {
	if m.w >= 70 {
		return nMetrics
	}
	return 4
}

// drawKPI writes the agents' totals in columns: a name, the number, and a
// dotted line of the last seconds. The column the list sorts by is lit.
func (m *model) drawKPI(c *canvas, r rect) {
	p := m.p
	t := m.totals()
	n := m.kpiCount()
	hist := m.hist["t"]
	for i := 0; i < n; i++ {
		x0, x1 := r.x+i*r.w/n, r.x+(i+1)*r.w/n
		if i > 0 {
			for y := r.y; y < r.y+r.h; y++ {
				c.set(x0, y, '│', fg(p.line))
			}
		}
		label := fg(p.metric[i].mix(p.bg, 0.45))
		if i == m.sortBy[m.view] {
			label = fg(p.metric[i]).strong()
		}
		c.text(x0+2, r.y, kpiNames[i], label)
		num, unit := figure(i, t[i])
		col := p.fg
		switch {
		case i == mCPU && m.watch.cpuHigh, i == mMem && m.snap.mem.pressure == 2:
			col = p.yellow
		case i == mMem && m.snap.mem.pressure == 4:
			col = p.red
		}
		x := x0 + 2 + c.text(x0+2, r.y+1, num, fg(col).strong())
		c.text(x, r.y+1, unit, fg(p.dim), x1-x-1)
		if hist != nil {
			m.trend(c, x0+2, r.y+2, x1-x0-4, hist[i], i, p.metric[i].mix(p.bg, 0.2))
		}
	}
}

// part is one piece of a stacked bar.
type part struct {
	v   float64
	col rgb
}

// agentsInOrder lists the agents in the list's order, so the bars and the
// list agree.
func (m *model) agentsInOrder() []*agent {
	byKey := map[string]*agent{}
	for _, a := range m.snap.agents {
		byKey[a.key] = a
	}
	var list []*agent
	done := map[string]bool{}
	for _, k := range m.orders[agentsView] {
		if a := byKey[k]; a != nil && !done[k] {
			list = append(list, a)
			done[k] = true
		}
	}
	for _, a := range m.snap.agents {
		if !done[a.key] {
			list = append(list, a)
		}
	}
	return list
}

// drawCPU shows the machine's CPU as one bar: each agent's share in its color,
// the rest of the machine in gray, and the free part as a track.
func (m *model) drawCPU(c *canvas, r rect) {
	p, s := m.p, m.snap
	cores := float64(max(1, len(s.cores)))
	var parts []part
	agents := 0.0
	for _, a := range m.agentsInOrder() {
		if v := m.agentV[a.key]; v != nil {
			share := v[mCPU] / (100 * cores)
			agents += share
			parts = append(parts, part{share, m.colorOf(a)})
		}
	}
	rest := max(0, m.hostV-agents)
	parts = append(parts, part{rest, p.other})
	legend := []part{{agents, p.ramp[0]}, {rest, p.other}}
	names := []string{fmt.Sprintf("agents %.0f%%", agents*100), fmt.Sprintf("rest %.0f%%", rest*100)}
	m.hero(c, r, "CPU · BY AGENT", fmt.Sprintf("%.0f%%", m.hostV*100), fmt.Sprintf(" of %d cores", len(s.cores)),
		parts, legend, names, 0.85, m.hostV)
}

// drawMem shows memory the same way. Cached memory macOS can take back, so it
// is a lighter gray.
func (m *model) drawMem(c *canvas, r rect) {
	p, mem := m.p, m.snap.mem
	total := float64(max(1, mem.total))
	var parts []part
	agents := 0.0
	for _, a := range m.agentsInOrder() {
		if v := m.agentV[a.key]; v != nil {
			agents += v[mMem]
			parts = append(parts, part{v[mMem] / total, m.colorOf(a)})
		}
	}
	used := m.memV[0] + m.memV[1] + m.memV[2]
	rest := max(0, used-agents)
	cached := p.other.mix(p.bg, 0.55)
	parts = append(parts, part{rest / total, p.other}, part{m.memV[3] / total, cached})
	legend := []part{{agents, p.ramp[0]}, {rest, p.other}, {m.memV[3], cached}}
	names := []string{"agents " + size(agents), "rest " + size(rest), "cached " + size(m.memV[3])}
	unit := " of " + size(total)
	if mem.swap > 0 {
		unit += " · swap " + size(float64(mem.swap))
	}
	m.hero(c, r, "MEMORY · BY AGENT", size(used), unit, parts, legend, names, 0.9, used/total)
}

// hero draws a titled bar with its total at the right, a legend below it, and
// a mark at the level where use is high.
func (m *model) hero(c *canvas, r rect, title, value, unit string, parts, legend []part, names []string, high, used float64) {
	p := m.p
	c.text(1, r.y, title, fg(p.faint))
	ux := r.w - 1 - runewidth.StringWidth(unit)
	c.text(ux, r.y, unit, fg(p.dim))
	c.right(ux, r.y, value, fg(p.fg).strong())
	m.stack(c, 1, r.y+1, r.w-2, r.h-2, parts, high)

	y := r.y + r.h - 1
	x := 1
	for i, l := range legend {
		x += c.text(x, y, "■ ", fg(l.col))
		x += c.text(x, y, names[i], fg(p.faint)) + 2
	}
	mark := fg(p.faint)
	if used >= high {
		mark = fg(p.yellow)
	}
	hx := 1 + int(math.Round(high*float64(r.w-2)))
	if label := fmt.Sprintf("high %.0f%% ", high*100); hx-runewidth.StringWidth(label) > x {
		c.right(hx, y, label, mark)
	}
	c.set(hx, y, '▲', mark)
}

// stack draws parts of a whole as one bar, with edges to an eighth of a cell,
// so the bar grows smoothly. The empty rest is a dotted track, hatched where
// use is high.
func (m *model) stack(c *canvas, x, y, w, h int, parts []part, high float64) {
	p := m.p
	ends := make([]int, len(parts))
	sum := 0.0
	for i, pt := range parts {
		sum += max(0, pt.v)
		ends[i] = int(math.Round(min(1, sum) * float64(w*8)))
	}
	at := func(e int) int { // the part that covers eighth e, or -1
		for i, end := range ends {
			if e < end {
				return i
			}
		}
		return -1
	}
	hi := int(math.Round(high * float64(w)))
	for i := 0; i < w; i++ {
		e := i * 8
		ch, st := '·', fg(p.track)
		if i >= hi {
			ch, st = '╱', fg(p.red.mix(p.bg, 0.6))
		}
		if a := at(e); a >= 0 {
			k := min(8, ends[a]-e)
			ch, st = eighths[k], fg(parts[a].col)
			if b := at(e + k); k < 8 && b >= 0 {
				st = st.on(parts[b].col)
			}
		}
		for j := 0; j < h; j++ {
			c.set(x+i, y+j, ch, st)
		}
	}
}

// cols are the list's columns from the right: the change over ten seconds,
// a dotted line of the last seconds, the number, and a bar of the row's share.
type cols struct{ delta, trend, bar bool }

const (
	deltaW = 7
	trendW = 8
	valueW = 7
	barW   = 12
)

func listCols(w int) cols { return cols{delta: w >= 48, trend: w >= 56, bar: w >= 40} }

func (c cols) width() int {
	w := valueW + 1
	if c.delta {
		w += deltaW + 1
	}
	if c.trend {
		w += trendW + 1
	}
	if c.bar {
		w += barW + 1
	}
	return w
}

func (m *model) drawList(c *canvas, r rect) {
	p := m.p
	k := m.sortBy[m.view]
	title := strings.ToUpper(viewNames[m.view]) + " BY " + strings.ToUpper(metricNames[k])
	n := len(m.snap.agents)
	note := fmt.Sprintf("%d %s", n, plural(n, "agent", "agents"))
	if m.view == procsView {
		note = fmt.Sprintf("%d %s", len(m.rows), plural(len(m.rows), "process", "processes"))
	}
	if m.filter != "" {
		note = "“" + m.filter + "” · " + strconv.Itoa(len(m.rows))
	}
	c.box(r.x, r.y, r.w, r.h, fg(p.line), title, fg(p.metric[k]), note, fg(p.faint))
	in := r.inset()
	if len(m.rows) == 0 {
		msg, sub := "No agents run in Rex.", "Start Claude Code, Codex or another agent in a pane."
		if m.filter != "" {
			msg, sub = "Nothing matches “"+m.filter+"”.", "Esc clears the filter."
		}
		c.text(in.x+2, in.y+1, msg, fg(p.dim))
		c.text(in.x+2, in.y+2, sub, fg(p.faint))
		return
	}
	// The cursor's highlight glides to its row.
	if sy := int(math.Round(m.selY - m.topY)); sy >= 0 && sy < in.h {
		c.fill(in.x, in.y+sy, in.w, 1, p.sel)
		c.set(in.x, in.y+sy, '▌', fg(p.accent))
	}
	total := m.totals()[k]
	for i, row := range m.rows {
		if ly, ok := m.line(row); ok && ly >= 0 && ly < in.h {
			m.drawRow(c, rect{in.x, in.y + ly, in.w, 1}, row, i == m.cursor, total)
		}
	}
}

// drawRow draws one agent or process. total is what all agents use of the
// metric the list sorts by; the bar is the row's share of it.
func (m *model) drawRow(c *canvas, r rect, row row, selected bool, total float64) {
	p := m.p
	k := m.sortBy[m.view]
	s := m.shown[m.rowKey(row)]
	v := row.target()
	alpha := 1.0
	if s != nil {
		v = s.v
		alpha = max(0, min(1, float64(time.Since(s.born))/float64(300*time.Millisecond)))
	}
	cl := listCols(r.w)
	room := r.x + r.w - cl.width() - 1
	col := m.colorOf(row.a)
	if row.p != nil {
		col = col.mix(p.bg, 0.3)
	}
	if selected {
		col = col.mix(p.fg, 0.3)
	}
	var dying *dying
	name := p.fg
	if row.p != nil {
		if dying = m.dying[row.p.id()]; dying != nil {
			name = p.red
		}
	}
	y := r.y
	switch {
	case m.view == procsView:
		c.set(r.x+2, y, '■', fg(col))
		c.right(r.x+10, y, strconv.Itoa(row.p.pid), fg(p.faint))
		x := r.x + 11
		x += c.text(x, y, row.p.name, fg(name), room-x)
		if len(row.p.ports) > 0 && x < room-2 {
			x += 1 + c.text(x+1, y, ports(row.p.ports), fg(p.cyan), room-x-1)
		}
		if x < room-2 {
			c.text(x+1, y, row.a.folder, fg(p.faint), room-x-1)
		}
	case row.p == nil:
		a := row.a
		chev := '▸'
		if m.open[a.key] {
			chev = '▾'
		}
		c.set(r.x+1, y, chev, fg(p.faint))
		sq := col
		switch a.state {
		case "working":
			sq = p.bg.mix(col, 0.45+0.55*m.pulse(1600*time.Millisecond))
		case "blocked", "waiting":
			sq = p.bg.mix(p.yellow, 0.4+0.6*m.pulse(700*time.Millisecond))
		case "error":
			sq = p.red
		}
		c.set(r.x+3, y, '■', fg(sq))
		x := r.x + 5 + c.text(r.x+5, y, a.app, fg(p.fg).strong(), room-r.x-5)
		c.text(x+1, y, a.folder, fg(p.dim), room-x-1)
	default:
		x := r.x + 5 + c.text(r.x+5, y, row.prefix, fg(p.line))
		x += c.text(x, y, row.p.name, fg(name), room-x)
		if len(row.p.ports) > 0 && x < room-2 {
			c.text(x+1, y, ports(row.p.ports), fg(p.cyan), room-x-1)
		}
	}

	// The columns, from the right.
	x := r.x + r.w - 1
	series := m.hist[row.series()]
	if cl.delta {
		if d, ok := m.delta(series, k); ok {
			mark, dc := "▲ +", p.yellow
			if d < 0 {
				mark, dc = "▼ −", p.green
			}
			c.right(x+1, y, mark+change(k, math.Abs(d)), fg(dc.mix(p.bg, 0.15)))
		}
		x -= deltaW + 1
	}
	if cl.trend {
		if series != nil {
			m.trend(c, x-trendW+1, y, trendW, series[k], k, col.mix(p.bg, 0.25))
		}
		x -= trendW + 1
	}
	text, tc := amount(k, v[k]), m.hot(k, v[k])
	if text == "·" {
		tc = p.line
	}
	if dying != nil {
		text, tc = "ending", p.red.mix(p.bg, 0.5*m.pulse(time.Second))
	}
	c.right(x+1, y, text, fg(tc))
	x -= valueW + 1
	if cl.bar {
		share := 0.0
		if total > 0 {
			share = min(1, v[k]/total)
		}
		m.thin(c, x-barW+1, y, barW, share, col)
	}
	if alpha < 1 {
		c.fadeRect(r, 1-alpha)
	}
}

// thin draws a thin bar on a track, to half a cell.
func (m *model) thin(c *canvas, x, y, w int, share float64, col rgb) {
	n := int(math.Round(share * float64(w*2)))
	for i := 0; i < w; i++ {
		switch {
		case n >= (i+1)*2:
			c.set(x+i, y, '━', fg(col))
		case n == i*2+1:
			c.set(x+i, y, '╸', fg(col))
		default:
			c.set(x+i, y, '─', fg(m.p.track))
		}
	}
}

// trend draws the newest readings as a dotted line in braille, each dot the
// mean of two readings, two dots a cell. Memory moves little, so its line
// spans its own range; other lines start at zero.
func (m *model) trend(c *canvas, x, y, w int, vals []float64, k int, col rgb) {
	var pts []float64 // newest first
	for j := 0; j < w*2; j++ {
		end := len(vals) - j*2
		if end <= 0 {
			break
		}
		pts = append(pts, mean(vals[max(0, end-2):end]))
	}
	if len(pts) == 0 {
		return
	}
	lo, hi := pts[0], pts[0]
	for _, v := range pts {
		lo, hi = min(lo, v), max(hi, v)
	}
	base, span := 0.0, max(hi, floors[k])
	if k == mMem {
		span = max(hi-lo, hi/20, 1)
		base = hi - span
	}
	cells := make([]int, w)
	for j, v := range pts {
		dot := w*2 - 1 - j
		level := int(math.Round(max(0, min(1, (v-base)/span)) * 3))
		cells[dot/2] |= dotBits[dot%2][3-level]
	}
	for i, b := range cells {
		if b != 0 {
			c.set(x+i, y, rune(0x2800+b), fg(col))
		}
	}
}

func mean(v []float64) float64 {
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(max(1, len(v)))
}

// floors are the smallest tops of a scale, so that noise stays small.
var floors = [nMetrics]float64{10, 64 << 20, 0.5, 32 << 10, 32 << 10}

// deltaMin is the smallest change worth showing.
var deltaMin = [nMetrics]float64{3, 16 << 20, 0.2, 8 << 10, 8 << 10}

// delta is how much a metric changed over the last ten seconds, comparing
// the mean of a second now with a second then.
func (m *model) delta(h *history, k int) (float64, bool) {
	if h == nil || len(h[k]) < 12 {
		return 0, false
	}
	v := h[k]
	back := min(len(v)-4, 40)
	d := mean(v[len(v)-4:]) - mean(v[len(v)-back-4:len(v)-back])
	return d, math.Abs(d) >= deltaMin[k]
}

// change writes a change short enough for its column.
func change(k int, d float64) string {
	if k == mCPU && d >= 10 {
		return fmt.Sprintf("%.0f%%", d)
	}
	return amount(k, d)
}

// nice rounds a scale's top up to 1, 1.25, 1.5, 2, 2.5, 3, 4, 5, 6 or 8 times
// a power of ten, so the labels read well.
func nice(v float64) float64 {
	if v <= 0 {
		return 1
	}
	e := math.Pow(10, math.Floor(math.Log10(v)))
	for _, f := range []float64{1, 1.25, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10} {
		if f*e >= v {
			return f * e
		}
	}
	return 10 * e
}

// hotAt are the levels where a number turns amber, then red.
var hotAt = [nMetrics][2]float64{{100, 300}, {2 << 30, 8 << 30}, {5, 15}}

func (m *model) hot(k int, v float64) rgb {
	switch t := hotAt[k]; {
	case t[1] > 0 && v >= t[1]:
		return m.p.red
	case t[0] > 0 && v >= t[0]:
		return m.p.yellow
	}
	return m.p.fg
}

func (m *model) drawDetail(c *canvas, r rect) {
	p := m.p
	row, ok := m.current()
	if !ok {
		c.box(r.x, r.y, r.w, r.h, fg(p.line), "INSPECT", fg(p.dim), "", style{})
		return
	}
	v := row.target()
	if s := m.shown[m.rowKey(row)]; s != nil {
		v = s.v
	}
	hist := m.hist[row.series()]
	if hist == nil {
		hist = &history{}
	}
	var title, note string
	noteCol := p.dim
	if row.p == nil {
		a := row.a
		title = a.app + " · " + a.folder
		if a.session != "" {
			title += " · " + a.session
		}
		note = a.state
		switch note {
		case "working":
			noteCol = p.green
		case "blocked", "waiting":
			noteCol = p.yellow
		}
	} else {
		title = row.p.name + " · pid " + strconv.Itoa(row.p.pid)
		note = "running " + age(row.p.start)
		if m.dying[row.p.id()] != nil {
			note, noteCol = "ending", p.red
		}
	}
	c.box(r.x, r.y, r.w, r.h, fg(p.line), title, fg(p.fg).strong(), note, fg(noteCol))
	in := r.inset()

	peak := 0.0
	for _, x := range hist[mCPU] {
		peak = max(peak, x)
	}
	threads := row.a.threads
	if row.p != nil {
		threads = row.p.threads
	}
	x := in.x + 1
	put := func(label, value string, lc, col rgb) {
		if x+runewidth.StringWidth(label+value)+1 > in.x+in.w {
			return
		}
		x += c.text(x, in.y, label+" ", fg(lc))
		x += c.text(x, in.y, value, fg(col).strong()) + 3
	}
	tint := func(k int) rgb { return p.metric[k].mix(p.bg, 0.3) }
	put("CPU", percent(v[mCPU]), tint(mCPU), m.hot(mCPU, v[mCPU]))
	put("PEAK", fmt.Sprintf("%.0f%%", peak), tint(mCPU), p.fg)
	put("MEM", size(v[mMem]), tint(mMem), m.hot(mMem, v[mMem]))
	put("POWER", watts(v[mWatts]), tint(mWatts), m.hot(mWatts, v[mWatts]))
	put("THREADS", strconv.Itoa(threads), p.faint, p.fg)

	k := m.sortBy[m.view]
	m.chart(c, rect{in.x, in.y + 1, in.w, in.h - 3}, hist[k], k)

	in2, out, read, write := row.traffic()
	y := in.y + in.h - 2
	x = in.x + 1 + c.text(in.x+1, y, "NET ", fg(tint(mNet)))
	x += c.text(x, y, "↓ "+rate(in2)+"  ↑ "+rate(out), fg(p.fg)) + 3
	x += c.text(x, y, "DISK ", fg(tint(mDisk)))
	c.text(x, y, "read "+rate(read)+"  write "+rate(write), fg(p.fg), in.x+in.w-x)
	y++
	if row.p == nil {
		a := row.a
		x = in.x + 1 + c.text(in.x+1, y, fmt.Sprintf("%d %s", a.procs, plural(a.procs, "process", "processes")), fg(p.dim))
		if len(a.ports) > 0 {
			x += c.text(x, y, "   ports ", fg(p.faint))
			c.text(x, y, ports(a.ports), fg(p.cyan), in.x+in.w-x)
		}
	} else {
		var chain []string
		for q := row.p; q != nil; q = q.parent {
			chain = append([]string{q.name}, chain...)
		}
		x = in.x + 1 + c.text(in.x+1, y, strings.Join(chain[:len(chain)-1], " › "), fg(p.faint), in.w-20)
		if len(chain) > 1 {
			x += c.text(x, y, " › ", fg(p.faint))
		}
		x += c.text(x, y, row.p.name, fg(p.fg), in.x+in.w-x)
		if len(row.p.ports) > 0 {
			c.text(x+2, y, ports(row.p.ports), fg(p.cyan), in.x+in.w-x-2)
		}
	}
}

// chart draws a metric over the last minute as an area, one second a column,
// with its scale at the left. The area takes the metric's gradient by height,
// dark and cool at the bottom, bright and warm at the top, and the top cell of
// each column is lit. A dashed line marks the level where the metric is high,
// and the area above it turns coral.
func (m *model) chart(c *canvas, r rect, vals []float64, k int) {
	p := m.p
	rows := r.h - 1 // the last line is the time axis
	if rows < 1 {
		return
	}
	const lw = 6 // the scale's labels
	ax, px, pw := r.x+lw, r.x+lw+1, r.w-lw-1
	cols := make([]float64, 0, pw) // newest first
	for j := 0; j < pw; j++ {
		end := len(vals) - j*4
		if end <= 0 {
			break
		}
		cols = append(cols, mean(vals[max(0, end-4):end]))
	}
	top := floors[k]
	for _, v := range cols {
		top = max(top, v*1.1)
	}
	if k == mMem {
		top = nice(top/(1<<20)) * (1 << 20) // in whole megabytes
	} else {
		top = nice(top)
	}
	high := hotAt[k][0]
	hrow := -1
	if high > 0 && high < top {
		hrow = rows - 1 - int(high/top*float64(rows))
	}
	for y := 0; y < rows; y++ {
		ch := '│'
		if y == 0 || y == hrow {
			ch = '┤'
		}
		c.set(ax, r.y+y, ch, fg(p.line))
		if y == hrow {
			for x := px; x < px+pw; x++ {
				c.set(x, r.y+y, '╌', fg(p.red.mix(p.bg, 0.45)))
			}
		}
	}
	c.right(ax, r.y, amount(k, top)+" ", fg(p.faint))
	if hrow > 0 {
		c.right(ax, r.y+hrow, amount(k, high)+" ", fg(p.red.mix(p.bg, 0.3)))
	}
	for j, v := range cols {
		x := px + pw - 1 - j
		n := int(math.Round(v / top * float64(rows*8)))
		if v > 0 {
			n = max(n, 1)
		}
		for y := 0; y < rows && n > y*8; y++ {
			f := (float64(y) + 0.5) / float64(rows)
			cc := along(p.wave[k][:], f)
			if high > 0 && v > high && f*top >= high {
				cc = cc.mix(p.red, 0.6) // the part of a high column above the line
			}
			if n <= (y+1)*8 {
				cc = cc.mix(p.fg, 0.2) // the crest
			}
			c.set(x, r.y+rows-1-y, bars[min(8, n-y*8)], fg(cc))
		}
	}
	y := r.y + rows
	c.set(ax, y, '└', fg(p.line))
	for x := px; x < px+pw; x++ {
		c.set(x, y, '─', fg(p.line))
	}
	span := min(pw, 60) // one column a second
	c.text(px+pw-span, y, fmt.Sprintf(" -%ds ", span), fg(p.faint))
	label := " " + strings.ToUpper(metricNames[k]) + " "
	c.text(px+(pw-runewidth.StringWidth(label))/2, y, label, fg(p.metric[k]))
	c.right(px+pw-1, y, " now ", fg(p.faint))
}

func (r row) traffic() (in, out, read, write float64) {
	if r.p == nil {
		return r.a.in, r.a.out, r.a.read, r.a.write
	}
	return r.p.in, r.p.out, r.p.read, r.p.write
}

// drawEvents lists what changed, newest first. A new line fades in, and its
// row glows for a moment.
func (m *model) drawEvents(c *canvas, r rect) {
	p := m.p
	c.box(r.x, r.y, r.w, r.h, fg(p.line), "EVENTS", fg(p.dim), "", style{})
	in := r.inset()
	for i := 0; i < in.h && i < len(m.events); i++ {
		e := m.events[len(m.events)-1-i]
		y := in.y + i
		ago := time.Since(e.at)
		if glow := 1 - float64(ago)/float64(2*time.Second); glow > 0 {
			c.fill(in.x, y, in.w, 1, p.bg.mix(e.col, 0.12*glow))
		}
		x := in.x + 1 + c.text(in.x+1, y, e.at.Format("15:04:05"), fg(p.faint))
		x += 1 + c.text(x+1, y, e.mark, fg(e.col))
		if e.who != "" {
			x += 1 + c.text(x+1, y, e.who, fg(p.fg), in.x+in.w-x-2)
		}
		c.text(x+1, y, e.text, fg(e.col.mix(p.dim, 0.35)), in.x+in.w-x-2)
		if fade := float64(ago) / float64(400*time.Millisecond); fade < 1 {
			c.fadeRect(rect{in.x, y, in.w, 1}, 1-fade)
		}
	}
}

// path is the program a process runs, read once.
func (m *model) path(p *proc) string {
	id := p.id()
	if s, ok := m.paths[id]; ok {
		return s
	}
	s := exePath(p.pid)
	m.paths[id] = s
	return s
}

func (m *model) drawKeys(c *canvas, r rect) {
	p := m.p
	y := r.y
	if m.filtering || m.filter != "" {
		x := 1 + c.text(1, y, "/", fg(p.accent).strong())
		x += c.text(x, y, m.filter, fg(p.fg))
		if m.filtering && m.pulse(time.Second) > 0.5 {
			c.set(x, y, '▏', fg(p.accent))
		}
		c.right(r.w-1, y, fmt.Sprintf("%d %s", len(m.rows), plural(len(m.rows), "match", "matches")), fg(p.dim))
		return
	}
	other := "processes"
	if m.view == procsView {
		other = "agents"
	}
	keys := [][2]string{{"↑↓", "select"}, {"x", "end"}, {"X", "force"}, {"/", "filter"}, {"s", "sort"}, {"⇥", other}, {"?", "keys"}}
	if row, ok := m.current(); ok && row.p == nil {
		keys = [][2]string{{"↑↓", "select"}, {"⏎", "open"}, {"x", "stop its processes"}, {"/", "filter"}, {"s", "sort"}, {"⇥", other}, {"?", "keys"}}
	}
	clock := time.Now().Format("15:04:05")
	limit := r.w - runewidth.StringWidth(clock) - 3
	x := 1
	for _, k := range keys {
		if x+runewidth.StringWidth(k[0]+" "+k[1]) > limit {
			break
		}
		x += c.text(x, y, k[0], fg(p.dim).strong())
		x += c.text(x, y, " "+k[1]+"  ", fg(p.faint))
	}
	c.right(r.w-1, y, clock, fg(p.faint))
}

func (m *model) drawToasts(c *canvas) {
	p := m.p
	y := m.listTop() + m.listHeight() - 1
	// The notices stack up from the bottom of the list, all as wide as the
	// widest.
	w := 0
	for _, t := range m.toasts {
		w = max(w, runewidth.StringWidth(t.icon+"  "+t.text)+4)
	}
	w = min(w, m.w-4)
	x := m.w - 2 - w
	for i := len(m.toasts) - 1; i >= 0 && y >= m.listTop(); i-- {
		t := m.toasts[i]
		age := time.Since(t.born)
		alpha := min(1, float64(age)/float64(150*time.Millisecond))
		if left := 4*time.Second - age; left < 400*time.Millisecond {
			alpha = max(0, float64(left)/float64(400*time.Millisecond))
		}
		bg := p.bg.mix(p.bg.mix(t.color, 0.22), alpha)
		c.fill(x, y, w, 1, bg)
		c.text(x+2, y, t.icon, style{fg: bg.mix(t.color, alpha), bg: bg, hasBg: true, bold: true})
		c.text(x+5, y, t.text, style{fg: bg.mix(p.fg, alpha), bg: bg, hasBg: true}, w-6)
		y--
	}
}

// dialog fades the screen and draws a centered panel over it.
func (m *model) dialog(c *canvas, born time.Time, w, h int, border rgb, title string) (x, y, width int) {
	in := min(1, float64(time.Since(born))/float64(150*time.Millisecond))
	c.fade(0.75 * in)
	w = min(w, m.w-2)
	x, y = (m.w-w)/2, max(1, (m.h-h)/2)
	panel := m.p.bg.mix(m.p.fg, 0.05)
	c.fill(x, y, w, h, panel)
	edge := style{fg: panel.mix(border, in), bg: panel, hasBg: true}
	c.box(x, y, w, h, edge, title, edge.strong(), "", style{})
	return x, y, w
}

func (m *model) drawConfirm(c *canvas) {
	p, a := m.p, m.ask
	border := p.orange
	if a.sig == syscall.SIGKILL {
		border = p.red
	}
	// The lines: the name, what else ends, the program, the numbers, a
	// warning, and how it ends. Missing ones take no space.
	type line struct {
		text string
		col  rgb
		bold bool
	}
	lines := []line{{a.name, p.fg, true}}
	if a.about != "" {
		lines = append(lines, line{a.about, p.dim, false})
	}
	if len(a.targets) == 1 && a.targets[0].parent != nil {
		if path := m.path(a.targets[0]); path != "" {
			lines = append(lines, line{shorten(path, 50), p.faint, false})
		}
	}
	lines = append(lines, line{"", p.fg, false},
		line{fmt.Sprintf("CPU %s · MEM %s · POWER %s", percent(a.sum[mCPU]), size(a.sum[mMem]), watts(a.sum[mWatts])), p.dim, false})
	if a.warn != "" {
		lines = append(lines, line{a.warn, p.yellow, false})
	}
	how := "Each gets SIGTERM, so it can clean up."
	if a.sig == syscall.SIGKILL {
		how = "Each gets SIGKILL and ends at once, without cleanup."
	}
	lines = append(lines, line{how, p.dim, false})
	x, y, w := m.dialog(c, a.born, 56, len(lines)+6, border, a.title)
	for i, l := range lines {
		st := fg(l.col)
		if l.bold {
			st = st.strong()
		}
		c.text(x+3, y+2+i, l.text, st, w-6)
	}
	yes := style{fg: p.bg, bg: border, hasBg: true, bold: true}
	no := style{fg: p.fg, bg: p.bg.mix(p.fg, 0.14), hasBg: true}
	bx, by := x+3, y+len(lines)+3
	bx += c.text(bx, by, " y  end ", yes) + 2
	c.text(bx, by, " n  keep ", no)
}

// shorten keeps the end of a path, which names the program.
func shorten(path string, w int) string {
	if runewidth.StringWidth(path) <= w {
		return path
	}
	r := []rune(path)
	for len(r) > 0 && runewidth.StringWidth(string(r))+1 > w {
		r = r[1:]
	}
	return "…" + string(r)
}

func (m *model) drawHelp(c *canvas) {
	p := m.p
	keys := [][2]string{
		{"j k  ↑ ↓", "move"},
		{"⏎  l  h", "show or hide an agent's processes"},
		{"⇥  1  2", "agents, or every process"},
		{"x", "end a process and all under it"},
		{"x on agent", "stop all the agent started"},
		{"X", "force with SIGKILL, at once"},
		{"/", "filter by name, folder or pid"},
		{"s", "sort: cpu, memory, power, network, disk"},
		{"click", "a total sorts by it, the title switches"},
		{"g  G", "first, last"},
		{"q", "close"},
	}
	x, y, w := m.dialog(c, m.started, 60, len(keys)+4, p.accent, "keys")
	for i, k := range keys {
		c.text(x+3, y+2+i, k[0], fg(p.accent).strong())
		c.text(x+17, y+2+i, k[1], fg(p.fg), w-20)
	}
}

// amount writes a metric's value for a column.
func amount(k int, v float64) string {
	switch k {
	case mCPU:
		return percent(v)
	case mMem:
		return size(v)
	case mWatts:
		return watts(v)
	}
	return rate(v)
}

// figure splits a total into the number and its unit, which is dimmer.
func figure(k int, v float64) (string, string) {
	switch k {
	case mCPU:
		if v < 10 {
			return fmt.Sprintf("%.1f", v), "%"
		}
		return fmt.Sprintf("%.0f", v), "%"
	case mWatts:
		if v < 10 {
			return fmt.Sprintf("%.2f", v), " W"
		}
		return fmt.Sprintf("%.1f", v), " W"
	}
	s := size(v)
	num, unit := s, " B"
	if last := s[len(s)-1]; last > '9' {
		num, unit = s[:len(s)-1], " "+string(last)+"B"
	}
	if k == mNet || k == mDisk {
		unit += "/s"
	}
	return num, unit
}

func percent(v float64) string {
	switch {
	case v < 0.05:
		return "·"
	case v >= 100:
		return fmt.Sprintf("%.0f%%", v)
	}
	return fmt.Sprintf("%.1f%%", v)
}

func watts(v float64) string {
	switch {
	case v < 0.005:
		return "·"
	case v < 10:
		return fmt.Sprintf("%.2fW", v)
	}
	return fmt.Sprintf("%.1fW", v)
}

func rate(v float64) string {
	if v < 0.5 {
		return "·"
	}
	return size(v)
}

// size writes bytes as 0, 820, 4.0K, 12K, 1.2M or 3.1G.
func size(b float64) string {
	units := []string{"", "K", "M", "G", "T"}
	i := 0
	for b >= 1000 && i < len(units)-1 {
		b /= 1024
		i++
	}
	switch {
	case b < 0.5 && i == 0:
		return "0"
	case i == 0 || b >= 10:
		return fmt.Sprintf("%.0f%s", b, units[i])
	}
	return fmt.Sprintf("%.1f%s", b, units[i])
}

// age writes how long ago a process started, as 45s, 3m 12s, 2h 05m or 3d 4h.
func age(start int64) string {
	d := time.Since(time.UnixMicro(start))
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

func ports(list []int) string {
	var out []string
	seen := map[int]bool{}
	for _, p := range list {
		if !seen[p] {
			seen[p] = true
			out = append(out, ":"+strconv.Itoa(p))
		}
	}
	return strings.Join(out, " ")
}
