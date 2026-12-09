package monitor

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

const (
	headerLines = 5 // title, cpu, memory, a blank line, column names
	detailLines = 8
	robot       = "\U000F06A9"
	chevronR    = ""
	chevronD    = ""
	yellow      = lipgloss.Color("3")
	magenta     = lipgloss.Color("5")
)

// cols says which columns fit: the graph, then network and disk.
func (m *model) cols() (spark, io bool) {
	return m.w >= 56, m.w >= 44
}

func (m *model) rightWidth() int {
	spark, io := m.cols()
	w := 14 // cpu and memory
	if io {
		w += 14
	}
	if spark {
		w += 9
	}
	return w + 1
}

func (m *model) detailHeight() int {
	if m.h >= 24 {
		return detailLines
	}
	return 0
}

func (m *model) listHeight() int {
	return max(1, m.h-headerLines-m.detailHeight()-1)
}

func (m *model) View() string {
	if m.w == 0 {
		return ""
	}
	dim := lipgloss.NewStyle().Foreground(m.th.Dim)
	if m.snap == nil {
		return "\n " + dim.Render("Reading processes…")
	}
	lines := []string{m.title(), m.cpuLine(), m.memLine(), "", m.columns()}
	list := m.listHeight()
	switch {
	case m.help:
		lines = append(lines, m.helpLines()...)
	case len(m.rows) == 0:
		lines = append(lines, " "+dim.Render("No agents run in Rex."), " "+dim.Render("Start Claude Code, Codex or another agent in a pane."))
	default:
		for i := m.top; i < m.top+list && i < len(m.rows); i++ {
			lines = append(lines, m.renderRow(i))
		}
	}
	for len(lines) < headerLines+list {
		lines = append(lines, "")
	}
	lines = append(lines[:headerLines+list], m.detail()...)
	lines = append(lines, m.bottom())
	return strings.Join(lines, "\n")
}

func (m *model) title() string {
	working := 0
	for _, a := range m.snap.agents {
		if a.state == "working" {
			working++
		}
	}
	left := lipgloss.NewStyle().Foreground(m.th.Accent).Bold(true).Render(" " + robot + " Agents")
	right := fmt.Sprintf("%d agents · %d working ", len(m.snap.agents), working)
	return spread(left, lipgloss.NewStyle().Foreground(m.th.Dim).Render(right), m.w)
}

func (m *model) cpuLine() string {
	value := fmt.Sprintf(" %3.0f%% of %d cores ", m.snap.cpu*100, m.snap.cores)
	w := max(4, m.w-5-runewidth.StringWidth(value))
	return " " + lipgloss.NewStyle().Foreground(m.th.Dim).Render("CPU ") + m.spark(m.snap.cpuHist, 1, w, false) + value
}

func (m *model) memLine() string {
	used, total := float64(m.snap.memUsed), float64(max(1, m.snap.memTotal))
	value := fmt.Sprintf(" %s of %s ", size(used), size(total))
	w := max(4, m.w-5-runewidth.StringWidth(value))
	share := used / total
	full := int(math.Round(share * float64(w)))
	color := m.th.Green
	if share >= 0.9 {
		color = m.th.Red
	} else if share >= 0.75 {
		color = yellow
	}
	bar := lipgloss.NewStyle().Foreground(color).Render(strings.Repeat("━", full)) +
		lipgloss.NewStyle().Foreground(m.th.Dim).Render(strings.Repeat("─", w-full))
	return " " + lipgloss.NewStyle().Foreground(m.th.Dim).Render("MEM ") + bar + value
}

func (m *model) columns() string {
	spark, io := m.cols()
	right := ""
	if spark {
		right += strings.Repeat(" ", 9)
	}
	right += fmt.Sprintf("%6s %6s", "CPU", "MEM")
	if io {
		right += fmt.Sprintf(" %6s %6s", "NET/s", "DISK/s")
	}
	names := []string{"CPU", "MEM", "NET/s", "DISK/s"}
	right = strings.Replace(right, names[m.sortBy]+" ", names[m.sortBy]+"▾", 1)
	if !strings.Contains(right, "▾") {
		right = strings.TrimSuffix(right, names[m.sortBy]) + names[m.sortBy] + "▾"
	}
	style := lipgloss.NewStyle().Foreground(m.th.Dim)
	return spread(style.Render("   AGENT"), style.Render(right+" "), m.w)
}

