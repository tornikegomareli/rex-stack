package anatomy

import (
	"fmt"
	"image"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// The modes: each answers one question on the same layout, so the picture
// keeps its places when the question changes.
const (
	mArch = iota
	mImpact
	mFlow
	mHot
	mComplex
	mCouple
	mHealth
	mLive
	mEvolve
	nModes
)

var modeNames = [nModes]string{"Architecture", "Impact", "Flow", "Hotspots", "Complexity", "Coupling", "Health", "Live", "Evolution"}

// modeQuestion is the question each mode answers, shown under the tabs.
var modeQuestion = [nModes]string{
	"How is this system organized?",
	"What could a change here reach?",
	"What happens when this runs?",
	"Where does the code change most?",
	"Where is it hard to follow?",
	"What is tied to what, and how tightly?",
	"What deserves a look?",
	"What is the agent changing now?",
	"How did the architecture grow?",
}

func (v *view) setMode(m int) {
	m = (m + nModes) % nModes
	if m == v.mode {
		return
	}
	v.mode = m
	v.worldDirty = true
	switch m {
	case mFlow:
		v.startFlow("")
	case mEvolve:
		v.startEvolution()
	case mHealth:
		// Findings are about modules, so Health shows the top level.
		if len(v.crumbs) > 0 {
			v.crumbs = nil
			v.switchLevel("")
		}
		if v.findings == nil {
			v.findings = Findings(v.g, v.o)
		}
		v.pickFinding(v.fsel)
		v.say(fmt.Sprintf("%d findings", len(v.findings)))
	}
}

// reach is the units a unit reaches by following links: down, what it needs,
// or up, what needs it.
func (v *view) reach(from int, up bool) map[int]int {
	seen := map[int]int{from: 0}
	queue := []int{from}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, lk := range v.o.Links {
			a, b := lk.From, lk.To
			if up {
				a, b = b, a
			}
			if a == u {
				if _, ok := seen[b]; !ok {
					seen[b] = seen[u] + 1
					queue = append(queue, b)
				}
			}
		}
	}
	delete(seen, from)
	return seen
}

// modeTarget is how lit units and links are in the current mode.
func (v *view) modeTarget() ([]float64, []float64) {
	units := make([]float64, len(v.o.Units))
	links := make([]float64, len(v.o.Links))
	all := func() {
		for i := range units {
			units[i] = 1
		}
		for i := range links {
			links[i] = 1
		}
	}
	switch v.mode {
	case mImpact:
		if v.focus < 0 {
			all()
			break
		}
		units[v.focus] = 1
		up, down := v.reach(v.focus, true), v.reach(v.focus, false)
		for u := range up {
			units[u] = 1
		}
		for u := range down {
			units[u] = 1
		}
		for li, lk := range v.o.Links {
			_, fu := up[lk.From]
			_, tu := up[lk.To]
			_, fd := down[lk.From]
			_, td := down[lk.To]
			if (fu || lk.From == v.focus) && (tu || lk.To == v.focus) || (fd || lk.From == v.focus) && (td || lk.To == v.focus) {
				links[li] = 1
			}
		}
	case mFlow:
		at := int(v.stepAt)
		for i, st := range v.steps {
			if i > at {
				break
			}
			a, b := v.o.UnitOf(v.g, st.From), v.o.UnitOf(v.g, st.To)
			if a >= 0 {
				units[a] = 1
			}
			if b >= 0 {
				units[b] = 1
			}
			if li := v.linkOf(a, b); li >= 0 {
				links[li] = 1
			}
		}
		if len(v.steps) == 0 && v.focus >= 0 {
			units[v.focus] = 1
		}
	case mHealth:
		if v.fsel < len(v.findings) {
			f := v.findings[v.fsel]
			for _, u := range f.Units {
				units[u] = 1
			}
			for _, li := range f.Links {
				links[li] = 1
			}
		}
	case mHot, mComplex, mCouple:
		all()
	case mEvolve:
		v.evolveTarget(units, links)
	case mLive:
		all()
		if len(v.changed) > 0 {
			// The changed modules, and dimmer what could feel the change:
			// the modules that use them.
			reach := v.changeReach()
			for i := range units {
				units[i] = 0.22
				if _, ok := reach[i]; ok {
					units[i] = 0.6
				}
			}
			for u := range v.changed {
				units[u] = 1
			}
			for li, lk := range v.o.Links {
				links[li] = math.Min(units[lk.From], units[lk.To])
			}
		}
	default:
		units, links = v.litTarget()
		if v.answer != nil {
			v.answerTarget(units, links)
		}
	}
	return units, links
}

