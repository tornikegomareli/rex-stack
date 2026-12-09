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

const (
	robot    = "\U000F06A9"
	chevronR = ""
	chevronD = ""
)

var bars = []rune(" ▁▂▃▄▅▆▇█")

// Layout, from the top: the header, the machine panel, the column names, the
// list, the detail panel and the key line. Short panes drop the machine panel
// and the detail panel.
func (m *model) machineHeight() int {
	if m.h >= 26 {
		return 7
	}
	return 0
}

func (m *model) detailHeight() int {
	if m.h >= 36 {
		return 9
	}
	return 0
}

func (m *model) listTop() int    { return 1 + m.machineHeight() + 1 }
func (m *model) listHeight() int { return max(1, m.h-m.listTop()-m.detailHeight()-1) }

// cols are the columns that fit. From the right: disk, network, power,
// memory, cpu, and on agent rows a graph.
type cols struct{ spark, net, disk bool }

func (m *model) cols() cols {
	return cols{spark: m.w >= 60, net: m.w >= 54, disk: m.w >= 68}
}

func (c cols) width(spark bool) int {
	w := 7 + 7 + 7 // cpu, memory, power
	if c.net {
		w += 7
	}
	if c.disk {
		w += 7
	}
	if c.spark && spark {
		w += 9
	}
	return w + 1
}

// pulse runs from 0 to 1 and back, once a period.
func (m *model) pulse(period time.Duration) float64 {
	t := float64(time.Since(m.started)%period) / float64(period)
	return 0.5 + 0.5*math.Sin(2*math.Pi*t)
}

func (m *model) View() string {
	if m.w < 30 || m.h < 10 {
		return ""
	}
	// One canvas serves every frame.
	if m.cv == nil || m.cv.w != m.w || m.cv.h != m.h {
		m.cv = newCanvas(m.w, m.h, m.p.bg)
	}
	c := m.cv
	c.clear()
	if m.snap == nil {
		c.text(2, 1, robot+"  reading processes…", fg(m.p.dim))
		return c.render()
	}
	m.drawHeader(c)
	if h := m.machineHeight(); h > 0 {
		m.drawMachine(c, 1, h)
	}
	m.drawColumns(c, m.listTop()-1)
	m.drawList(c, m.listTop(), m.listHeight())
	if h := m.detailHeight(); h > 0 {
		m.drawDetail(c, m.h-1-h, h)
	}
	m.drawKeys(c, m.h-1)
	m.drawToasts(c)
	switch {
	case m.ask != nil:
		m.drawConfirm(c)
	case m.help:
		m.drawHelp(c)
	}
	return c.render()
}

// tabSpans are the columns each tab takes in the header.
func (m *model) tabSpans() [][2]int {
	x := 4
	var spans [][2]int
	for _, n := range viewNames {
		w := runewidth.StringWidth(n) + 2
		spans = append(spans, [2]int{x, x + w})
		x += w + 1
	}
	return spans
}

func (m *model) drawHeader(c *canvas) {
	p := m.p
	c.text(1, 0, robot, fg(p.accent).strong())
	spans := m.tabSpans()
	// The marker behind the active tab slides between tabs.
	i := max(0, min(len(spans)-1, int(math.Floor(m.tabX))))
	j := min(i+1, len(spans)-1)
	f := m.tabX - float64(i)
	x0 := int(math.Round(float64(spans[i][0])*(1-f) + float64(spans[j][0])*f))
	x1 := int(math.Round(float64(spans[i][1])*(1-f) + float64(spans[j][1])*f))
	c.fill(x0, 0, x1-x0, 1, p.sel)
	for v, n := range viewNames {
		st := fg(p.dim)
		if view(v) == m.view {
			st = fg(p.accent).strong()
		}
		c.text(spans[v][0]+1, 0, n, st)
	}
	working := 0
	for _, a := range m.snap.agents {
		if a.state == "working" {
			working++
		}
	}
	right := fmt.Sprintf(" · %d %s ", len(m.snap.agents), plural(len(m.snap.agents), "agent", "agents"))
	x := m.w - runewidth.StringWidth(right)
	c.text(x, 0, right, fg(p.dim))
	label := fmt.Sprintf("%d working", working)
	x -= runewidth.StringWidth(label)
	c.text(x, 0, label, fg(p.fg))
	dot := p.green.mix(p.bg, 0.55*(1-m.pulse(1600*time.Millisecond)))
	if working == 0 {
		dot = p.faint
	}
	c.text(x-2, 0, "●", fg(dot))
}