func (m *model) renderRow(i int) string {
	r := m.rows[i]
	sel := i == m.cursor
	paint := func(fg lipgloss.TerminalColor) lipgloss.Style {
		s := lipgloss.NewStyle().Foreground(fg)
		if sel {
			s = s.Background(m.th.Cursor)
		}
		return s
	}
	text := lipgloss.NoColor{}
	var left string
	var cpu, read, write, in, out float64
	var mem uint64
	var hist []float64
	if r.p == nil {
		a := r.a
		chev := chevronR
		if m.open[a.key] {
			chev = chevronD
		}
		dot, color := "○", m.th.Dim
		switch a.state {
		case "working":
			dot, color = "●", m.th.Green
		case "blocked":
			dot, color = "●", yellow
		case "error":
			dot, color = "●", m.th.Red
		}
		left = paint(m.th.Dim).Render(" "+chev+" ") + paint(color).Render(dot+" ") +
			paint(text).Bold(true).Render(a.app) + paint(text).Render(" ") + paint(m.th.Dim).Render(a.folder)
		cpu, mem, read, write, in, out, hist = a.cpu, a.mem, a.read, a.write, a.in, a.out, a.cpuHist
	} else {
		p := r.p
		left = paint(m.th.Dim).Render("     "+r.prefix) + paint(text).Render(p.name)
		if len(p.ports) > 0 {
			left += paint(m.th.Accent).Render(" " + ports(p.ports))
		}
		cpu, mem, read, write, in, out = p.cpu, p.mem, p.read, p.write, p.in, p.out
	}

	spark, io := m.cols()
	right := ""
	// Processes have no graph, so their names can use its columns.
	if spark && r.p == nil {
		right += m.spark(hist, 100, 8, sel) + paint(text).Render(" ")
	}
	right += m.num(fmt.Sprintf("%.1f%%", cpu), cpu, m.cpuColor(cpu), sel) + paint(text).Render(" ")
	right += m.num(size(float64(mem)), float64(mem), nil, sel)
	if io {
		right += paint(text).Render(" ") + m.num(size(in+out), in+out, nil, sel)
		right += paint(text).Render(" ") + m.num(size(read+write), read+write, nil, sel)
	}
	right += paint(text).Render(" ")

	room := m.w - lipgloss.Width(right) - 1
	if lipgloss.Width(left) > room {
		left = cut(left, room)
	}
	gap := max(0, room-lipgloss.Width(left)) + 1
	return left + paint(text).Render(strings.Repeat(" ", gap)) + right
}

// num shows a value six columns wide, dim when it is zero.
func (m *model) num(s string, v float64, color lipgloss.TerminalColor, sel bool) string {
	st := lipgloss.NewStyle()
	if sel {
		st = st.Background(m.th.Cursor)
	}
	if v < 0.05 {
		return st.Foreground(m.th.Dim).Render(fmt.Sprintf("%6s", "·"))
	}
	if color != nil {
		st = st.Foreground(color)
	}
	return st.Render(fmt.Sprintf("%6s", s))
}

func (m *model) cpuColor(cpu float64) lipgloss.TerminalColor {
	switch {
	case cpu >= 80:
		return m.th.Red
	case cpu >= 30:
		return yellow
	}
	return nil
}

// spark draws the newest values as bars, w columns wide. top is the value of a
// full bar; a bigger value raises it.
func (m *model) spark(vals []float64, top float64, w int, sel bool) string {
	bars := []rune("▁▂▃▄▅▆▇█")
	if len(vals) > w {
		vals = vals[len(vals)-w:]
	}
	for _, v := range vals {
		top = max(top, v)
	}
	var b strings.Builder
	st := lipgloss.NewStyle()
	if sel {
		st = st.Background(m.th.Cursor)
	}
	b.WriteString(st.Render(strings.Repeat(" ", w-len(vals))))
	for _, v := range vals {
		share := v / top
		i := min(len(bars)-1, int(share*float64(len(bars))))
		color := lipgloss.TerminalColor(m.th.Green)
		switch {
		case v <= 0:
			color = m.th.Dim
		case share >= 0.8:
			color = m.th.Red
		case share >= 0.3:
			color = yellow
		}
		b.WriteString(st.Foreground(color).Render(string(bars[i])))
	}
	return b.String()
}

// braille draws an area graph h rows high and w columns wide. Each column
// holds two samples, the newest at the right. Rows are listed top first.
func braille(vals []float64, top float64, w, h int) []string {
	n := 2 * w
	if len(vals) > n {
		vals = vals[len(vals)-n:]
	}
	levels := make([]int, n)
	for i := range levels {
		levels[i] = -1 // no sample yet
	}
	for i, v := range vals {
		l := int(math.Round(v / top * float64(4*h)))
		if v > 0 {
			l = max(l, 1)
		}
		levels[n-len(vals)+i] = min(l, 4*h)
	}
	left := [4]rune{0x01, 0x02, 0x04, 0x40}
	right := [4]rune{0x08, 0x10, 0x20, 0x80}
	rows := make([]string, h)
	for r := range h {
		var b strings.Builder
		for c := range w {
			bits := rune(0)
			for k := range 4 {
				height := (h-1-r)*4 + (4 - k)
				if levels[2*c] >= height {
					bits |= left[k]
				}
				if levels[2*c+1] >= height {
					bits |= right[k]
				}
			}
			b.WriteRune(0x2800 + bits)
		}
		rows[r] = b.String()
	}
	return rows
}

