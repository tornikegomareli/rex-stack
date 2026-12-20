package anatomy

import (
	"math"
	"sort"
)

// Layout is where the overview is drawn: a box for each unit, in strata from
// the entry at the top to the foundations at the bottom. Links run as on a
// circuit board: a trunk leaves the bottom of a box, a bus runs along the
// channel under its stratum, and drops lead down to the boxes it depends on.
// The links of one box share its trunk and buses.
type Layout struct {
	W, H  float64 // the size of what is laid out; a camera fits it to the screen
	Boxes []Box   // by unit
	Paths [][]Pt  // by link, from its box to the box it depends on
	Bands []Band  // the strata, top first
	Order [][]int // the units of each stratum, left to right
	Alone []int   // units with no links, in a row of their own
	Trunk []Pt    // by unit: where its links leave it
}

// Band is one stratum.
type Band struct {
	Box
	Label string
}

// slot is a place in a stratum: a unit's box, or the column where the links
// of one unit pass through a stratum on their way down.
type slot struct {
	unit  int // the unit, or for a column the unit whose links pass
	row   int // the row it is in, when its stratum wraps
	via   bool
	x, w  float64
	order float64
}

// Sizes, in cells.
const (
	minBoxW  = 9.0
	minWrapW = 6.0 // the narrowest a box gets before its stratum wraps
	rowGap   = 0.8
	maxBoxW  = 30.0
	boxH     = 4.0
	viaW     = 1.2
	boxGap   = 1.0
	trackGap = 0.42
	margin   = 1.6
	pad      = 0.9 // between a channel's edge and its first bus
)