func (v *view) linkOf(a, b int) int {
	for li, lk := range v.o.Links {
		if lk.From == a && lk.To == b {
			return li
		}
	}
	return -1
}

// dress sets the mode's tints, numbers and link colors on the scene.
func (v *view) dress() {
	s, t := v.scene, v.theme
	s.Tint, s.Badge, s.LinkCol, s.LinkW = nil, nil, nil, nil
	n := len(v.o.Units)
	switch v.mode {
	case mImpact:
		if v.focus < 0 {
			return
		}
		up, down := v.reach(v.focus, true), v.reach(v.focus, false)
		s.LinkCol = map[int]screen.RGB{}
		s.Badge = make([]string, n)
		s.TintCol = t.Role[Entry]
		s.Tint = make([]float64, n)
		for u, d := range up {
			s.Badge[u] = fmt.Sprintf("↑%d", d)
			s.Tint[u] = 0.5 / float64(d)
		}
		for u, d := range down {
			s.Badge[u] = fmt.Sprintf("↓%d", d)
		}
		for li, lk := range v.o.Links {
			if _, ok := up[lk.From]; ok || lk.From == v.focus {
				if _, ok := up[lk.To]; ok || lk.To == v.focus {
					s.LinkCol[li] = t.Role[Entry]
				}
			}
			if _, ok := down[lk.To]; ok {
				if _, ok := down[lk.From]; ok || lk.From == v.focus {
					s.LinkCol[li] = t.Role[Network]
				}
			}
		}
	case mHot:
		s.Tint, s.Badge, s.TintCol = make([]float64, n), make([]string, n), t.Heat[3]
		most := 1
		for _, u := range v.o.Units {
			most = max(most, u.Churn)
		}
		for i, u := range v.o.Units {
			s.Tint[i] = math.Sqrt(float64(u.Churn) / float64(most))
			s.Badge[i] = fmt.Sprintf("%d×", u.Churn)
		}
	case mComplex:
		s.Tint, s.Badge, s.TintCol = make([]float64, n), make([]string, n), t.Role[State]
		most := 0.0
		dens := make([]float64, n)
		for i, u := range v.o.Units {
			dens[i] = float64(u.Complex) / float64(max(50, u.Lines))
			most = max(most, dens[i])
		}
		for i, u := range v.o.Units {
			if most > 0 {
				s.Tint[i] = dens[i] / most
			}
			s.Badge[i] = fmt.Sprintf("%.0f/100", dens[i]*100)
			_ = u
		}
	case mCouple:
		s.LinkW, s.LinkCol = map[int]float64{}, map[int]screen.RGB{}
		most := 1
		for _, lk := range v.o.Links {
			most = max(most, lk.Count)
		}
		for li, lk := range v.o.Links {
			f := math.Log1p(float64(lk.Count)) / math.Log1p(float64(most))
			s.LinkW[li] = 0.06 + 0.34*f
			s.LinkCol[li] = t.Edge.Mix(t.Role[UI], f*0.85)
		}
		s.Badge = make([]string, n)
		for i := range v.o.Units {
			ca, ce := v.fan(i)
			if ca+ce > 0 {
				s.Badge[i] = fmt.Sprintf("in %d out %d", ca, ce)
			}
		}
	case mEvolve:
		v.evolveDress()
	case mLive:
		s.Tint, s.TintCol = make([]float64, n), t.Role[Network]
		for u, at := range v.changed {
			s.Tint[u] = 1 - 0.7*screen.Since(at, time.Now(), 20*time.Second)
		}
		s.Badge = make([]string, n)
		for u, d := range v.changeReach() {
			s.Badge[u] = fmt.Sprintf("↑%d", d)
		}
		s.LinkCol = map[int]screen.RGB{}
		for li := range v.newLinks {
			s.LinkCol[li] = t.Role[Decode]
		}
	}
}

// changeReach is the units that use a changed unit, directly or through
// others, with the fewest steps to one, and not changed themselves.
func (v *view) changeReach() map[int]int {
	out := map[int]int{}
	for u := range v.changed {
		for w, d := range v.reach(u, true) {
			if _, changed := v.changed[w]; changed {
				continue
			}
			if old, ok := out[w]; !ok || d < old {
				out[w] = d
			}
		}
	}
	return out
}

// fan is how many units use a unit, and how many it uses.
func (v *view) fan(u int) (in, out int) {
	for _, lk := range v.o.Links {
		if lk.To == u {
			in++
		}
		if lk.From == u {
			out++
		}
	}
	return in, out
}

