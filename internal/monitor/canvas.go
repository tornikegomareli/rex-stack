package monitor

import "github.com/mattn/go-runewidth"

// style is how a cell looks. Without a background, a cell shows the
// terminal's own, which matches the theme exactly.
type style struct {
	fg    rgb
	bg    rgb
	hasBg bool
	bold  bool
}

func fg(c rgb) style { return style{fg: c} }

func (s style) on(bg rgb) style { s.bg, s.hasBg = bg, true; return s }
func (s style) strong() style   { s.bold = true; return s }

type cell struct {
	ch rune // 0 for the second column of a wide rune
	st style
}

// canvas is the screen as a grid of cells. Every part of the view draws on
// it, and render turns it into text with 24-bit colors.
type canvas struct {
	w, h  int
	cells []cell
	bg    rgb
}

func newCanvas(w, h int, bg rgb) *canvas {
	c := &canvas{w: w, h: h, cells: make([]cell, w*h), bg: bg}
	c.clear()
	return c
}

// clear blanks every cell, so a canvas can draw the next frame.
func (c *canvas) clear() {
	for i := range c.cells {
		c.cells[i] = cell{ch: ' '}
	}
}

func (c *canvas) at(x, y int) *cell {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return nil
	}
	return &c.cells[y*c.w+x]
}

// set puts one rune at x, y. A cell with a background keeps it when the new
// style has none, so text can be written on a filled area.
func (c *canvas) set(x, y int, ch rune, st style) {
	if p := c.at(x, y); p != nil {
		if !st.hasBg && p.st.hasBg {
			st.bg, st.hasBg = p.st.bg, true
		}
		p.ch, p.st = ch, st
	}
}

// text writes s from x on line y, cut at the right edge or at max columns,
// and returns the columns it used.
func (c *canvas) text(x, y int, s string, st style, limit ...int) int {
	end := c.w
	if len(limit) > 0 {
		end = min(end, x+limit[0])
	}
	start := x
	for _, r := range s {
		w := runewidth.RuneWidth(r)
		if w == 0 {
			continue
		}
		if x+w > end {
			// The last column that fits shows that the text goes on.
			if end-start > 1 {
				c.set(min(x, end-1), y, '…', st)
				x = max(x, min(x+1, end))
			}
			break
		}
		c.set(x, y, r, st)
		if w == 2 {
			c.set(x+1, y, 0, st)
		}
		x += w
	}
	return x - start
}

// right writes s so that it ends at column end.
func (c *canvas) right(end, y int, s string, st style) int {
	w := runewidth.StringWidth(s)
	c.text(end-w, y, s, st)
	return w
}

func (c *canvas) fill(x, y, w, h int, bg rgb) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			if p := c.at(i, j); p != nil {
				p.ch, p.st = ' ', style{bg: bg, hasBg: true}
			}
		}
	}
}

// tint gives cells in a row a background, keeping their text.
func (c *canvas) tint(x, y, w int, bg rgb) {
	for i := x; i < x+w; i++ {
		if p := c.at(i, y); p != nil {
			p.st.bg, p.st.hasBg = bg, true
		}
	}
}

// fade moves every cell's colors toward the background by t, as a scrim
// behind a dialog.
func (c *canvas) fade(t float64) { c.fadeRect(rect{0, 0, c.w, c.h}, t) }

// fadeRect moves the colors in r toward the background by t, so a part can
// appear or step back.
func (c *canvas) fadeRect(r rect, t float64) {
	if t <= 0 {
		return
	}
	for y := max(0, r.y); y < min(c.h, r.y+r.h); y++ {
		for x := max(0, r.x); x < min(c.w, r.x+r.w); x++ {
			p := &c.cells[y*c.w+x]
			p.st.fg = p.st.fg.mix(c.bg, t)
			if p.st.hasBg {
				p.st.bg = p.st.bg.mix(c.bg, t)
			}
		}
	}
}

// box draws a frame with rounded corners. title goes in the top border at the
// left, and note at the right.
func (c *canvas) box(x, y, w, h int, border style, title string, titleSt style, note string, noteSt style) {
	if w < 2 || h < 2 {
		return
	}
	for i := x + 1; i < x+w-1; i++ {
		c.set(i, y, '─', border)
		c.set(i, y+h-1, '─', border)
	}
	for j := y + 1; j < y+h-1; j++ {
		c.set(x, j, '│', border)
		c.set(x+w-1, j, '│', border)
	}
	c.set(x, y, '╭', border)
	c.set(x+w-1, y, '╮', border)
	c.set(x, y+h-1, '╰', border)
	c.set(x+w-1, y+h-1, '╯', border)
	if title != "" {
		n := c.text(x+2, y, " "+title+" ", titleSt, w-4)
		_ = n
	}
	if note != "" {
		nw := runewidth.StringWidth(note) + 2
		if nw < w-6 {
			c.text(x+w-2-nw, y, " "+note+" ", noteSt)
		}
	}
}
