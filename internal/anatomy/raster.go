package anatomy

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// Pt is a point in pixels.
type Pt struct{ X, Y float64 }

func (p Pt) Add(q Pt) Pt             { return Pt{p.X + q.X, p.Y + q.Y} }
func (p Pt) Sub(q Pt) Pt             { return Pt{p.X - q.X, p.Y - q.Y} }
func (p Pt) Mul(k float64) Pt        { return Pt{p.X * k, p.Y * k} }
func (p Pt) Len() float64            { return math.Hypot(p.X, p.Y) }
func (p Pt) Lerp(q Pt, t float64) Pt { return Pt{p.X + (q.X-p.X)*t, p.Y + (q.Y-p.Y)*t} }

// Box is a rectangle in pixels.
type Box struct{ X, Y, W, H float64 }

func (b Box) Center() Pt          { return Pt{b.X + b.W/2, b.Y + b.H/2} }
func (b Box) Has(p Pt) bool       { return p.X >= b.X && p.X < b.X+b.W && p.Y >= b.Y && p.Y < b.Y+b.H }
func (b Box) Inset(d float64) Box { return Box{b.X + d, b.Y + d, b.W - 2*d, b.H - 2*d} }
func (b Box) Lerp(o Box, t float64) Box {
	return Box{b.X + (o.X-b.X)*t, b.Y + (o.Y-b.Y)*t, b.W + (o.W-b.W)*t, b.H + (o.H-b.H)*t}
}

// Raster is a picture being drawn, with anti-aliased shapes, curves and
// text.
type Raster struct {
	Img *image.RGBA
	r   *vector.Rasterizer
	// The shape being built, which fill draws: its points, the index where
	// each closed part starts, and its bounds.
	pts                    []Pt
	starts                 []int
	minX, minY, maxX, maxY float64
}

func NewRaster(w, h int) *Raster {
	return &Raster{Img: image.NewRGBA(image.Rect(0, 0, w, h)), r: vector.NewRasterizer(w, h)}
}

func (r *Raster) W() int { return r.Img.Rect.Dx() }
func (r *Raster) H() int { return r.Img.Rect.Dy() }

func rgba(c screen.RGB, a float64) color.RGBA {
	a = max(0, min(1, a))
	return color.RGBA{uint8(float64(c.R)*a + 0.5), uint8(float64(c.G)*a + 0.5), uint8(float64(c.B)*a + 0.5), uint8(a*255 + 0.5)}
}

// Clear paints the whole picture in one color.
func (r *Raster) Clear(c screen.RGB) {
	p := r.Img.Pix
	for i := 0; i < len(p); i += 4 {
		p[i], p[i+1], p[i+2], p[i+3] = c.R, c.G, c.B, 255
	}
}

// CopyFrom makes the picture the same as o, which has its size.
func (r *Raster) CopyFrom(o *Raster) { copy(r.Img.Pix, o.Img.Pix) }

// path starts a shape. Shapes added before fill share its coverage, so the
// parts of one shape that overlap are not drawn twice.
func (r *Raster) path() {
	r.pts, r.starts = r.pts[:0], r.starts[:0]
	r.minX, r.minY, r.maxX, r.maxY = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
}

func (r *Raster) moveTo(x, y float64) {
	r.starts = append(r.starts, len(r.pts))
	r.lineTo(x, y)
}

func (r *Raster) lineTo(x, y float64) {
	r.pts = append(r.pts, Pt{x, y})
	r.minX, r.maxX = math.Min(r.minX, x), math.Max(r.maxX, x)
	r.minY, r.maxY = math.Min(r.minY, y), math.Max(r.maxY, y)
}

// fill draws the shape. The rasterizer covers only the shape's bounds, so a
// small shape costs little on a large picture.
func (r *Raster) fill(c screen.RGB, a float64) {
	if a <= 0 || len(r.pts) == 0 {
		return
	}
	box := image.Rect(int(math.Floor(r.minX)), int(math.Floor(r.minY)), int(math.Ceil(r.maxX))+1, int(math.Ceil(r.maxY))+1).Intersect(r.Img.Rect)
	if box.Empty() {
		return
	}
	r.r.Reset(box.Dx(), box.Dy())
	r.r.DrawOp = draw.Over
	ox, oy := float64(box.Min.X), float64(box.Min.Y)
	for i, s := range r.starts {
		end := len(r.pts)
		if i+1 < len(r.starts) {
			end = r.starts[i+1]
		}
		r.r.MoveTo(float32(r.pts[s].X-ox), float32(r.pts[s].Y-oy))
		for _, p := range r.pts[s+1 : end] {
			r.r.LineTo(float32(p.X-ox), float32(p.Y-oy))
		}
		r.r.ClosePath()
	}
	r.r.Draw(r.Img, box, image.NewUniform(rgba(c, a)), image.Point{})
}