func (m *model) detail() []string {
	if m.detailHeight() == 0 {
		return nil
	}
	dim := lipgloss.NewStyle().Foreground(m.th.Dim)
	r, ok := m.current()
	if !ok {
		return make([]string, detailLines)
	}
	a := r.a
	name := " " + a.app + " · " + a.folder
	if a.session != "" {
		name += " · " + a.session
	}
	state := a.state
	if state == "" {
		state = "running"
	}
	head := lipgloss.NewStyle().Bold(true).Render(cut(name, m.w-len(state)-6)) + " "
	line := dim.Render(strings.Repeat("─", max(1, m.w-lipgloss.Width(head)-len(state)-2)))
	lines := []string{head + line + " " + dim.Render(state)}

	gw := max(4, m.w-17)
	label := func(s string, first bool) string {
		if first {
			return " " + dim.Render(s) + " "
		}
		return "     "
	}
	// The graph's top is the peak, so a quiet agent's graph still shows.
	peak := 0.0
	for _, v := range a.cpuHist {
		peak = max(peak, v)
	}
	top := max(10, peak)
	cpuColors := []lipgloss.TerminalColor{m.th.Red, yellow, m.th.Green}
	values := []string{fmt.Sprintf("%.1f%%", a.cpu), "peak " + fmt.Sprintf("%.0f%%", peak), ""}
	for i, row := range braille(a.cpuHist, top, gw, 3) {
		lines = append(lines, label("CPU", i == 0)+lipgloss.NewStyle().Foreground(cpuColors[i]).Render(row)+dim.Render(fmt.Sprintf(" %10s", values[i])))
	}
	memTop := 1.0
	for _, v := range a.memHist {
		memTop = max(memTop, v*1.1)
	}
	values = []string{size(float64(a.mem)), ""}
	for i, row := range braille(a.memHist, memTop, gw, 2) {
		lines = append(lines, label("MEM", i == 0)+lipgloss.NewStyle().Foreground(magenta).Render(row)+dim.Render(fmt.Sprintf(" %10s", values[i])))
	}
	lines = append(lines, " "+dim.Render("NET ")+fmt.Sprintf("↓ %s/s  ↑ %s/s", size(a.in), size(a.out))+
		"   "+dim.Render("DISK ")+fmt.Sprintf("r %s/s  w %s/s", size(a.read), size(a.write)))
	if len(a.ports) > 0 {
		lines = append(lines, " "+dim.Render("PORT ")+lipgloss.NewStyle().Foreground(m.th.Accent).Render(ports(a.ports)))
	} else {
		lines = append(lines, " "+dim.Render("PORT none"))
	}
	return lines
}

func (m *model) bottom() string {
	dim := lipgloss.NewStyle().Foreground(m.th.Dim)
	left := dim.Render(" ? keys")
	if m.snap != nil && m.snap.err != nil {
		left = lipgloss.NewStyle().Foreground(m.th.Red).Render(" " + cut(m.snap.err.Error(), m.w-16))
	}
	return spread(left, dim.Render("sort "+sorts[m.sortBy]+" "), m.w)
}

func (m *model) helpLines() []string {
	keys := [][2]string{
		{"j k", "move"},
		{"l enter", "show the agent's processes"},
		{"h", "hide them"},
		{"s", "sort by cpu, memory, network or disk"},
		{"g G", "first, last"},
		{"q", "close"},
	}
	var out []string
	for _, k := range keys {
		out = append(out, "   "+lipgloss.NewStyle().Foreground(m.th.Accent).Render(fmt.Sprintf("%-9s", k[0]))+k[1])
	}
	return out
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

func ports(list []int) string {
	var out []string
	seen := map[int]bool{}
	for _, p := range list {
		if !seen[p] {
			seen[p] = true
			out = append(out, fmt.Sprintf(":%d", p))
		}
	}
	return strings.Join(out, " ")
}

// spread puts left at the start of a line w wide and right at its end.
func spread(left, right string, w int) string {
	return left + strings.Repeat(" ", max(1, w-lipgloss.Width(left)-lipgloss.Width(right))) + right
}

// cut shortens styled text to w columns.
func cut(s string, w int) string {
	if w <= 1 {
		return ""
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(w-1).Render(s) + "…"
}