func (m *model) drawMachine(c *canvas, y, h int) {
	p, s := m.p, m.snap
	note := fmt.Sprintf("%d cores · %s", len(s.cores), size(float64(s.mem.total)))
	c.box(0, y, m.w, h, fg(p.line), "machine", fg(p.dim), note, fg(p.dim))
	gx, gw := 13, m.w-15

	// CPU: the share of all cores, and the agents' part of it.
	var agentsCPU, agentsW float64
	for _, a := range s.agents {
		agentsCPU += a.cpu
		agentsW += a.watts
	}
	share := agentsCPU / float64(max(1, len(s.cores))) / 100
	c.text(2, y+1, "CPU", fg(p.dim))
	c.text(2, y+2, fmt.Sprintf("%.0f%%", m.hostV*100), fg(p.heat(m.hostV)).strong())
	c.text(2, y+3, fmt.Sprintf("agents %.0f%%", share*100), fg(p.accent), 10)
	m.graph(c, gx, y+1, gw, 3, m.host, 1, func(level, v float64) rgb { return p.heat(v * (0.7 + 0.6*level)) })

	// Cores, each a bar, and the agents' power.
	c.text(2, y+4, "CORES", fg(p.dim))
	end := m.w - 16
	step := 3 // each core a bar two columns wide, when they fit
	if len(m.coreV)*3 > end-gx {
		step = 2
	}
	for i, v := range m.coreV {
		x := gx + i*step
		if x >= end {
			break
		}
		n := min(8, int(math.Round(v*8)))
		if v > 0.01 {
			n = max(n, 1)
		}
		ch, col := bars[n], p.heat(v)
		if n == 0 {
			ch, col = '▁', p.line
		}
		c.set(x, y+4, ch, fg(col))
		if step == 3 {
			c.set(x+1, y+4, ch, fg(col))
		}
	}
	tail := " agents"
	c.right(m.w-2, y+4, tail, fg(p.dim))
	c.right(m.w-2-runewidth.StringWidth(tail), y+4, watts(agentsW), fg(p.orange).strong())

	// Memory, split as Activity Monitor splits it.
	mem := s.mem
	used := m.memV[0] + m.memV[1] + m.memV[2]
	c.text(2, y+5, "MEM", fg(p.dim))
	value, total := size(used), " / "+size(float64(mem.total))
	bw := gw - runewidth.StringWidth(value+total) - 2
	colors := []rgb{p.magenta, p.orange, p.yellow, p.faint}
	x := gx
	for i, part := range m.memV {
		n := int(math.Round(part / float64(max(1, mem.total)) * float64(bw)))
		for k := 0; k < n && x < gx+bw; k++ {
			c.set(x, y+5, '━', fg(colors[i]))
			x++
		}
	}
	for ; x < gx+bw; x++ {
		c.set(x, y+5, '─', fg(p.line))
	}
	c.right(m.w-2, y+5, total, fg(p.dim))
	c.right(m.w-2-runewidth.StringWidth(total), y+5, value, fg(p.fg).strong())

	// The legend and memory pressure, in the bottom border.
	lx := 2
	for i, n := range []string{"app", "wired", "compressed", "cached"} {
		c.text(lx, y+h-1, " ", fg(p.line))
		c.set(lx+1, y+h-1, '■', fg(colors[i]))
		lx += 2 + c.text(lx+2, y+h-1, " "+n, fg(p.dim))
	}
	pressure, pc := "normal", p.green
	switch mem.pressure {
	case 2:
		pressure, pc = "warning", p.yellow
	case 4:
		pressure, pc = "critical", p.red
	}
	right := " swap " + size(float64(mem.swap)) + " "
	rx := m.w - 2 - runewidth.StringWidth(right)
	c.text(rx, y+h-1, right, fg(p.dim))
	rx -= runewidth.StringWidth(pressure)
	c.text(rx, y+h-1, pressure, fg(pc))
	c.text(rx-3, y+h-1, " ● ", fg(pc))
}

// graph draws values as solid bars in a box, one value a column, the newest
// at the right. color gives a cell's color from its height, 0 at the bottom
// and 1 at the top, and the column's value.
func (m *model) graph(c *canvas, x, y, w, h int, vals []float64, top float64, color func(level, v float64) rgb) {
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	for i, v := range vals {
		n := int(math.Round(v / top * float64(8*h)))
		if v > 0 {
			n = max(n, 1)
		}
		for r := 0; r < h; r++ {
			k := min(8, max(0, n-r*8))
			if k == 0 {
				break
			}
			c.set(x+w-len(vals)+i, y+h-1-r, bars[k], fg(color((float64(r)+0.5)/float64(h), v)))
		}
	}
}

