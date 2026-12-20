package anatomy

import (
	"sort"
	"strings"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// Scene is everything one picture of the overview needs.
type Scene struct {
	G     *Graph
	O     *Overview
	L     *Layout
	T     Theme
	F     *Fonts
	Unit  float64   // the width of a terminal cell in pixels
	Focus int       // the unit the keys are on, or -1
	Lit   []float64 // how lit each unit is, or nil for all
	LitE  []float64 // how lit each link is
	Dim   float64   // how much the units that are not lit step back
	// Appear and Grow are how far each unit and link has come in, while the
	// overview builds itself; nil when all are in.
	Appear, Grow []float64
	// A mode can tint boxes by a measure, write a number on each, and color
	// or widen links.
	Tint    []float64
	TintCol screen.RGB
	Badge   []string
	LinkCol map[int]screen.RGB
	LinkW   map[int]float64
	Changed []bool          // units with files changed since the baseline
	Touched map[string]bool // files changed since the baseline, by node ID
	Ghosts  [][]Pt          // links that went away, drawn for a while
	hot     int             // the most commits of any file
}

func (s *Scene) px(k float64) float64 { return s.Unit * k }

// DrawBase draws what does not move: the strata, links and boxes.
func (s *Scene) DrawBase(r *Raster) {
	t := s.T
	if s.hot == 0 {
		s.hot = 1
		for _, n := range s.G.Nodes {
			s.hot = max(s.hot, n.Churn)
		}
	}
	r.Clear(t.Bg)
	s.drawGrid(r)
	s.drawRules(r)
	for li := range s.O.Links {
		s.drawLink(r, li)
	}
	for _, g := range s.Ghosts {
		total := Length(g)
		dash := s.px(0.35)
		for d := 0.0; d < total; d += dash * 2 {
			r.Line(Part(g, d/total, min(1, (d+dash)/total)), max(1.5, s.px(0.1)), t.Role[Process], 0.8)
		}
	}
	for ui := range s.O.Units {
		s.drawUnit(r, ui)
	}
	s.drawLabels(r)
	for ui, p := range s.L.Trunk {
		if p != (Pt{}) && s.hasLinks(ui) && (s.Appear == nil || s.Appear[ui] >= 1) {
			r.Dot(p, s.px(0.2), s.T.Edge, 1)
			r.Dot(p, s.px(0.09), s.T.Bg, 1)
		}
	}
	r.Vignette(t.Bg.Mix(screen.RGB{}, 0.35), 0.18)
}

// drawGrid draws faint dots in a square grid, so space reads as a plane.
func (s *Scene) drawGrid(r *Raster) {
	step := s.px(1.6)
	for y := step / 2; y < float64(r.H()); y += step {
		for x := step / 2; x < float64(r.W()); x += step {
			r.Dot(Pt{x, y}, s.px(0.045), s.T.Fg, 0.07)
		}
	}
}

// drawRules draws a faint line over each stratum, under the links.
func (s *Scene) drawRules(r *Raster) {
	for _, b := range s.L.Bands {
		y := b.Y - s.px(0.8)
		r.Line([]Pt{{s.px(margin), y}, {s.L.W - s.px(margin), y}}, 1, s.T.Line, 0.5)
	}
}

// drawLabels names each stratum at the left of its rule, on a patch of
// background, so links that pass there run behind the name.
func (s *Scene) drawLabels(r *Raster) {
	t := s.T
	size, track := s.px(0.52), s.px(0.14)
	for _, b := range s.L.Bands {
		y := b.Y - s.px(0.8)
		w := s.F.Measure(SansMedium, size, b.Label, track)
		r.Rect(Box{s.px(margin) - s.px(0.3), y - size*0.75, w + s.px(0.6), size * 1.4}, s.px(0.2), t.Bg, 1)
		r.Text(s.F, SansMedium, size, s.px(margin), y+size*0.35, b.Label, t.Faint, 1, track)
	}
}

func (s *Scene) hasLinks(ui int) bool {
	for _, lk := range s.O.Links {
		if lk.From == ui && !lk.Back && s.O.Units[lk.To].Rank != s.O.Units[ui].Rank {
			return true
		}
	}
	return false
}

func (s *Scene) lit(ui int) float64 {
	if s.Lit == nil {
		return 1
	}
	return s.Lit[ui]
}

func (s *Scene) drawLink(r *Raster, li int) {
	t := s.T
	lk := s.O.Links[li]
	path := s.L.Paths[li]
	if len(path) < 2 {
		return
	}
	grown := 1.0
	if s.Grow != nil {
		grown = s.Grow[li]
		if grown <= 0 {
			return
		}
		path = Part(path, 0, screen.EaseOut(grown))
	}
	// Links are drawn in solid colors, so the links of one box, which share
	// a trunk and buses, do not darken where they overlap.
	col := t.Edge.Mix(t.Bg, 0.35)
	if s.O.Units[lk.From].Cycle > 0 && s.O.Units[lk.From].Cycle == s.O.Units[lk.To].Cycle {
		col = t.Cycle
	}
	if c, ok := s.LinkCol[li]; ok {
		col = c
	}
	if s.LitE != nil && li < len(s.LitE) {
		v := s.LitE[li]
		col = col.Mix(t.Bg, s.Dim*(1-v)*0.7).Mix(t.Fg.Mix(col, 0.3), v)
	}
	w := max(1.5, s.px(0.1))
	if lw, ok := s.LinkW[li]; ok {
		w = max(1.5, s.px(lw))
	}
	if lk.Back {
		// A link against the strata steps back, unless it makes a cycle.
		w = max(1.2, w*0.7)
		if s.O.Units[lk.From].Cycle == 0 || s.O.Units[lk.From].Cycle != s.O.Units[lk.To].Cycle {
			col = col.Mix(t.Bg, 0.45)
		}
	}
	if lk.Proof == Matched || lk.Back {
		// A link known by name only is dashed.
		total := Length(path)
		dash := s.px(0.45)
		for d := 0.0; d < total; d += dash * 1.8 {
			r.Line(Part(path, d/total, min(1, (d+dash)/total)), w, col, 1)
		}
	} else {
		r.Line(path, w, col, 1)
	}
	// While a link draws itself in, its head is a light, so the eye sees
	// which way it runs.
	if grown < 1 && len(path) > 0 {
		head := path[len(path)-1]
		r.Glow(head, s.px(0.7), t.Role[Entry], 0.5*(1-grown*0.6))
		r.Dot(head, s.px(0.12), t.Role[Entry].Mix(t.Fg, 0.5), 1)
		return
	}
	// A pad where the link meets the box it depends on, as on a circuit
	// board.
	if len(path) == 0 {
		return
	}
	end := path[len(path)-1]
	r.Dot(end, s.px(0.2), t.Bg, 1)
	r.Dot(end, s.px(0.2), col, 0.9)
	r.Dot(end, s.px(0.09), t.Bg, 1)
}

// dominant is the role a unit shows first.
func dominant(u *Unit) (Role, bool) {
	for _, r := range roleOrder {
		if _, ok := u.Roles[r]; ok {
			return r, true
		}
	}
	return NoRole, false
}

func (s *Scene) drawUnit(r *Raster, ui int) {
	t := s.T
	u := s.O.Units[ui]
	b := s.L.Boxes[ui]
	if b.W <= 0 {
		return
	}
	v := s.lit(ui)
	fade := 1.0
	if s.Lit != nil {
		fade = 1 - s.Dim*(1-v)
	}
	if s.Appear != nil {
		ap := screen.EaseOut(s.Appear[ui])
		if ap <= 0 {
			return
		}
		fade *= ap
		b.Y += (1 - ap) * s.px(0.8)
	}
	rad := s.px(0.35)
	if ui == s.Focus {
		// The focused box glows a little, in the color of the keys.
		for _, k := range []float64{1.2, 0.7} {
			r.Rect(Box{b.X - s.px(k*0.3), b.Y - s.px(k*0.3), b.W + s.px(k*0.6), b.H + s.px(k*0.6)}, rad+s.px(k*0.3), t.Role[Entry], 0.06*fade)
		}
	}
	// A soft shadow under the box lifts it off the plane.
	r.Rect(Box{b.X + 2, b.Y + s.px(0.25), b.W, b.H}, rad, screen.RGB{}, 0.35*fade)
	card := t.Card
	if ui == s.Focus {
		card = t.CardHi
	}
	r.Rect(b, rad, t.Bg, 1)
	r.Rect(b, rad, card, fade)
	r.Shade(Box{b.X, b.Y, b.W, b.H * 0.5}, t.Fg, 0.025*fade, 0)
	if s.Tint != nil && s.Tint[ui] > 0 {
		r.Rect(b, rad, s.TintCol, (0.05+0.4*s.Tint[ui])*fade)
	}
	border := t.Line
	ba := 0.9
	if u.Cycle > 0 {
		border, ba = t.Cycle, 0.9
	}
	if ui == s.Focus {
		border, ba = t.Role[Entry].Mix(t.Fg, 0.35), 1
	}
	r.Frame(b, rad, max(1, s.px(0.06)), border, ba*fade)
	// The role of the box, as a stripe of color along its top.
	role, has := dominant(u)
	if has {
		r.Rect(Box{b.X + rad, b.Y, b.W - 2*rad, max(2, s.px(0.1))}, 1, t.Role[role], fade)
	}
	if s.Changed != nil && s.Changed[ui] {
		// Its files changed since the baseline: a mark at the corner.
		c := Pt{b.X + b.W - s.px(0.2), b.Y + s.px(0.2)}
		r.Glow(c, s.px(0.9), t.Role[Network], 0.35*fade)
		r.Dot(c, s.px(0.22), t.Role[Network], fade)
	}
	pad := s.px(0.55)
	textW := b.W - pad*2
	nameSize := s.px(0.92)
	y := b.Y + pad + nameSize*0.8
	// Its size at the right, or the number the mode measures, when the name
	// leaves room for it.
	sz, szc := short(u.Lines), t.Dim
	if s.Badge != nil && s.Badge[ui] != "" {
		sz, szc = s.Badge[ui], s.TintCol.Mix(t.Fg, 0.3)
	}
	sw := s.F.Measure(Mono, s.px(0.66), sz, 0)
	if s.F.Measure(MonoBold, nameSize, u.Name, 0) > textW-sw-s.px(0.8) {
		if b.W < s.px(8) {
			nameSize = s.px(0.78) // a narrow box: a smaller name before an ellipsis
		}
		sz = ""
	}
	name := s.F.Fit(MonoBold, nameSize, u.Name, textW)
	r.Text(s.F, MonoBold, nameSize, b.X+pad, y, name, t.Fg, fade, 0)
	if sz != "" {
		r.Text(s.F, Mono, s.px(0.66), b.X+b.W-pad-sw, y, sz, szc, fade, 0)
	}
	// The folder, when it says more than the name.
	small := s.px(0.64)
	y += small * 1.65
	if u.Path != u.Name && !strings.HasSuffix(u.Path, "/"+u.Name) && b.H > s.px(4.6) {
		path := s.F.Fit(Mono, small, u.Path, textW)
		r.Text(s.F, Mono, small, b.X+pad, y, path, t.Faint, fade, 0)
		y += small * 1.5
	}
	// Its roles, strongest first: the two strongest with their names, the
	// rest as marks.
	x := b.X + pad
	roles := u.roleList()
	for i, rl := range roles {
		if y > b.Y+b.H-pad {
			break
		}
		col := t.Role[rl]
		r.Dot(Pt{x + s.px(0.16), y - small*0.32}, s.px(0.15), col, fade)
		x += s.px(0.48)
		if i < 2 {
			name := rl.String()
			nw := s.F.Measure(Sans, small, name, 0)
			if x+nw < b.X+b.W-pad {
				r.Text(s.F, Sans, small, x, y, name, col.Mix(t.Bg, 0.12), fade, 0)
				x += nw + s.px(0.6)
			}
		}
	}
	// Its files, along the bottom: one cell each, as wide as its share of
	// the lines, and as warm as how often it changed.
	s.drawFiles(r, u, Box{b.X + pad, b.Y + b.H - pad - s.px(0.32), b.W - pad*2, s.px(0.32)}, fade)
}

func (s *Scene) drawFiles(r *Raster, u *Unit, strip Box, fade float64) {
	type f struct {
		id           string
		lines, churn int
	}
	var files []f
	for _, m := range u.Members {
		walk(s.G, m, func(n *Node) {
			if n.Kind == File {
				files = append(files, f{n.ID, n.Lines, n.Churn})
			}
		})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].lines != files[j].lines {
			return files[i].lines > files[j].lines
		}
		return files[i].id < files[j].id
	})
	total := 0
	for _, x := range files {
		total += max(1, x.lines)
	}
	x := strip.X
	gap := max(1, s.px(0.06))
	for _, fl := range files {
		w := strip.W * float64(max(1, fl.lines)) / float64(max(1, total))
		if w-gap < 1 {
			w = gap + 1 // a file an agent touched still shows
			if !s.Touched[fl.id] {
				continue
			}
		}
		col := screen.Along(s.T.Heat, float64(fl.churn)/float64(max(1, s.hot)))
		if s.Touched[fl.id] {
			// A file changed since the baseline: lit, as the agent works.
			col = s.T.Role[Network]
			r.Glow(Pt{x + (w-gap)/2, strip.Y + strip.H/2}, s.px(0.8)+w/3, col, 0.3*fade)
		}
		r.Rect(Box{x, strip.Y, w - gap, strip.H}, 1.5, col, fade)
		x += w
	}
}
