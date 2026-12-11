package prs

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// theme has the inbox's colors. The background and text come from the
// terminal. The hues are the monitor's, fixed, because some Rex themes make
// all their ANSI colors one hue.
type theme struct {
	bg, fg, dim, faint, sel, rule    lipgloss.Color
	green, yellow, red, blue, accent lipgloss.Color
	violet, orange                   lipgloss.Color
}

func loadTheme() theme {
	lipgloss.SetColorProfile(termenv.TrueColor)
	out := termenv.NewOutput(os.Stdout)
	bg := query(out.BackgroundColor, "#16181d")
	fg := query(out.ForegroundColor, "#d8dee9")
	t := theme{
		bg: lipgloss.Color(bg), fg: lipgloss.Color(fg),
		dim: mix(bg, fg, 0.62), faint: mix(bg, fg, 0.38), sel: mix(bg, fg, 0.09), rule: mix(bg, fg, 0.16),
	}
	// The same hues in OKLCH, 0.24 darker on a light background.
	if luminance(bg) < 0.6 {
		t.green, t.yellow, t.red, t.blue = "#66da85", "#fbc044", "#f66d67", "#65a7fa"
		t.accent, t.violet, t.orange = "#44d6d6", "#b296ff", "#fd923e"
	} else {
		t.green, t.yellow, t.red, t.blue = "#018c3f", "#a47807", "#a21921", "#195daa"
		t.accent, t.violet, t.orange = "#098585", "#6b4cae", "#9f5102"
	}
	return t
}

// query asks the terminal for a color, and gives up after a moment.
func query(ask func() termenv.Color, fallback string) string {
	done := make(chan termenv.Color, 1)
	go func() { done <- ask() }()
	select {
	case c := <-done:
		if rgb, ok := c.(termenv.RGBColor); ok {
			return string(rgb)
		}
	case <-time.After(300 * time.Millisecond):
	}
	return fallback
}

func parse(hex string) (r, g, b float64) {
	var ri, gi, bi int
	fmt.Sscanf(strings.TrimPrefix(hex, "#"), "%02x%02x%02x", &ri, &gi, &bi)
	return float64(ri), float64(gi), float64(bi)
}

func mix(base, over string, amount float64) lipgloss.Color {
	r1, g1, b1 := parse(base)
	r2, g2, b2 := parse(over)
	f := func(a, b float64) int { return int(a + (b-a)*amount + 0.5) }
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", f(r1, r2), f(g1, g2), f(b1, b2)))
}

func luminance(hex string) float64 {
	r, g, b := parse(hex)
	return (0.2126*r + 0.7152*g + 0.0722*b) / 255
}
