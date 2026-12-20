package screen

import "github.com/mattn/go-runewidth"

// Style is how a cell looks. Without a background, a cell shows the
// terminal's own, which matches the theme exactly.
type Style struct {
	fg    RGB
	bg    RGB
	hasBg bool
	bold  bool
}

// Fg is a style with the text color c.
func Fg(c RGB) Style { return Style{fg: c} }

// On gives the style the background bg.
func (s Style) On(bg RGB) Style { s.bg, s.hasBg = bg, true; return s }

// Strong makes the style bold.
func (s Style) Strong() Style { s.bold = true; return s }

// Cell is one character on the screen and how it looks.
type Cell struct {
	ch   rune // 0 for the second column of a wide rune
	st   Style
	mark string // combining marks written after ch, for image placeholders
}

// Rect is an area of the screen, in cells.
type Rect struct{ X, Y, W, H int }

// Inset is the area inside a one-cell border.
func (r Rect) Inset() Rect { return Rect{r.X + 1, r.Y + 1, r.W - 2, r.H - 2} }

// Canvas is the screen as a grid of cells. Every part of a view draws on it,
// and Term.Draw turns it into text with 24-bit colors.
type Canvas struct {
	W, H  int
	cells []Cell
	Bg    RGB
}

// NewCanvas returns a blank canvas of w by h cells on the background bg.
func NewCanvas(w, h int, bg RGB) *Canvas {
	c := &Canvas{W: w, H: h, cells: make([]Cell, w*h), Bg: bg}
	c.Clear()
	return c
}

// Clear blanks every cell, so a canvas can draw the next frame.
func (c *Canvas) Clear() {
	for i := range c.cells {
		c.cells[i] = Cell{ch: ' '}
	}
}

func (c *Canvas) at(x, y int) *Cell {
	if x < 0 || y < 0 || x >= c.W || y >= c.H {
		return nil
	}
	return &c.cells[y*c.W+x]
}

// Set puts one rune at x, y. A cell with a background keeps it when the new
// style has none, so text can be written on a filled area.
func (c *Canvas) Set(x, y int, ch rune, st Style) {
	if p := c.at(x, y); p != nil {
		if !st.hasBg && p.st.hasBg {
			st.bg, st.hasBg = p.st.bg, true
		}
		p.ch, p.st, p.mark = ch, st, ""
	}
}

// Placeholder is the character a kitty image shows through, and diacritics
// are the marks that give the row and column of the image in each cell.
const Placeholder = '\U0010EEEE'

var diacritics = []rune{
	0x0305, 0x030d, 0x030e, 0x0310, 0x0312, 0x033d, 0x033e, 0x033f, 0x0346, 0x034a, 0x034b, 0x034c,
	0x0350, 0x0351, 0x0352, 0x0357, 0x035b, 0x0363, 0x0364, 0x0365, 0x0366, 0x0367, 0x0368, 0x0369,
	0x036a, 0x036b, 0x036c, 0x036d, 0x036e, 0x036f, 0x0483, 0x0484, 0x0485, 0x0486, 0x0487, 0x0592,
	0x0593, 0x0594, 0x0595, 0x0597, 0x0598, 0x0599, 0x059c, 0x059d, 0x059e, 0x059f, 0x05a0, 0x05a1,
	0x05a8, 0x05a9, 0x05ab, 0x05ac, 0x05af, 0x05c4, 0x0610, 0x0611, 0x0612, 0x0613, 0x0614, 0x0615,
	0x0616, 0x0617, 0x0657, 0x0658, 0x0659, 0x065a, 0x065b, 0x065d, 0x065e, 0x06d6, 0x06d7, 0x06d8,
	0x06d9, 0x06da, 0x06db, 0x06dc, 0x06df, 0x06e0, 0x06e1, 0x06e2, 0x06e4, 0x06e7, 0x06e8, 0x06eb,
	0x06ec, 0x0730, 0x0732, 0x0733, 0x0735, 0x0736, 0x073a, 0x073d, 0x073f, 0x0740, 0x0741, 0x0743,
	0x0745, 0x0747, 0x0749, 0x074a, 0x07eb, 0x07ec, 0x07ed, 0x07ee, 0x07ef, 0x07f0, 0x07f1, 0x07f3,
	0x0816, 0x0817, 0x0818, 0x0819, 0x081b, 0x081c, 0x081d, 0x081e, 0x081f, 0x0820, 0x0821, 0x0822,
	0x0823, 0x0825, 0x0826, 0x0827, 0x0829, 0x082a, 0x082b, 0x082c, 0x082d, 0x0951, 0x0953, 0x0954,
	0x0f82, 0x0f83, 0x0f86, 0x0f87, 0x135d, 0x135e, 0x135f, 0x17dd, 0x193a, 0x1a17, 0x1a75, 0x1a76,
	0x1a77, 0x1a78, 0x1a79, 0x1a7a, 0x1a7b, 0x1a7c, 0x1b6b, 0x1b6d, 0x1b6e, 0x1b6f, 0x1b70, 0x1b71,
	0x1b72, 0x1b73, 0x1cd0, 0x1cd1, 0x1cd2, 0x1cda, 0x1cdb, 0x1ce0, 0x1dc0, 0x1dc1, 0x1dc3, 0x1dc4,
	0x1dc5, 0x1dc6, 0x1dc7, 0x1dc8, 0x1dc9, 0x1dcb, 0x1dcc, 0x1dd1, 0x1dd2, 0x1dd3, 0x1dd4, 0x1dd5,
	0x1dd6, 0x1dd7, 0x1dd8, 0x1dd9, 0x1dda, 0x1ddb, 0x1ddc, 0x1ddd, 0x1dde, 0x1ddf, 0x1de0, 0x1de1,
	0x1de2, 0x1de3, 0x1de4, 0x1de5, 0x1de6, 0x1dfe, 0x20d0, 0x20d1, 0x20d4, 0x20d5, 0x20d6, 0x20d7,
	0x20db, 0x20dc, 0x20e1, 0x20e7, 0x20e9, 0x20f0, 0x2cef, 0x2cf0, 0x2cf1, 0x2de0, 0x2de1, 0x2de2,
	0x2de3, 0x2de4, 0x2de5, 0x2de6, 0x2de7, 0x2de8, 0x2de9, 0x2dea, 0x2deb, 0x2dec, 0x2ded, 0x2dee,
	0x2def, 0x2df0, 0x2df1, 0x2df2, 0x2df3, 0x2df4, 0x2df5, 0x2df6, 0x2df7, 0x2df8, 0x2df9, 0x2dfa,
	0x2dfb, 0x2dfc, 0x2dfd, 0x2dfe, 0x2dff,
}