// startFlow traces from fn, or from the focused unit's best start.
func (v *view) startFlow(fn string) {
	if fn == "" && v.focus >= 0 {
		fn = StoryStart(v.g, v.o, v.focus)
	}
	v.flowFrom = fn
	v.steps = nil
	if fn != "" {
		v.steps = Trace(v.g, fn, 7, 48)
	}
	v.stepAt, v.playing = 0, true
	v.stepClock = time.Now()
	v.worldDirty = true
}

// advanceFlow moves the path along while it plays: each call takes a moment,
// longer when it crosses to another unit.
func (v *view) advanceFlow(now time.Time) {
	if v.mode != mFlow || !v.playing || len(v.steps) == 0 {
		v.stepClock = now
		return
	}
	dt := now.Sub(v.stepClock).Seconds()
	v.stepClock = now
	cur := min(len(v.steps)-1, int(v.stepAt))
	st := v.steps[cur]
	dur := 0.45
	if v.o.UnitOf(v.g, st.From) != v.o.UnitOf(v.g, st.To) {
		dur = 1.1
	}
	before := int(v.stepAt)
	v.stepAt += dt * v.speed / dur
	if v.stepAt >= float64(len(v.steps)) {
		v.stepAt = float64(len(v.steps)) - 0.001
		v.playing = false
	}
	if int(v.stepAt) != before {
		v.worldDirty = true
	}
}

// packet draws the call the flow is on: a light that travels the link from
// the calling unit to the called one, or a ring inside a unit for a call
// that stays there.
func (v *view) packet(camY float64) []image.Rectangle {
	if v.mode != mFlow || len(v.steps) == 0 {
		return nil
	}
	cur := min(len(v.steps)-1, int(v.stepAt))
	f := v.stepAt - float64(cur)
	st := v.steps[cur]
	a, b := v.o.UnitOf(v.g, st.From), v.o.UnitOf(v.g, st.To)
	col := v.theme.Role[Entry]
	if to := v.g.Nodes[st.To]; to != nil {
		for _, r := range roleOrder {
			if _, ok := to.Roles[r]; ok && r != Entry {
				col = v.theme.Role[r]
				break
			}
		}
	}
	var marks []image.Rectangle
	if li := v.linkOf(a, b); li >= 0 {
		path := v.lay.Paths[li]
		e := screen.EaseOut(f)
		for k := 0; k < 6; k++ {
			p, _ := Along(path, e-float64(k)*0.025)
			p.Y -= camY
			rad := v.unit * (0.9 - float64(k)*0.12)
			v.frame.Glow(p, rad, col, 0.5-float64(k)*0.07)
			marks = append(marks, rectAround(p, rad))
		}
		p, _ := Along(path, e)
		p.Y -= camY
		v.frame.Dot(p, v.unit*0.2, col.Mix(v.theme.Fg, 0.5), 1)
		// The data the call carries rides beside the light: what goes in
		// and what comes back.
		if len(st.Carries) > 0 {
			label := strings.Join(st.Carries, "  ")
			size := v.unit * 0.62
			w := v.fonts.Measure(Mono, size, label, 0)
			at := Pt{p.X + v.unit*0.6, p.Y - v.unit*0.35}
			if at.X+w > float64(v.frame.W())-4 {
				at.X = p.X - v.unit*0.6 - w
			}
			box := Box{at.X - v.unit*0.25, at.Y - size*0.95, w + v.unit*0.5, size * 1.35}
			v.frame.Rect(box, v.unit*0.2, v.theme.Bg, 0.85)
			v.frame.Text(v.fonts, Mono, size, at.X, at.Y, label, col.Mix(v.theme.Fg, 0.4), 1, 0)
			marks = append(marks, image.Rect(int(box.X)-1, int(box.Y)-1, int(box.X+box.W)+2, int(box.Y+box.H)+2))
		}
		return marks
	}
	if b < 0 {
		return nil
	}
	box := v.lay.Boxes[b]
	c := box.Center()
	c.Y -= camY
	rad := v.unit * (0.6 + 1.6*f)
	v.frame.Glow(c, rad, col, 0.45*(1-f))
	return append(marks, rectAround(c, rad))
}

