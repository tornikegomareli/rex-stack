package monitor

import (
	"math"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/muesli/termenv"

	"github.com/tornikegomareli/rex-stack/internal/rex"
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
	l := math.Pow(L+0.3963377774*a+0.2158037573*b, 3)
	m := math.Pow(L-0.1055613458*a-0.0638541728*b, 3)
	s := math.Pow(L-0.0894841775*a-1.2914855480*b, 3)
	return rgb{
		gamma(4.0767416621*l - 3.3077115913*m + 0.2309699292*s),
		gamma(-1.2684380046*l + 2.6097574011*m - 0.3413193965*s),
		gamma(-0.0041960863*l - 0.7034186147*m + 1.7076147010*s),
	}
}

// palette holds the colors of the person's Rex theme, and the colors drawn
// from them.
type palette struct {
	bg, fg                   rgb
	ansi                     [16]rgb
	dim, faint, line         rgb // text and borders that step back
	green, yellow, red, blue rgb
	magenta, cyan, orange    rgb
	accent, sel, panel       rgb
	other, track             rgb    // machine use outside the agents, and the empty part of a bar
	ramp                     [6]rgb // the agents' colors: one family, from mint to slate
}

// loadPalette asks the terminal for its colors, and Rex for its theme's
// palette, then draws the rest from them.
func loadPalette(block string) palette {
	p := palette{bg: hex("#16181d"), fg: hex("#d8dee9")}
	defaults := []string{"#1d1f21", "#dd6866", "#59ca98", "#d1b361", "#4f8ed0", "#8d79c6", "#45bfcf", "#a1b3c1",
		"#4a606f", "#ee8382", "#7ddeb1", "#e3cb82", "#79aadb", "#a895da", "#6cd6e4", "#deebf2"}
	for i, h := range defaults {
		p.ansi[i] = hex(h)
	}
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
	if block != "" {
		readAnsi(block, &p.ansi)
	}
	p.green, p.yellow, p.red, p.blue = p.ansi[2], p.ansi[3], p.ansi[1], p.ansi[4]
	p.magenta, p.cyan = p.ansi[5], p.ansi[6]
	p.orange = p.yellow.mix(p.red, 0.5)
	p.accent = p.cyan
	p.dim = p.fg.mix(p.bg, 0.45)
	p.faint = p.fg.mix(p.bg, 0.68)
	p.line = p.fg.mix(p.bg, 0.82)
	p.sel = p.bg.mix(p.accent, 0.16)
	p.panel = p.bg.mix(p.fg, 0.04)
	p.other = p.fg.mix(p.bg, 0.68)
	p.track = p.fg.mix(p.bg, 0.8)
	p.ramp = [6]rgb{p.green.mix(p.fg, 0.35), p.green, p.green.mix(p.cyan, 0.5), p.cyan,
		p.cyan.mix(p.blue, 0.6), p.blue.mix(p.dim, 0.45)}
	return p
}

var oscPalette = regexp.MustCompile(`\x1b\]4;(\d+);rgb:([0-9a-fA-F]{2})[0-9a-fA-F]*/([0-9a-fA-F]{2})[0-9a-fA-F]*/([0-9a-fA-F]{2})`)

// readAnsi reads the first 16 colors of the theme from Rex, which writes the
// palette at the start of a pane's escape sequences.
func readAnsi(block string, ansi *[16]rgb) {
	place, err := rex.Locate(block)
	if err != nil {
		return
	}
	var res struct {
		Content string `json:"content"`
	}
	err = rex.Call(place.Session, rex.Terminal+".format", map[string]any{
		"block_id": block, "args": map[string]any{"format": "vt", "extra_palette": true, "max_bytes": 8192},
	}, &res)
	if err != nil {
		return
	}
	for _, m := range oscPalette.FindAllStringSubmatch(res.Content, -1) {
		i, _ := strconv.Atoi(m[1])
		if i < 16 {
			r, _ := strconv.ParseUint(m[2], 16, 8)
			g, _ := strconv.ParseUint(m[3], 16, 8)
			b, _ := strconv.ParseUint(m[4], 16, 8)
			ansi[i] = rgb{uint8(r), uint8(g), uint8(b)}
		}
	}
}