// Image fills r with the placeholders of the kitty image id, so the image
// shows there, stretched to the area. Areas are limited to the rows and
// columns the diacritics can number.
func (c *Canvas) Image(r Rect, id uint32) {
	st := Style{fg: RGB{uint8(id >> 16), uint8(id >> 8), uint8(id)}}
	for y := 0; y < min(r.H, len(diacritics)); y++ {
		for x := 0; x < min(r.W, len(diacritics)); x++ {
			if p := c.at(r.X+x, r.Y+y); p != nil {
				p.ch, p.st = Placeholder, st
				p.mark = string(diacritics[y]) + string(diacritics[x])
			}
		}
	}
}

// Text writes s from x on line y, cut at the right edge or at limit columns,
// and returns the columns it used.
func (c *Canvas) Text(x, y int, s string, st Style, limit ...int) int {
	end := c.W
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
				c.Set(min(x, end-1), y, '…', st)
				x = max(x, min(x+1, end))
			}
			break
		}
		c.Set(x, y, r, st)
		if w == 2 {
			c.Set(x+1, y, 0, st)
		}
		x += w
	}
	return x - start
}

// Right writes s so that it ends at column end.
func (c *Canvas) Right(end, y int, s string, st Style) int {
	w := runewidth.StringWidth(s)
	c.Text(end-w, y, s, st)
	return w
}

// Center writes s centered in the w columns from x.
func (c *Canvas) Center(x, y, w int, s string, st Style) {
	c.Text(x+max(0, (w-runewidth.StringWidth(s))/2), y, s, st, w)
}

// Fill paints an area with the background bg.
func (c *Canvas) Fill(x, y, w, h int, bg RGB) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			if p := c.at(i, j); p != nil {
				p.ch, p.st = ' ', Style{bg: bg, hasBg: true}
			}
		}
	}
}

// Tint gives cells in a row a background, keeping their text.
func (c *Canvas) Tint(x, y, w int, bg RGB) {
	for i := x; i < x+w; i++ {
		if p := c.at(i, y); p != nil {
			p.st.bg, p.st.hasBg = bg, true
		}
	}
}

// Fade moves the colors in r toward the background by t, so a part can
// appear or step back.
func (c *Canvas) Fade(r Rect, t float64) {
	if t <= 0 {
		return
	}
	for y := max(0, r.Y); y < min(c.H, r.Y+r.H); y++ {
		for x := max(0, r.X); x < min(c.W, r.X+r.W); x++ {
			p := &c.cells[y*c.W+x]
			p.st.fg = p.st.fg.Mix(c.Bg, t)
			if p.st.hasBg {
				p.st.bg = p.st.bg.Mix(c.Bg, t)
			}
		}
	}
}

// Box draws a frame with rounded corners. title goes in the top border at the
// left, and note at the right.
func (c *Canvas) Box(r Rect, border Style, title string, titleSt Style, note string, noteSt Style) {
	if r.W < 2 || r.H < 2 {
		return
	}
	for i := r.X + 1; i < r.X+r.W-1; i++ {
		c.Set(i, r.Y, '─', border)
		c.Set(i, r.Y+r.H-1, '─', border)
	}
	for j := r.Y + 1; j < r.Y+r.H-1; j++ {
		c.Set(r.X, j, '│', border)
		c.Set(r.X+r.W-1, j, '│', border)
	}
	c.Set(r.X, r.Y, '╭', border)
	c.Set(r.X+r.W-1, r.Y, '╮', border)
	c.Set(r.X, r.Y+r.H-1, '╰', border)
	c.Set(r.X+r.W-1, r.Y+r.H-1, '╯', border)
	if title != "" {
		c.Text(r.X+2, r.Y, " "+title+" ", titleSt, r.W-4)
	}
	if note != "" {
		nw := runewidth.StringWidth(note) + 2
		if nw < r.W-6 {
			c.Text(r.X+r.W-2-nw, r.Y, " "+note+" ", noteSt)
		}
	}
}