// drawModeInspector writes the text for a mode other than Architecture. It
// returns false when the mode has none of its own.
func (v *view) drawModeInspector(c *screen.Canvas, r screen.Rect) bool {
	p, t := v.p, v.theme
	y := r.Y + 1
	line := func(x int, s string, st screen.Style) int { return c.Text(x, y, s, st, r.X+r.W-x) }
	switch v.mode {
	case mImpact:
		if v.focus < 0 {
			return false
		}
		u := v.o.Units[v.focus]
		up, down := v.reach(v.focus, true), v.reach(v.focus, false)
		x := line(r.X, u.Name, screen.Fg(p.Fg).Strong())
		line(r.X+x+2, fmt.Sprintf("reaches %d of %d modules", len(up), len(v.o.Units)-1), screen.Fg(p.Dim))
		y++
		names := func(m map[int]int) string {
			ids := make([]int, 0, len(m))
			for u := range m {
				ids = append(ids, u)
			}
			sort.Slice(ids, func(i, j int) bool { return m[ids[i]] < m[ids[j]] || m[ids[i]] == m[ids[j]] && ids[i] < ids[j] })
			var out []string
			for _, u := range ids {
				out = append(out, v.o.Units[u].Name)
			}
			return strings.Join(out, ", ")
		}
		x = line(r.X, "↑ a change here reaches ", screen.Fg(t.Role[Entry]))
		if len(up) == 0 {
			line(r.X+x, "nothing: no module uses it", screen.Fg(p.Faint))
		} else {
			c.Text(r.X+x, y, names(up), screen.Fg(p.Fg), r.W-x)
		}
		y++
		x = line(r.X, "↓ it needs ", screen.Fg(t.Role[Network]))
		if len(down) == 0 {
			line(r.X+x, "nothing in the repository", screen.Fg(p.Faint))
		} else {
			c.Text(r.X+x, y, names(down), screen.Fg(p.Fg), r.W-x)
		}
		y++
		line(r.X, "Numbers on the boxes are steps away. From imports, calls and type uses.", screen.Fg(p.Faint))
	case mFlow:
		if len(v.steps) == 0 {
			line(r.X, "No calls to follow from here. Move to another module, then press enter.", screen.Fg(p.Faint))
			return true
		}
		start := v.g.Nodes[v.flowFrom]
		state := "playing"
		if !v.playing {
			state = "paused"
		}
		count := fmt.Sprintf("%d/%d  %s  %.1f×", int(v.stepAt)+1, len(v.steps), state, v.speed)
		if len(count)+len(start.Name)+14 > r.W {
			count = fmt.Sprintf("%d/%d", int(v.stepAt)+1, len(v.steps))
		}
		room := r.W - len(count) - 2
		x := c.Text(r.X, y, "When ", screen.Fg(p.Dim), room)
		x += c.Text(r.X+x, y, start.Name, screen.Fg(p.Fg).Strong(), room-x)
		c.Text(r.X+x, y, " runs", screen.Fg(p.Dim), room-x)
		c.Right(r.X+r.W, y, count, screen.Fg(p.Faint))
		y++
		cur := min(len(v.steps)-1, int(v.stepAt))
		first := max(0, min(cur-2, len(v.steps)-(r.H-3)))
		for i := first; i < len(v.steps) && y < r.Y+r.H-1; i++ {
			st := v.steps[i]
			col, mark := p.Faint, " "
			if i == cur {
				col, mark = p.Fg, "▸"
			} else if i < cur {
				col = p.Dim
			}
			to := v.g.Nodes[st.To]
			s := fmt.Sprintf("%s%s%s", mark, strings.Repeat(" ", min(st.Depth, 6)), to.Name)
			x := line(r.X, s, screen.Fg(col))
			where := fmt.Sprintf("%s:%d", st.At.Path, st.At.Line)
			if len(st.Carries) > 0 {
				where = strings.Join(st.Carries, " ") + "  " + where
			}
			if st.Proof == Matched {
				where = "by name  " + where
			}
			if x+len(where)+3 < r.W {
				c.Right(r.X+r.W, y, where, screen.Fg(p.Faint))
			}
			y++
		}
		c.Text(r.X, r.Y+r.H-1, "A static path from the calls in the source, not a record of a run.", screen.Fg(p.Faint), r.W)
	case mHot, mComplex:
		if v.focus < 0 {
			return false
		}
		u := v.o.Units[v.focus]
		x := line(r.X, u.Name, screen.Fg(p.Fg).Strong())
		var list []*Node
		for _, m := range u.Members {
			walk(v.g, m, func(n *Node) {
				if (v.mode == mHot && n.Kind == File && n.Churn > 0) || (v.mode == mComplex && n.Kind == Func) {
					list = append(list, n)
				}
			})
		}
		if v.mode == mHot {
			line(r.X+x+2, fmt.Sprintf("changed in %d commits this year", u.Churn), screen.Fg(p.Dim))
			sort.Slice(list, func(i, j int) bool { return list[i].Churn > list[j].Churn })
		} else {
			line(r.X+x+2, fmt.Sprintf("%d branches in %s lines", u.Complex, short(u.Lines)), screen.Fg(p.Dim))
			sort.Slice(list, func(i, j int) bool { return list[i].Complexity > list[j].Complexity })
		}
		y++
		for _, n := range list {
			if y >= r.Y+r.H {
				break
			}
			val := fmt.Sprintf("%d commits", n.Churn)
			where := n.Path
			if v.mode == mComplex {
				val = fmt.Sprintf("%d branches", n.Complexity)
				where = fmt.Sprintf("%s:%d", n.Path, n.Line)
			}
			x := line(r.X, val, screen.Fg(v.scene.TintCol))
			x = max(x, 13)
			x += line(r.X+x, n.Name, screen.Fg(p.Fg))
			if x+len(where)+3 < r.W {
				c.Right(r.X+r.W, y, where, screen.Fg(p.Faint))
			}
			y++
		}
	case mCouple:
		if v.focus < 0 {
			return false
		}
		u := v.o.Units[v.focus]
		in, out := v.fan(v.focus)
		x := line(r.X, u.Name, screen.Fg(p.Fg).Strong())
		inst := 0.0
		if in+out > 0 {
			inst = float64(out) / float64(in+out)
		}
		line(r.X+x+2, fmt.Sprintf("used by %d  uses %d  instability %.2f", in, out, inst), screen.Fg(p.Dim))
		y++
		type tie struct {
			name  string
			count int
			at    Ref
			dir   string
		}
		var ties []tie
		for _, lk := range v.o.Links {
			var at Ref
			if len(lk.Refs) > 0 {
				at = lk.Refs[0]
			}
			if lk.From == v.focus {
				ties = append(ties, tie{v.o.Units[lk.To].Name, lk.Count, at, "→"})
			}
			if lk.To == v.focus {
				ties = append(ties, tie{v.o.Units[lk.From].Name, lk.Count, at, "←"})
			}
		}
		sort.Slice(ties, func(i, j int) bool { return ties[i].count > ties[j].count })
		for _, tt := range ties {
			if y >= r.Y+r.H-1 {
				break
			}
			x := line(r.X, fmt.Sprintf("%s %-14s", tt.dir, tt.name), screen.Fg(p.Fg))
			x += line(r.X+x, fmt.Sprintf(" %d uses", tt.count), screen.Fg(t.Role[UI]))
			where := fmt.Sprintf("%s:%d", tt.at.Path, tt.at.Line)
			if x+len(where)+3 < r.W {
				c.Right(r.X+r.W, y, where, screen.Fg(p.Faint))
			}
			y++
		}
		c.Text(r.X, r.Y+r.H-1, "Instability is uses / (uses + used by): 0 is depended on, 1 depends.", screen.Fg(p.Faint), r.W)
	case mHealth:
		if len(v.findings) == 0 {
			line(r.X, "Nothing found: no cycles, hubs, outsized modules, hotspots or unused code.", screen.Fg(p.Dim))
			return true
		}
		f := v.findings[v.fsel]
		count := fmt.Sprintf("%d/%d", v.fsel+1, len(v.findings))
		x := line(r.X, kindMark(f.Kind), screen.Fg(t.Cycle))
		c.Text(r.X+x+2, y, f.Title, screen.Fg(p.Fg).Strong(), r.W-x-2-len(count)-2)
		c.Right(r.X+r.W, y, count, screen.Fg(p.Faint))
		y++
		for _, ln := range wrapText(f.Detail, r.W) {
			if y >= r.Y+r.H-4 {
				break
			}
			line(r.X, ln, screen.Fg(p.Dim))
			y++
		}
		if f.At.Path != "" {
			line(r.X, fmt.Sprintf("see %s:%d", f.At.Path, f.At.Line), screen.Fg(p.Faint))
			y++
		}
		y++
		for i := v.fsel + 1; i < len(v.findings) && y < r.Y+r.H; i++ {
			g := v.findings[i]
			x := line(r.X, kindMark(g.Kind), screen.Fg(p.Faint))
			line(r.X+max(x+2, 10), g.Title, screen.Fg(p.Dim))
			y++
		}
	case mLive:
		v.drawLive(c, r)
	case mEvolve:
		v.drawEvolution(c, r)
	default:
		return false
	}
	return true
}

func (v *view) pickFinding(i int) {
	if len(v.findings) == 0 {
		return
	}
	v.fsel = max(0, min(len(v.findings)-1, i))
	if f := v.findings[v.fsel]; len(f.Units) > 0 {
		v.setFocus(f.Units[0])
	}
	v.worldDirty = true
}

// wrapText breaks s into lines of at most w columns.
func wrapText(s string, w int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		if line != "" && len(line)+1+len(word) > w {
			out = append(out, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}
