package monitor

import (
	"math"
	"os"
	"strconv"
	"time"

	"github.com/muesli/termenv"
)

// rgb is a 24-bit color.
type rgb struct{ r, g, b uint8 }

func hex(s string) rgb {
	if len(s) == 7 && s[0] == '#' {
		v, err := strconv.ParseUint(s[1:], 16, 32)
		if err == nil {
			return rgb{uint8(v >> 16), uint8(v >> 8), uint8(v)}
		}
	}
	return rgb{}
}

// mix blends toward o by t, from 0 (c) to 1 (o). It blends in OKLab, so the
// colors between two hues stay as bright as the ends.
func (c rgb) mix(o rgb, t float64) rgb {
	t = max(0, min(1, t))
	if t == 0 {
		return c
	}
	if t == 1 {
		return o
	}
	l1, a1, b1 := c.lab()
	l2, a2, b2 := o.lab()
	return fromLab(l1+(l2-l1)*t, a1+(a2-a1)*t, b1+(b2-b1)*t)
}

func linear(v uint8) float64 {
	x := float64(v) / 255
	if x <= 0.04045 {
		return x / 12.92
	}
	return math.Pow((x+0.055)/1.055, 2.4)
}

func gamma(x float64) uint8 {
	if x <= 0.0031308 {
		x *= 12.92
	} else {
		x = 1.055*math.Pow(x, 1/2.4) - 0.055
	}
	return uint8(max(0, min(255, math.Round(x*255))))
}

func (c rgb) lab() (float64, float64, float64) {
	r, g, b := linear(c.r), linear(c.g), linear(c.b)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)
	return 0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s
}

func fromLab(L, a, b float64) rgb {
	r, g, bl := labLinear(L, a, b)
	return rgb{gamma(r), gamma(g), gamma(bl)}
}

// labLinear turns OKLab into linear sRGB, which is outside 0 to 1 for a
// color the screen can't show.
func labLinear(L, a, b float64) (float64, float64, float64) {
	l := math.Pow(L+0.3963377774*a+0.2158037573*b, 3)
	m := math.Pow(L-0.1055613458*a-0.0638541728*b, 3)
	s := math.Pow(L-0.0894841775*a-1.2914855480*b, 3)
	return 4.0767416621*l - 3.3077115913*m + 0.2309699292*s,
		-1.2684380046*l + 2.6097574011*m - 0.3413193965*s,
		-0.0041960863*l - 0.7034186147*m + 1.7076147010*s
}

// lch is a color from OKLCH: lightness from 0 to 1, chroma, and hue in
// degrees. It lowers the chroma until the screen can show the color, so the
// hue and the lightness stay.
func lch(l, c, h float64) rgb {
	a, b := math.Cos(h*math.Pi/180), math.Sin(h*math.Pi/180)
	for ; c > 0; c -= 0.005 {
		r, g, bl := labLinear(l, c*a, c*b)
		if min(r, g, bl) >= -0.001 && max(r, g, bl) <= 1.001 {
			return fromLab(l, c*a, c*b)
		}
	}
	return fromLab(l, 0, 0)
}

// palette holds the colors of the person's Rex theme, and the colors drawn
// from them. Only the background and the text come from the theme: a theme
// may draw all its colors in one hue, and the monitor needs hues that differ.
type palette struct {
	bg, fg                   rgb
	dim, faint, line         rgb // text and borders that step back
	green, yellow, red, blue rgb
	magenta, cyan, orange    rgb
	accent, sel, panel       rgb
	other, track             rgb              // machine use outside the agents, and the empty part of a bar
	ramp                     [6]rgb           // the agents' colors, in the list's order: hues far apart
	metric                   [nMetrics]rgb    // CPU, memory, power, network and disk
	wave                     [nMetrics][3]rgb // each metric's chart, from low to high
}

// loadPalette asks the terminal for its colors, then draws the rest from them.
func loadPalette() palette {
	p := palette{bg: hex("#16181d"), fg: hex("#d8dee9")}
	out := termenv.NewOutput(os.Stdout)
	ask := func(f func() termenv.Color) (rgb, bool) {
		done := make(chan termenv.Color, 1)
		go func() { done <- f() }()
		select {
		case c := <-done:
			if v, ok := c.(termenv.RGBColor); ok {
				return hex(string(v)), true
			}
		case <-time.After(300 * time.Millisecond):
		}
		return rgb{}, false
	}
	if c, ok := ask(out.BackgroundColor); ok {
		p.bg = c
	}
	if c, ok := ask(out.ForegroundColor); ok {
		p.fg = c
	}
	p.paint()
	return p
}

// paint draws the hues and the neutral colors from the background and the
// text. On a light background the hues are darker, so they read as well.
func (p *palette) paint() {
	shift := 0.0
	if l, _, _ := p.bg.lab(); l > 0.6 {
		shift = -0.24
	}
	hue := func(l, c, h float64) rgb { return lch(l+shift, c, h) }
	p.green = hue(0.8, 0.16, 150)
	p.yellow = hue(0.84, 0.15, 82)
	p.red = hue(0.7, 0.17, 25)
	p.blue = hue(0.72, 0.14, 255)
	p.magenta = hue(0.72, 0.17, 320)
	p.cyan = hue(0.82, 0.11, 210)
	p.orange = hue(0.76, 0.16, 55)
	p.accent = hue(0.8, 0.12, 195)
	p.ramp = [6]rgb{hue(0.8, 0.14, 165), hue(0.74, 0.15, 295), hue(0.84, 0.14, 85),
		hue(0.76, 0.13, 240), hue(0.74, 0.15, 350), hue(0.84, 0.15, 128)}
	p.metric = [nMetrics]rgb{hue(0.8, 0.13, 178), hue(0.74, 0.15, 295), hue(0.84, 0.14, 85),
		hue(0.76, 0.13, 240), hue(0.74, 0.15, 350)}
	p.wave = [nMetrics][3]rgb{
		{hue(0.6, 0.11, 190), hue(0.78, 0.16, 150), hue(0.88, 0.15, 100)},  // teal, green, yellow
		{hue(0.52, 0.14, 280), hue(0.68, 0.17, 315), hue(0.8, 0.13, 350)},  // indigo, violet, pink
		{hue(0.58, 0.13, 45), hue(0.76, 0.16, 65), hue(0.9, 0.14, 95)},     // amber, orange, light yellow
		{hue(0.52, 0.13, 260), hue(0.72, 0.13, 230), hue(0.88, 0.09, 195)}, // blue, sky, pale cyan
		{hue(0.55, 0.15, 345), hue(0.72, 0.16, 10), hue(0.85, 0.12, 50)},   // deep pink, rose, peach
	}
	p.dim = p.fg.mix(p.bg, 0.45)
	p.faint = p.fg.mix(p.bg, 0.68)
	p.line = p.fg.mix(p.bg, 0.82)
	p.sel = p.bg.mix(p.accent, 0.16)
	p.panel = p.bg.mix(p.fg, 0.04)
	p.other = p.fg.mix(p.bg, 0.68)
	p.track = p.fg.mix(p.bg, 0.8)
}

// along is the color at f, from 0 to 1, on a gradient through stops.
func along(stops []rgb, f float64) rgb {
	f = max(0, min(1, f)) * float64(len(stops)-1)
	i := min(int(f), len(stops)-2)
	return stops[i].mix(stops[i+1], f-float64(i))
}
