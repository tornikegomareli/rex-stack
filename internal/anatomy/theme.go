package anatomy

import (
	"fmt"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// Theme is the colors of the drawing: the background and text of the Rex
// theme, and a fixed hue for each role, so roles look the same in every
// theme.
type Theme struct {
	screen.Palette
	Card, CardHi, Edge, Grid screen.RGB
	Role                     map[Role]screen.RGB
	Heat                     []screen.RGB // from cold to hot
	Cycle                    screen.RGB
}

func NewTheme(p screen.Palette) Theme {
	shift := 0.0
	if p.Light {
		shift = -0.22
	}
	hue := func(l, c, h float64) screen.RGB { return screen.LCH(l+shift, c, h) }
	t := Theme{Palette: p}
	t.Card = p.Bg.Mix(p.Fg, 0.055)
	t.CardHi = p.Bg.Mix(p.Fg, 0.1)
	t.Edge = p.Fg.Mix(p.Bg, 0.62)
	t.Grid = p.Bg.Mix(p.Fg, 0.035)
	t.Role = map[Role]screen.RGB{
		Entry:   hue(0.84, 0.13, 85),
		UI:      hue(0.76, 0.15, 350),
		State:   hue(0.74, 0.15, 295),
		Network: hue(0.76, 0.13, 240),
		Decode:  hue(0.8, 0.12, 178),
		Storage: hue(0.78, 0.14, 55),
		Process: hue(0.72, 0.17, 25),
	}
	t.Heat = []screen.RGB{p.Line, p.Line.Mix(hue(0.6, 0.12, 60), 0.5), hue(0.68, 0.15, 55), hue(0.78, 0.18, 38)}
	t.Cycle = hue(0.68, 0.19, 22)
	return t
}

// roleOrder is the order roles are listed in.
var roleOrder = []Role{Entry, UI, State, Network, Decode, Storage, Process}

// short writes a count in at most four characters: 950, 1.2k, 12k.
func short(n int) string {
	switch {
	case n < 1000:
		return fmt.Sprint(n)
	case n < 10000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	default:
		return fmt.Sprintf("%dk", n/1000)
	}
}