func (r *Raster) poly(pts ...Pt) {
	if len(pts) < 3 {
		return
	}
	r.moveTo(pts[0].X, pts[0].Y)
	for _, p := range pts[1:] {
		r.lineTo(p.X, p.Y)
	}
}

// circle adds a circle, as a polygon fine enough for its size, turning the
// same way as poly's rectangles so overlaps add up to one.
func (r *Raster) circle(c Pt, rad float64) {
	n := max(8, int(rad*2))
	n = min(n, 96)
	r.moveTo(c.X+rad, c.Y)
	for i := 1; i < n; i++ {
		a := -2 * math.Pi * float64(i) / float64(n)
		r.lineTo(c.X+rad*math.Cos(a), c.Y+rad*math.Sin(a))
	}
}

func (r *Raster) roundRect(b Box, rad float64) {
	rad = min(rad, b.W/2, b.H/2)
	if rad <= 0.5 {
		r.poly(Pt{b.X, b.Y}, Pt{b.X + b.W, b.Y}, Pt{b.X + b.W, b.Y + b.H}, Pt{b.X, b.Y + b.H})
		return
	}
	corner := func(cx, cy, from float64) {
		for i := 0; i <= 6; i++ {
			a := from + math.Pi/2*float64(i)/6
			r.lineTo(cx+rad*math.Cos(a), cy+rad*math.Sin(a))
		}
	}
	r.moveTo(b.X+rad, b.Y)
	corner(b.X+b.W-rad, b.Y+rad, -math.Pi/2)
	corner(b.X+b.W-rad, b.Y+b.H-rad, 0)
	corner(b.X+rad, b.Y+b.H-rad, math.Pi/2)
	corner(b.X+rad, b.Y+rad, math.Pi)
}

// Rect fills a rectangle with round corners.
func (r *Raster) Rect(b Box, rad float64, c screen.RGB, a float64) {
	r.path()
	r.roundRect(b, rad)
	r.fill(c, a)
}

// Frame draws the outline of a rectangle with round corners, w pixels wide,
// inside the rectangle.
func (r *Raster) Frame(b Box, rad, w float64, c screen.RGB, a float64) {
	r.path()
	r.roundRect(b, rad)
	// The inner rectangle turns the other way, which cuts it out.
	in := b.Inset(w)
	rad = max(0, rad-w)
	pts := []Pt{}
	steps := 6
	add := func(cx, cy, from float64) {
		for i := 0; i <= steps; i++ {
			ang := from - math.Pi/2*float64(i)/float64(steps)
			pts = append(pts, Pt{cx + rad*math.Cos(ang), cy + rad*math.Sin(ang)})
		}
	}
	add(in.X+rad, in.Y+rad, -math.Pi/2)
	add(in.X+rad, in.Y+in.H-rad, math.Pi)
	add(in.X+in.W-rad, in.Y+in.H-rad, math.Pi/2)
	add(in.X+in.W-rad, in.Y+rad, 0)
	r.poly(pts...)
	r.fill(c, a)
}

// Dot fills a circle.
func (r *Raster) Dot(c Pt, rad float64, col screen.RGB, a float64) {
	r.path()
	r.circle(c, rad)
	r.fill(col, a)
}

// Line strokes a polyline w pixels wide, with round joins and ends.
func (r *Raster) Line(pts []Pt, w float64, c screen.RGB, a float64) {
	if len(pts) < 2 || a <= 0 {
		return
	}
	r.path()
	h := w / 2
	for i := 1; i < len(pts); i++ {
		p, q := pts[i-1], pts[i]
		d := q.Sub(p)
		l := d.Len()
		if l < 1e-6 {
			continue
		}
		n := Pt{-d.Y / l * h, d.X / l * h}
		r.poly(p.Add(n), q.Add(n), q.Sub(n), p.Sub(n))
	}
	if w >= 1.5 {
		for _, p := range pts {
			r.circle(p, h)
		}
	}
	r.fill(c, a)
}

// Bezier is the points of a cubic curve, about every 6 pixels.
func Bezier(p0, p1, p2, p3 Pt) []Pt {
	l := p0.Sub(p1).Len() + p1.Sub(p2).Len() + p2.Sub(p3).Len()
	n := max(4, min(80, int(l/6)))
	out := make([]Pt, n+1)
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		out[i] = Pt{
			u*u*u*p0.X + 3*u*u*t*p1.X + 3*u*t*t*p2.X + t*t*t*p3.X,
			u*u*u*p0.Y + 3*u*u*t*p1.Y + 3*u*t*t*p2.Y + t*t*t*p3.Y,
		}
	}
	return out
}

