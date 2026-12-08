package diffview

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// Theme holds the colors. Text colors are the terminal's own ANSI colors, so
// the view follows the Rex theme. Line tints mix a color into the terminal's
// background, the way delta and diffview.nvim tint lines.
type Theme struct {
	Dark                    bool
	Add, AddEmph            lipgloss.Color
	Del, DelEmph            lipgloss.Color
	Cursor, Panel, Bg       lipgloss.Color
	Accent, Green, Red, Dim lipgloss.Color
}

const (
	green = "#3fb950"
	red   = "#f85149"
)

// LoadTheme asks the terminal for its background color.
func LoadTheme() Theme {
	lipgloss.SetColorProfile(termenv.TrueColor)
	bg := queryBackground()
	dark := luminance(bg) < 0.5
	ink := "#ffffff"
	if !dark {
		ink = "#000000"
	}
	return Theme{
		Dark:    dark,
		Bg:      lipgloss.Color(bg),
		Add:     mix(bg, green, 0.13),
		AddEmph: mix(bg, green, 0.34),
		Del:     mix(bg, red, 0.12),
		DelEmph: mix(bg, red, 0.32),
		Cursor:  mix(bg, ink, 0.06),
		Panel:   mix(bg, ink, 0.07),
		Accent:  lipgloss.Color("4"),
		Green:   lipgloss.Color("2"),
		Red:     lipgloss.Color("1"),
		Dim:     lipgloss.Color("8"),
	}
}

func queryBackground() string {
	out := termenv.NewOutput(os.Stdout)
	done := make(chan termenv.Color, 1)
	go func() { done <- out.BackgroundColor() }()
	select {
	case c := <-done:
		if rgb, ok := c.(termenv.RGBColor); ok {
			return string(rgb)
		}
	case <-time.After(300 * time.Millisecond):
	}
	return "#16181d"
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

// syntaxColor gives a token type its ANSI color, or "" for the default text color.
func syntaxColor(t chroma.TokenType) (color string, italic bool) {
	switch {
	case t.InCategory(chroma.Comment):
		return "8", true
	case t == chroma.KeywordType || t == chroma.NameClass || t == chroma.NameBuiltin || t == chroma.NameNamespace:
		return "6", false
	case t.InSubCategory(chroma.LiteralNumber) || t == chroma.KeywordConstant || t == chroma.NameConstant:
		return "3", false
	case t.InCategory(chroma.Keyword):
		return "5", false
	case t == chroma.NameFunction || t == chroma.NameFunctionMagic:
		return "4", false
	case t == chroma.NameDecorator || t == chroma.NameAttribute || t == chroma.NameTag:
		return "3", false
	case t.InSubCategory(chroma.LiteralString):
		return "2", false
	}
	return "", false
}
