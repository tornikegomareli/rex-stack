package anatomy

import (
	"math"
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
	Unit  float64         // the width of a terminal cell in pixels
	Focus int             // the unit the keys are on, or -1
	Lit   map[int]float64 // units to light up, and how much
	LitE  map[int]float64 // links to light up
	Dim   float64         // how much the units that are not lit step back
	hot   int             // the most commits of any file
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
	s.drawBands(r)
	for li := range s.O.Links {
		s.drawLink(r, li)
	}
	for ui := range s.O.Units {
		s.drawUnit(r, ui)
	}
	for ui, p := range s.L.Trunk {
		if p != (Pt{}) && s.hasLinks(ui) {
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

func (s *Scene) drawBands(r *Raster) {
	t := s.T
	for _, b := range s.L.Bands {
		y := b.Y - s.px(0.6)
		x := s.px(margin)
		w := r.Text(s.F, SansMedium, s.px(0.54), x, y, b.Label, t.Faint, 1, s.px(0.14))
		r.Line([]Pt{{x + w + s.px(0.7), y - s.px(0.2)}, {s.L.W - s.px(margin), y - s.px(0.2)}}, 1, t.Line, 0.6)
	}
}

func (s *Scene) hasLinks(ui int) bool {
	for _, lk := range s.O.Links {
		if lk.From == ui && s.O.Units[lk.To].Rank != s.O.Units[ui].Rank {
			return true
		}
	}
	return false
}

// weight is how wide a link is drawn, from the number of calls and
// references across it.
func weight(count int, unit float64) float64 {
	return unit * (0.06 + 0.07*math.Log1p(float64(count)))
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
	// Links are drawn in solid colors, so the links of one box, which share
	// a trunk and buses, do not darken where they overlap.
	col := t.Edge.Mix(t.Bg, 0.35)
	if s.O.Units[lk.From].Cycle > 0 && s.O.Units[lk.From].Cycle == s.O.Units[lk.To].Cycle {
		col = t.Cycle
	}
	if s.LitE != nil {
		v := s.LitE[li]
		col = col.Mix(t.Bg, s.Dim*(1-v)*0.7).Mix(t.Fg.Mix(col, 0.3), v)
	}
	w := max(1.5, s.px(0.1))
	if lk.Proof == Matched {
		// A link known by name only is dashed.
		total := Length(path)
		dash := s.px(0.45)
		for d := 0.0; d < total; d += dash * 1.8 {
			r.Line(Part(path, d/total, min(1, (d+dash)/total)), w, col, 1)
		}
	} else {
		r.Line(path, w, col, 1)
	}
	// A pad where the link meets the box it depends on, as on a circuit
	// board.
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
	rad := s.px(0.35)
	// A soft shadow under the box lifts it off the plane.
	r.Rect(Box{b.X + 2, b.Y + s.px(0.25), b.W, b.H}, rad, screen.RGB{}, 0.35*fade)
	card := t.Card
	if ui == s.Focus {
		card = t.CardHi
	}
	r.Rect(b, rad, t.Bg, 1)
	r.Rect(b, rad, card, fade)
	r.Shade(Box{b.X, b.Y, b.W, b.H * 0.5}, t.Fg, 0.025*fade, 0)
	border := t.Line
	ba := 0.9
	if u.Cycle > 0 {
		border, ba = t.Cycle, 0.9
	}
	if ui == s.Focus {
		border, ba = t.Fg, 0.9
	}
	r.Frame(b, rad, max(1, s.px(0.06)), border, ba*fade)
	// The role of the box, as a stripe of color along its top.
	role, has := dominant(u)
	if has {
		r.Rect(Box{b.X + rad, b.Y, b.W - 2*rad, max(2, s.px(0.1))}, 1, t.Role[role], fade)
	}
	pad := s.px(0.55)
	textW := b.W - pad*2
	nameSize := s.px(0.92)
	y := b.Y + pad + nameSize*0.8
	name := s.F.Fit(MonoBold, nameSize, u.Name, textW-s.px(3.5))
	r.Text(s.F, MonoBold, nameSize, b.X+pad, y, name, t.Fg, fade, 0)
	// Its size, at the right.
	sz := short(u.Lines)
	sw := s.F.Measure(Mono, s.px(0.66), sz, 0)
	r.Text(s.F, Mono, s.px(0.66), b.X+b.W-pad-sw, y, sz, t.Dim, fade, 0)
	// The folder, when it says more than the name.
	small := s.px(0.64)
	y += small * 1.65
	if u.Path != u.Name && b.H > s.px(3.6) {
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
		lines, churn int
	}
	var files []f
	for _, m := range u.Members {
		walk(s.G, m, func(n *Node) {
			if n.Kind == File {
				files = append(files, f{n.Lines, n.Churn})
			}
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].lines > files[j].lines })
	total := 0
	for _, x := range files {
		total += max(1, x.lines)
	}
	x := strip.X
	gap := max(1, s.px(0.06))
	for _, fl := range files {
		w := strip.W * float64(max(1, fl.lines)) / float64(max(1, total))
		if w-gap < 1 {
			continue
		}
		col := screen.Along(s.T.Heat, float64(fl.churn)/float64(max(1, s.hot)))
		r.Rect(Box{x, strip.Y, w - gap, strip.H}, 1.5, col, fade)
		x += w
	}
}

// Words for a role in a sentence.
func roleWords(roles map[Role]Ref) string {
	var out []string
	for _, r := range roleOrder {
		if _, ok := roles[r]; ok {
			out = append(out, r.String())
		}
	}
	return strings.Join(out, ", ")
}
