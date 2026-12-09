package monitor

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// sgr writes the escape codes for a foreground color, a background color and
// bold. Rows are drawn 30 times a second, and lipgloss takes most of a frame's
// time, so rows are painted with these codes instead.
func sgr(fg, bg lipgloss.TerminalColor, bold bool) string {
	var codes []string
	if bold {
		codes = append(codes, "1")
	}
	if c, ok := fg.(lipgloss.Color); ok && c != "" {
		codes = append(codes, color(string(c), false))
	}
	if c, ok := bg.(lipgloss.Color); ok && c != "" {
		codes = append(codes, color(string(c), true))
	}
	if len(codes) == 0 {
		return ""
	}
	return "\x1b[" + strings.Join(codes, ";") + "m"
}

// color writes one color: an ANSI number such as "3", or "#rrggbb".
func color(c string, bg bool) string {
	base := 38
	if bg {
		base = 48
	}
	if strings.HasPrefix(c, "#") && len(c) == 7 {
		r, _ := strconv.ParseUint(c[1:3], 16, 8)
		g, _ := strconv.ParseUint(c[3:5], 16, 8)
		b, _ := strconv.ParseUint(c[5:7], 16, 8)
		return strconv.Itoa(base) + ";2;" + strconv.FormatUint(r, 10) + ";" + strconv.FormatUint(g, 10) + ";" + strconv.FormatUint(b, 10)
	}
	n, err := strconv.Atoi(c)
	switch {
	case err != nil:
		return strconv.Itoa(base + 1) // the default color
	case n < 8:
		return strconv.Itoa(base - 8 + n)
	case n < 16:
		return strconv.Itoa(base + 52 + n - 8)
	}
	return strconv.Itoa(base) + ";5;" + c
}

// pen builds one line of colored text.
type pen struct {
	b   strings.Builder
	bg  lipgloss.TerminalColor
	set string // the codes in effect
}

// write adds text in a foreground color, on the pen's background.
func (p *pen) write(text string, fg lipgloss.TerminalColor, bold bool) {
	if text == "" {
		return
	}
	codes := sgr(fg, p.bg, bold)
	if codes != p.set {
		if p.set != "" {
			p.b.WriteString("\x1b[0m")
		}
		p.b.WriteString(codes)
		p.set = codes
	}
	p.b.WriteString(text)
}

func (p *pen) String() string {
	if p.set != "" {
		return p.b.String() + "\x1b[0m"
	}
	return p.b.String()
}