// NewLayout lays out the overview for a screen w pixels wide. unit is the
// width of a cell in pixels. The height is what the strata need.
func NewLayout(o *Overview, w, _ float64, unit float64) *Layout {
	l := &Layout{W: w, Boxes: make([]Box, len(o.Units)), Paths: make([][]Pt, len(o.Links)), Trunk: make([]Pt, len(o.Units))}
	linked := make([]bool, len(o.Units))
	for _, lk := range o.Links {
		linked[lk.From], linked[lk.To] = true, true
	}
	ranks := 0
	for i, u := range o.Units {
		if linked[i] {
			ranks = max(ranks, u.Rank+1)
		} else {
			l.Alone = append(l.Alone, i)
		}
	}
	at := func(rank int) int { return ranks - 1 - rank }
	layers := make([][]*slot, ranks)
	slots := make([]*slot, len(o.Units))
	for i, u := range o.Units {
		if linked[i] {
			s := &slot{unit: i, order: float64(i)}
			slots[i] = s
			layers[at(u.Rank)] = append(layers[at(u.Rank)], s)
		}
	}
	// A unit whose links skip strata has one column in each stratum they
	// pass, shared by all of them.
	cols := map[[2]int]*slot{} // unit, layer
	colOf := func(unit, layer int) *slot {
		k := [2]int{unit, layer}
		if s, ok := cols[k]; ok {
			return s
		}
		s := &slot{unit: unit, via: true, order: float64(unit)}
		cols[k] = s
		layers[layer] = append(layers[layer], s)
		return s
	}
	for _, lk := range o.Links {
		a, b := at(o.Units[lk.From].Rank), at(o.Units[lk.To].Rank)
		if lk.Back {
			continue
		}
		for layer := a + 1; layer < b; layer++ {
			colOf(lk.From, layer)
		}
	}
	// What each slot connects to above and below, for ordering.
	up, down := map[*slot][]*slot{}, map[*slot][]*slot{}
	connect := func(p, q *slot) {
		down[p] = append(down[p], q)
		up[q] = append(up[q], p)
	}
	for _, lk := range o.Links {
		a, b := at(o.Units[lk.From].Rank), at(o.Units[lk.To].Rank)
		if a >= b || lk.Back {
			continue
		}
		prev := slots[lk.From]
		for layer := a + 1; layer < b; layer++ {
			c := colOf(lk.From, layer)
			connect(prev, c)
			prev = c
		}
		connect(prev, slots[lk.To])
	}
	order(layers, up, down)
	// Widths: from the square root of a unit's lines, against the largest.
	most := 1.0
	for _, u := range o.Units {
		most = max(most, math.Sqrt(float64(u.Lines)))
	}
	width := func(u *Unit) float64 {
		return unit * (minBoxW + (maxBoxW-minBoxW)*math.Sqrt(float64(u.Lines))/most)
	}
	avail := w - 2*unit*margin
	rowsOf := make([]int, ranks) // how many rows each stratum wraps into
	for li, layer := range layers {
		total := 0.0
		for _, s := range layer {
			if s.via {
				s.w = unit * viaW
			} else {
				s.w = width(o.Units[s.unit])
			}
			total += s.w
		}
		total += unit * boxGap * float64(len(layer)-1)
		if total > avail {
			// Too wide: the boxes shrink, down to a box that still shows a
			// short name.
			fixed, flex := 0.0, 0.0
			for _, s := range layer {
				if s.via {
					fixed += s.w
				} else {
					flex += s.w
				}
			}
			fixed += unit * boxGap * float64(len(layer)-1)
			k := max(0.05, (avail-fixed)/flex)
			for _, s := range layer {
				if !s.via {
					s.w = max(unit*minWrapW, s.w*k)
				}
			}
		}
		// Still too wide: the stratum wraps into rows, each centered.
		var rows [][]*slot
		x := 0.0
		for _, s := range layer {
			if len(rows) == 0 || (x+s.w > avail && x > 0) {
				rows = append(rows, nil)
				x = 0
			}
			s.row = len(rows) - 1
			rows[s.row] = append(rows[s.row], s)
			x += s.w + unit*boxGap
		}
		rowsOf[li] = max(1, len(rows))
		for _, row := range rows {
			x := 0.0
			for _, s := range row {
				s.x = x
				x += s.w + unit*boxGap
			}
			shift := unit*margin + max(0, (avail-(x-unit*boxGap))/2)
			for _, s := range row {
				s.x += shift
			}
		}
	}
	// Each channel needs a track for each unit with a bus in it.
	type bus struct {
		unit     int
		from, to float64
		track    int
	}
	buses := make([][]*bus, ranks)
	busOf := func(ch, unit int) *bus {
		for _, b := range buses[ch] {
			if b.unit == unit {
				return b
			}
		}
		b := &bus{unit: unit, from: math.Inf(1), to: math.Inf(-1)}
		buses[ch] = append(buses[ch], b)
		return b
	}
	trunkX := func(u int) float64 { s := slots[u]; return s.x + s.w/2 }
	// Ports on the top of a box: one for each unit that has links into it,
	// spread in the order of where they come from.
	ports := map[[2]int]float64{} // into unit, from unit
	ins := map[int][]int{}
	for _, lk := range o.Links {
		if at(o.Units[lk.From].Rank) < at(o.Units[lk.To].Rank) && !lk.Back {
			ins[lk.To] = append(ins[lk.To], lk.From)
		}
	}
	for to, froms := range ins {
		sort.SliceStable(froms, func(i, j int) bool { return trunkX(froms[i]) < trunkX(froms[j]) })
		s := slots[to]
		span := s.w * 0.72
		for i, f := range froms {
			x := s.x + s.w/2
			if len(froms) > 1 {
				x = s.x + (s.w-span)/2 + span*float64(i)/float64(len(froms)-1)
			}
			ports[[2]int{to, f}] = x
		}
	}
	// The x where a link enters each layer after its source's: a column, or
	// at the end its port.
	stops := func(lk *Link) []float64 {
		a, b := at(o.Units[lk.From].Rank), at(o.Units[lk.To].Rank)
		var xs []float64
		for layer := a + 1; layer < b; layer++ {
			c := cols[[2]int{lk.From, layer}]
			xs = append(xs, c.x+c.w/2)
		}
		return append(xs, ports[[2]int{lk.To, lk.From}])
	}
	for _, lk := range o.Links {
		a, b := at(o.Units[lk.From].Rank), at(o.Units[lk.To].Rank)
		if a >= b || lk.Back {
			continue
		}
		xs := stops(lk)
		prev := trunkX(lk.From)
		for i, x := range xs {
			bs := busOf(a+i, lk.From)
			bs.from = math.Min(bs.from, math.Min(prev, x))
			bs.to = math.Max(bs.to, math.Max(prev, x))
			prev = x
		}
	}
	tracks := make([]int, ranks)
	for ch, list := range buses {
		// Buses that start further left take the upper tracks, and buses
		// that do not overlap share one.
		sort.SliceStable(list, func(i, j int) bool { return list[i].from < list[j].from })
		var ends []float64
		for _, b := range list {
			t := -1
			for i, e := range ends {
				if e+unit*0.8 < b.from {
					t = i
					break
				}
			}
			if t < 0 {
				t = len(ends)
				ends = append(ends, 0)
			}
			ends[t] = b.to
			b.track = t
		}
		tracks[ch] = len(ends)
	}
	// Heights: a band for each stratum, and under it a channel as tall as
	// its tracks.
	y := unit * margin * 1.4
	bandY := make([]float64, ranks)
	chanY := make([]float64, ranks)
	for li := range layers {
		bandY[li] = y
		y += unit * (boxH*float64(rowsOf[li]) + rowGap*float64(rowsOf[li]-1))
		chanY[li] = y
		if li < ranks-1 {
			y += unit * (2*pad + trackGap*float64(max(1, tracks[li])) + 0.6)
		}
	}
	for li, layer := range layers {
		label := "LAYER " + string(rune('0'+ranks-1-li))
		switch {
		case li == 0 && ranks > 1:
			label = "ENTRY"
		case li == ranks-1:
			label = "FOUNDATION"
		}
		l.Bands = append(l.Bands, Band{Box{0, bandY[li], w, chanY[li] - bandY[li]}, label})
		var row []int
		for _, s := range layer {
			if !s.via {
				by := bandY[li] + unit*(boxH+rowGap)*float64(s.row)
				l.Boxes[s.unit] = Box{s.x, by, s.w, unit * boxH}
				l.Trunk[s.unit] = Pt{s.x + s.w/2, by + unit*boxH}
				row = append(row, s.unit)
			}
		}
		l.Order = append(l.Order, row)
	}
	trackY := func(ch, t int) float64 { return chanY[ch] + unit*(pad+0.3) + unit*trackGap*float64(t) }
	for li, lk := range o.Links {
		a, b := at(o.Units[lk.From].Rank), at(o.Units[lk.To].Rank)
		p, q := l.Boxes[lk.From], l.Boxes[lk.To]
		switch {
		case a == b:
			// A link within a stratum: an arc over it.
			s, e := Pt{p.Center().X + unit*0.6, p.Y}, Pt{q.Center().X - unit*0.6, q.Y}
			lift := unit * 1.4
			l.Paths[li] = Bezier(s, Pt{s.X, s.Y - lift}, Pt{e.X, e.Y - lift}, e)
			continue
		case a > b || lk.Back:
			// A link that closes a cycle points up: a curve from the top of
			// its box to the bottom of the box it depends on.
			s, e := Pt{p.Center().X + unit*0.8, p.Y}, Pt{q.Center().X + unit*0.8, q.Y + q.H}
			d := (s.Y - e.Y) * 0.5
			l.Paths[li] = Bezier(s, Pt{s.X, s.Y - d}, Pt{e.X, e.Y + d}, e)
			continue
		}
		xs := stops(lk)
		pts := []Pt{l.Trunk[lk.From]}
		x := l.Trunk[lk.From].X
		for i, nx := range xs {
			ty := trackY(a+i, busOf(a+i, lk.From).track)
			pts = append(pts, Pt{x, ty}, Pt{nx, ty})
			x = nx
			if i < len(xs)-1 {
				// Down through the next stratum's column.
				pts = append(pts, Pt{nx, chanY[a+i+1]})
			}
		}
		pts = append(pts, Pt{x, l.Boxes[lk.To].Y})
		l.Paths[li] = rounded(pts, unit*0.45)
	}
	l.H = y + unit*margin
	if len(l.Alone) > 0 {
		// Units with no links: a row at the foot, under a label.
		y = l.H + unit*1.5
		x := unit * margin
		label := "NOT LINKED"
		if ranks == 0 {
			label = "MODULES"
		}
		l.Bands = append(l.Bands, Band{Box{0, y, w, unit * boxH}, label})
		for _, ui := range l.Alone {
			bw := math.Min(width(o.Units[ui]), unit*14)
			if x+bw > w-unit*margin {
				x = unit * margin
				y += unit * (boxH + 1)
			}
			l.Boxes[ui] = Box{x, y, bw, unit * boxH}
			x += bw + unit*boxGap
		}
		l.H = y + unit*(boxH+margin)
	}
	return l
}