func (m *model) drawColumns(c *canvas, y int) {
	p := m.p
	cl := m.cols()
	names := []string{"CPU", "MEM", "POWER", "NET/s", "DISK/s"}
	shown := []bool{true, true, true, cl.net, cl.disk}
	x := m.w - 1
	for i := len(names) - 1; i >= 0; i-- {
		if !shown[i] {
			continue
		}
		st, n := fg(p.faint), names[i]
		if i == m.sortBy[m.view] {
			st, n = fg(p.accent).strong(), "▾"+n
		}
		c.right(x, y, n, st)
		x -= 7
	}
	if m.view == agentsView {
		c.text(3, y, "AGENT", fg(p.faint))
	} else {
		c.right(7, y, "PID", fg(p.faint))
		c.text(9, y, "PROCESS", fg(p.faint))
	}
}

func (m *model) drawList(c *canvas, y, h int) {
	p := m.p
	if len(m.rows) == 0 {
		msg, sub := "No agents run in Rex.", "Start Claude Code, Codex or another agent in a pane."
		if m.filter != "" {
			msg, sub = "Nothing matches “"+m.filter+"”.", "Esc clears the filter."
		}
		c.text(3, y+1, msg, fg(p.dim))
		c.text(3, y+2, sub, fg(p.faint))
		return
	}
	// The cursor's highlight glides to its row.
	if sy := int(math.Round(m.selY - m.topY)); sy >= 0 && sy < h {
		c.fill(0, y+sy, m.w, 1, p.sel)
		c.set(0, y+sy, '▌', fg(p.accent))
	}
	for _, r := range m.rows {
		if ly, ok := m.line(r); ok && ly >= 0 && ly < h {
			m.drawRow(c, y+ly, r)
		}
	}
}

// drawRow draws one agent or process on line y.
func (m *model) drawRow(c *canvas, y int, r row) {
	p := m.p
	s := m.shown[m.rowKey(r)]
	v := r.target()
	alpha := 1.0
	if s != nil {
		v = s.v
		alpha = min(1, float64(time.Since(s.born))/float64(300*time.Millisecond))
	}
	in := func(col rgb) style { return fg(p.bg.mix(col, alpha)) }
	cl := m.cols()
	agentRow := r.p == nil
	rightW := cl.width(agentRow)
	room := m.w - rightW

	var dying *dying
	nameCol := p.fg
	if r.p != nil {
		if dying = m.dying[r.p.id()]; dying != nil {
			nameCol = p.red
		}
	}
	switch {
	case m.view == procsView:
		c.right(7, y, strconv.Itoa(r.p.pid), in(p.faint))
		x := 9
		x += c.text(x, y, r.p.name, in(nameCol), room-x)
		if len(r.p.ports) > 0 && x < room-2 {
			x += 1 + c.text(x+1, y, ports(r.p.ports), in(p.accent), room-x-1)
		}
		if x < room-2 {
			c.text(x+1, y, r.a.folder, in(p.faint), room-x-1)
		}
	case agentRow:
		a := r.a
		chev := chevronR
		if m.open[a.key] {
			chev = chevronD
		}
		c.text(1, y, chev, in(p.faint))
		dot, col := "○", p.faint
		switch a.state {
		case "working":
			dot, col = "●", p.green.mix(p.bg, 0.55*(1-m.pulse(1600*time.Millisecond)))
		case "blocked":
			dot, col = "●", p.yellow.mix(p.bg, 0.6*(1-m.pulse(700*time.Millisecond)))
		case "error":
			dot, col = "●", p.red
		}
		c.text(3, y, dot, in(col))
		x := 5 + c.text(5, y, a.app, in(p.fg).strong(), room-5)
		c.text(x+1, y, a.folder, in(p.dim), room-x-1)
	default:
		x := 5 + c.text(5, y, r.prefix, in(p.line))
		x += c.text(x, y, r.p.name, in(nameCol), room-x)
		if len(r.p.ports) > 0 && x < room-2 {
			c.text(x+1, y, ports(r.p.ports), in(p.accent), room-x-1)
		}
	}

	// The numbers, right-aligned in columns seven wide. Zeros step back.
	x := m.w - 1
	cell := func(text string, col rgb) {
		if text == "·" {
			col = p.line
		}
		c.right(x, y, text, in(col))
		x -= 7
	}
	if cl.disk {
		cell(rate(v[mDisk]), p.fg)
	}
	if cl.net {
		cell(rate(v[mNet]), p.fg)
	}
	cell(watts(v[mWatts]), m.wattColor(v[mWatts]))
	cell(size(v[mMem]), m.memColor(v[mMem]))
	if dying != nil {
		cell("ending", p.red.mix(p.bg, 0.5*m.pulse(time.Second)))
	} else {
		cell(percent(v[mCPU]), m.cpuColor(v[mCPU]))
	}
	if agentRow && cl.spark {
		var vals []float64
		if h := m.hist[r.series()]; h != nil {
			vals = h.cpu
		}
		m.spark(c, x-8, y, 8, vals, alpha)
	}
}