// Along is the point at a share t of a polyline's length, and the direction
// there.
func Along(pts []Pt, t float64) (Pt, Pt) {
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += pts[i].Sub(pts[i-1]).Len()
	}
	want := max(0, min(1, t)) * total
	for i := 1; i < len(pts); i++ {
		l := pts[i].Sub(pts[i-1]).Len()
		if want <= l || i == len(pts)-1 {
			f := 0.0
			if l > 0 {
				f = min(1, want/l)
			}
			d := pts[i].Sub(pts[i-1])
			if l > 0 {
				d = d.Mul(1 / l)
			}
			return pts[i-1].Lerp(pts[i], f), d
		}
		want -= l
	}
	return pts[len(pts)-1], Pt{}
}

// Length is a polyline's length.
func Length(pts []Pt) float64 {
	total := 0.0
	for i := 1; i < len(pts); i++ {
		total += pts[i].Sub(pts[i-1]).Len()
	}
	return total
}

// Part is the piece of a polyline from share a to share b of its length.
func Part(pts []Pt, a, b float64) []Pt {
	total := Length(pts)
	from, to := a*total, b*total
	var out []Pt
	at := 0.0
	for i := 1; i < len(pts); i++ {
		l := pts[i].Sub(pts[i-1]).Len()
		s, e := at, at+l
		if e >= from && s <= to && l > 0 {
			p := pts[i-1].Lerp(pts[i], max(0, (from-s)/l))
			q := pts[i-1].Lerp(pts[i], min(1, (to-s)/l))
			if len(out) == 0 {
				out = append(out, p)
			}
			out = append(out, q)
		}
		at = e
	}
	return out
}

// Glow adds light around a point: a soft disc that fades to nothing at rad,
// added to the colors under it, so light on light grows brighter.
func (r *Raster) Glow(c Pt, rad float64, col screen.RGB, a float64) {
	if a <= 0 || rad <= 0 {
		return
	}
	x0, y0 := max(0, int(c.X-rad)), max(0, int(c.Y-rad))
	x1, y1 := min(r.W(), int(c.X+rad)+1), min(r.H(), int(c.Y+rad)+1)
	pix, stride := r.Img.Pix, r.Img.Stride
	inv := 1 / (rad * rad)
	for y := y0; y < y1; y++ {
		dy := float64(y) + 0.5 - c.Y
		o := y*stride + x0*4
		for x := x0; x < x1; x, o = x+1, o+4 {
			dx := float64(x) + 0.5 - c.X
			d := (dx*dx + dy*dy) * inv
			if d >= 1 {
				continue
			}
			f := (1 - d) * (1 - d) * a
			pix[o] = addByte(pix[o], float64(col.R)*f)
			pix[o+1] = addByte(pix[o+1], float64(col.G)*f)
			pix[o+2] = addByte(pix[o+2], float64(col.B)*f)
		}
	}
}

func addByte(v uint8, add float64) uint8 {
	s := float64(v) + add
	if s >= 255 {
		return 255
	}
	return uint8(s)
}

// Shade darkens or lights a rectangle by a vertical gradient, from top to
// bottom, mixing toward col.
func (r *Raster) Shade(b Box, col screen.RGB, top, bottom float64) {
	x0, y0 := max(0, int(b.X)), max(0, int(b.Y))
	x1, y1 := min(r.W(), int(b.X+b.W)), min(r.H(), int(b.Y+b.H))
	if y1 <= y0 {
		return
	}
	pix, stride := r.Img.Pix, r.Img.Stride
	for y := y0; y < y1; y++ {
		t := top + (bottom-top)*float64(y-y0)/float64(y1-y0)
		if t <= 0 {
			continue
		}
		o := y*stride + x0*4
		for x := x0; x < x1; x, o = x+1, o+4 {
			pix[o] = uint8(float64(pix[o])*(1-t) + float64(col.R)*t)
			pix[o+1] = uint8(float64(pix[o+1])*(1-t) + float64(col.G)*t)
			pix[o+2] = uint8(float64(pix[o+2])*(1-t) + float64(col.B)*t)
		}
	}
}

// Vignette darkens the corners, so the eye goes to the middle.
func (r *Raster) Vignette(col screen.RGB, strength float64) {
	w, h := float64(r.W()), float64(r.H())
	pix, stride := r.Img.Pix, r.Img.Stride
	for y := 0; y < r.H(); y++ {
		dy := (float64(y)/h - 0.5) * 2
		o := y * stride
		for x := 0; x < r.W(); x, o = x+1, o+4 {
			dx := (float64(x)/w - 0.5) * 2
			t := (dx*dx*0.6 + dy*dy*0.4) * strength
			if t <= 0 {
				continue
			}
			t = min(t, 1)
			pix[o] = uint8(float64(pix[o])*(1-t) + float64(col.R)*t)
			pix[o+1] = uint8(float64(pix[o+1])*(1-t) + float64(col.G)*t)
			pix[o+2] = uint8(float64(pix[o+2])*(1-t) + float64(col.B)*t)
		}
	}
}