// order sorts each stratum by the mean position of what it connects to,
// sweeping down and up, which uncrosses most links. A stratum starts in the
// order of its units' folders, so neighbors in the tree start side by side.
func order(layers [][]*slot, up, down map[*slot][]*slot) {
	renumber := func(layer []*slot) {
		for i, s := range layer {
			s.order = float64(i)
		}
	}
	for _, layer := range layers {
		sort.SliceStable(layer, func(i, j int) bool { return layer[i].order < layer[j].order })
		renumber(layer)
	}
	bary := func(layer []*slot, nb map[*slot][]*slot) {
		for _, s := range layer {
			if ns := nb[s]; len(ns) > 0 {
				sum := 0.0
				for _, n := range ns {
					sum += n.order
				}
				s.order = sum / float64(len(ns))
			}
		}
		sort.SliceStable(layer, func(i, j int) bool { return layer[i].order < layer[j].order })
		renumber(layer)
	}
	for range 8 {
		for i := 1; i < len(layers); i++ {
			bary(layers[i], up)
		}
		for i := len(layers) - 2; i >= 0; i-- {
			bary(layers[i], down)
		}
	}
}

// rounded turns the corners of an orthogonal path into quarter circles of
// radius rad, or smaller where the path is short.
func rounded(pts []Pt, rad float64) []Pt {
	// Drop points that repeat or lie on a straight run.
	var clean []Pt
	for _, p := range pts {
		if n := len(clean); n > 0 && p.Sub(clean[n-1]).Len() < 0.5 {
			continue
		}
		if n := len(clean); n > 1 {
			a, b := clean[n-2], clean[n-1]
			if (a.X == b.X && b.X == p.X) || (a.Y == b.Y && b.Y == p.Y) {
				clean[n-1] = p
				continue
			}
		}
		clean = append(clean, p)
	}
	if len(clean) < 3 {
		return clean
	}
	out := []Pt{clean[0]}
	for i := 1; i < len(clean)-1; i++ {
		p, c, n := clean[i-1], clean[i], clean[i+1]
		in, outv := c.Sub(p), n.Sub(c)
		r := math.Min(rad, math.Min(in.Len(), outv.Len())/2)
		a := c.Sub(in.Mul(r / in.Len()))
		b := c.Add(outv.Mul(r / outv.Len()))
		out = append(out, a)
		// A quarter circle from a to b, about c.
		for k := 1; k < 6; k++ {
			t := float64(k) / 6
			// A quadratic curve with c as its control point is close to an
			// arc and keeps the tangents.
			q := a.Mul((1 - t) * (1 - t)).Add(c.Mul(2 * (1 - t) * t)).Add(b.Mul(t * t))
			out = append(out, q)
		}
		out = append(out, b)
	}
	return append(out, clean[len(clean)-1])
}