// spark draws the newest values as bars on a faint floor.
func (m *model) spark(c *canvas, x, y, w int, vals []float64, alpha float64) {
	p := m.p
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	top := 25.0
	for _, v := range vals {
		top = max(top, v)
	}
	for i := 0; i < w; i++ {
		c.set(x+i, y, '▁', fg(p.bg.mix(p.line, alpha)))
	}
	for i, v := range vals {
		n := min(8, int(math.Round(v/top*8)))
		if v > 0.5 {
			n = max(n, 1)
		}
		if n > 0 {
			c.set(x+w-len(vals)+i, y, bars[n], fg(p.bg.mix(p.heat(v/100), alpha)))
		}
	}
}

func (m *model) cpuColor(v float64) rgb {
	if v < 15 {
		return m.p.fg
	}
	return m.p.heat(min(1, (v-15)/150))
}

func (m *model) memColor(v float64) rgb {
	switch {
	case v >= 8<<30:
		return m.p.red
	case v >= 2<<30:
		return m.p.yellow
	}
	return m.p.fg
}

func (m *model) wattColor(v float64) rgb {
	if v < 1 {
		return m.p.fg
	}
	return m.p.yellow.mix(m.p.red, min(1, (v-1)/10))
}

func (m *model) drawDetail(c *canvas, y, h int) {
	p := m.p
	r, ok := m.current()
	if !ok {
		c.box(0, y, m.w, h, fg(p.line), "", style{}, "", style{})
		return
	}
	v := r.target()
	if s := m.shown[m.rowKey(r)]; s != nil {
		v = s.v
	}
	hist := m.hist[r.series()]
	if hist == nil {
		hist = &history{}
	}
	var title, note string
	noteCol := p.dim
	if r.p == nil {
		a := r.a
		title = a.app + " · " + a.folder
		if a.session != "" {
			title += " · " + a.session
		}
		note = a.state
		switch note {
		case "working":
			noteCol = p.green
		case "blocked":
			noteCol = p.yellow
		}
	} else {
		title = r.p.name + " · pid " + strconv.Itoa(r.p.pid)
		note = "running " + age(r.p.start)
		if m.dying[r.p.id()] != nil {
			note, noteCol = "ending", p.red
		}
	}
	c.box(0, y, m.w, h, fg(p.line), title, fg(p.fg).strong(), note, fg(noteCol))

	// The numbers.
	peak := 0.0
	for _, x := range hist.cpu {
		peak = max(peak, x)
	}
	threads := r.a.threads
	if r.p != nil {
		threads = r.p.threads
	}
	x := 2
	put := func(label, value string, col rgb) {
		if x+runewidth.StringWidth(label+value)+1 > m.w-2 {
			return
		}
		x += c.text(x, y+1, label+" ", fg(p.dim))
		x += c.text(x, y+1, value, fg(col).strong()) + 3
	}
	put("CPU", percent(v[mCPU]), m.cpuColor(v[mCPU]))
	put("peak", fmt.Sprintf("%.0f%%", peak), p.fg)
	put("MEM", size(v[mMem]), m.memColor(v[mMem]))
	put("POWER", watts(v[mWatts]), m.wattColor(v[mWatts]))
	put("THREADS", strconv.Itoa(threads), p.fg)

	// CPU over the last minute, and memory below it.
	gw := m.w - 4
	m.graph(c, 2, y+2, gw, 3, hist.cpu, max(25, peak*1.1), func(level, val float64) rgb {
		return p.heat(min(1, val/100) * (0.35 + 0.65*level))
	})
	// Memory changes little, so its graph spans the minute's range, but at
	// least a tenth of the top, so that noise stays small.
	lo, hi := math.Inf(1), 0.0
	for _, x := range hist.mem {
		lo, hi = min(lo, x), max(hi, x)
	}
	span := max(hi-lo, hi/10, 1)
	base := max(0, hi-span*1.1)
	rel := make([]float64, len(hist.mem))
	for i, x := range hist.mem {
		rel[i] = x - base
	}
	m.graph(c, 2, y+5, gw, 1, rel, span*1.1, func(level, val float64) rgb { return p.magenta })

	// Traffic, then the agent's processes and ports, or the process's chain.
	in, out, read, write := r.traffic()
	x = 2 + c.text(2, y+6, "NET ", fg(p.dim))
	x += c.text(x, y+6, "↓ "+rate(in)+"  ↑ "+rate(out), fg(p.fg)) + 3
	x += c.text(x, y+6, "DISK ", fg(p.dim))
	c.text(x, y+6, "read "+rate(read)+"  write "+rate(write), fg(p.fg), m.w-2-x)
	if r.p == nil {
		a := r.a
		x = 2 + c.text(2, y+7, fmt.Sprintf("%d %s", a.procs, plural(a.procs, "process", "processes")), fg(p.dim))
		if len(a.ports) > 0 {
			x += c.text(x, y+7, "   ports ", fg(p.dim))
			c.text(x, y+7, ports(a.ports), fg(p.accent), m.w-2-x)
		}
	} else {
		var chain []string
		for q := r.p; q != nil; q = q.parent {
			chain = append([]string{q.name}, chain...)
		}
		x = 2 + c.text(2, y+7, strings.Join(chain[:len(chain)-1], " › "), fg(p.faint), m.w-20)
		if len(chain) > 1 {
			x += c.text(x, y+7, " › ", fg(p.faint))
		}
		x += c.text(x, y+7, r.p.name, fg(p.fg), m.w-2-x)
		if len(r.p.ports) > 0 {
			c.text(x+2, y+7, ports(r.p.ports), fg(p.accent), m.w-4-x)
		}
	}
}

func (r row) traffic() (in, out, read, write float64) {
	if r.p == nil {
		return r.a.in, r.a.out, r.a.read, r.a.write
	}
	return r.p.in, r.p.out, r.p.read, r.p.write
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

func (m *model) drawKeys(c *canvas, y int) {
	p := m.p
	if m.filtering || m.filter != "" {
		x := 1 + c.text(1, y, "/", fg(p.accent).strong())
		x += c.text(x, y, m.filter, fg(p.fg))
		if m.filtering && m.pulse(time.Second) > 0.5 {
			c.set(x, y, '▏', fg(p.accent))
		}
		c.right(m.w-1, y, fmt.Sprintf("%d %s", len(m.rows), plural(len(m.rows), "match", "matches")), fg(p.dim))
		return
	}
	keys := [][2]string{{"x", "end"}, {"X", "force"}, {"/", "filter"}, {"s", "sort"}, {"⇥", "view"}, {"?", "keys"}}
	if r, ok := m.current(); ok && r.p == nil {
		keys = [][2]string{{"⏎", "processes"}, {"x", "stop its processes"}, {"/", "filter"}, {"s", "sort"}, {"⇥", "view"}, {"?", "keys"}}
	}
	right := "sort " + metricNames[m.sortBy[m.view]]
	limit := m.w - runewidth.StringWidth(right) - 2
	x := 1
	for _, k := range keys {
		if x+runewidth.StringWidth(k[0]+" "+k[1]) > limit {
			break
		}
		x += c.text(x, y, k[0], fg(p.accent).strong())
		x += c.text(x, y, " "+k[1]+"  ", fg(p.dim))
	}
	c.right(m.w-1, y, right, fg(p.faint))
}

func (m *model) drawToasts(c *canvas) {
	p := m.p
	y := m.h - 2
	if m.detailHeight() > 0 {
		y = m.h - 1 - m.detailHeight() - 1
	}
	// The notices stack up from the bottom, all as wide as the widest.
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
		{"g  G", "first, last"},
		{"q", "close"},
	}
	x, y, w := m.dialog(c, m.started, 60, len(keys)+4, p.accent, "keys")
	for i, k := range keys {
		c.text(x+3, y+2+i, k[0], fg(p.accent).strong())
		c.text(x+17, y+2+i, k[1], fg(p.fg), w-20)
	}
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
