// Package snapshot draws a Rex pane as a PNG, with secrets masked.
package snapshot

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// Color is a terminal color: the default, an index into the palette, or RGB.
type Color struct {
	Kind    int // 0 default, 1 palette, 2 RGB
	Index   int
	R, G, B uint8
}

// Cell is one character on the screen.
type Cell struct {
	Rune                     rune
	Width                    int
	Fg, Bg                   Color
	Bold, Dim, Italic, Under bool
	Inverse                  bool
	Masked                   bool
}

// Screen is what a pane shows.
type Screen struct {
	Palette [256][3]uint8
	Rows    [][]Cell
	Cols    int
}

// Capture reads the visible screen of a block.
func Capture(place rex.Place, block string) (*Screen, error) {
	var size struct {
		Columns int `json:"columns"`
		Rows    int `json:"rows"`
	}
	if err := rex.Call(place.Session, "com.superlogical.terminal.size", map[string]any{"block_id": block}, &size); err != nil {
		return nil, err
	}
	text, err := readVT(place.Session, block)
	if err != nil {
		return nil, err
	}
	s := &Screen{Cols: size.Columns}
	s.Palette = defaultPalette()
	text = s.readPalette(text)
	lines := strings.Split(text, "\r\n")
	if len(lines) > size.Rows {
		lines = lines[len(lines)-size.Rows:]
	}
	for _, l := range lines {
		s.Rows = append(s.Rows, parseLine(l))
	}
	s.trim()
	return s, nil
}

// readVT reads the screen and scrollback as escape sequences. The palette is
// at the start and the screen at the end, so a long scrollback is read as its
// first part and its last part.
func readVT(session, block string) (string, error) {
	const most = 983040
	var first struct {
		Content string `json:"content"`
		ID      int    `json:"id"`
		Total   int    `json:"total"`
		EOF     bool   `json:"eof"`
	}
	err := rex.Call(session, "com.superlogical.terminal.format", map[string]any{
		"block_id": block, "args": map[string]any{"format": "vt", "extra_palette": true, "max_bytes": most},
	}, &first)
	if err != nil {
		return "", err
	}
	if first.ID == 0 || first.EOF {
		return first.Content, nil
	}
	head := first.Content
	if i := strings.LastIndex(head, "\x1b\\"); i >= 0 {
		head = head[:i+2] // keep only the palette
	}
	var tail strings.Builder
	offset := max(len(first.Content), first.Total-most)
	for {
		var part struct {
			Data string `json:"data"`
			EOF  bool   `json:"eof"`
		}
		err := rex.Call(session, "com.superlogical.terminal.blob_read", map[string]any{
			"block_id": block, "args": map[string]any{"id": first.ID, "offset": offset, "max_bytes": most},
		}, &part)
		if err != nil {
			return "", err
		}
		tail.WriteString(part.Data)
		offset += len(part.Data)
		if part.EOF || part.Data == "" {
			break
		}
	}
	t := tail.String()
	if i := strings.Index(t, "\r\n"); i >= 0 {
		t = t[i+2:] // the first line may start partway
	}
	return head + t, nil
}

var oscPalette = regexp.MustCompile(`\x1b\]4;(\d+);rgb:([0-9a-fA-F]{2})[0-9a-fA-F]*/([0-9a-fA-F]{2})[0-9a-fA-F]*/([0-9a-fA-F]{2})[0-9a-fA-F]*(?:\x1b\\|\x07)`)

func (s *Screen) readPalette(text string) string {
	end := 0
	for _, m := range oscPalette.FindAllStringSubmatchIndex(text, -1) {
		if m[0] != end {
			break // only the palette at the start
		}
		i, _ := strconv.Atoi(text[m[2]:m[3]])
		if i >= 0 && i < 256 {
			for k := 0; k < 3; k++ {
				v, _ := strconv.ParseUint(text[m[4+2*k]:m[5+2*k]], 16, 8)
				s.Palette[i][k] = uint8(v)
			}
		}
		end = m[1]
	}
	return text[end:]
}

func defaultPalette() [256][3]uint8 {
	var p [256][3]uint8
	base := [16][3]uint8{
		{0, 0, 0}, {205, 49, 49}, {13, 188, 121}, {229, 229, 16}, {36, 114, 200}, {188, 63, 188}, {17, 168, 205}, {229, 229, 229},
		{102, 102, 102}, {241, 76, 76}, {35, 209, 139}, {245, 245, 67}, {59, 142, 234}, {214, 112, 214}, {41, 184, 219}, {255, 255, 255},
	}
	copy(p[:16], base[:])
	steps := []uint8{0, 95, 135, 175, 215, 255}
	for i := 0; i < 216; i++ {
		p[16+i] = [3]uint8{steps[i/36], steps[i/6%6], steps[i%6]}
	}
	for i := 0; i < 24; i++ {
		v := uint8(8 + i*10)
		p[232+i] = [3]uint8{v, v, v}
	}
	return p
}

// parseLine reads one line of text and SGR escape sequences into cells.
func parseLine(line string) []Cell {
	var cells []Cell
	var cur Cell
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		if r == 0x1b && i+1 < len(rs) {
			switch rs[i+1] {
			case '[':
				j := i + 2
				for j < len(rs) && (rs[j] < 0x40 || rs[j] > 0x7e) {
					j++
				}
				if j < len(rs) && rs[j] == 'm' {
					applySGR(&cur, string(rs[i+2:j]))
				}
				if j < len(rs) && rs[j] == 'C' { // cursor forward: blank cells
					n, err := strconv.Atoi(string(rs[i+2 : j]))
					if err != nil || n < 1 {
						n = 1
					}
					for range n {
						cells = append(cells, Cell{Rune: ' ', Width: 1})
					}
				}
				i = j
			case ']': // OSC, such as a hyperlink: skip to its end
				j := i + 2
				for j < len(rs) && rs[j] != 0x07 && !(rs[j] == 0x1b && j+1 < len(rs) && rs[j+1] == '\\') {
					j++
				}
				if j < len(rs) && rs[j] == 0x1b {
					j++
				}
				i = j
			default:
				i++
			}
			continue
		}
		if r < 0x20 {
			continue
		}
		c := cur
		c.Rune = r
		c.Width = runewidth.RuneWidth(r)
		if c.Width == 0 {
			continue
		}
		cells = append(cells, c)
	}
	return cells
}

func applySGR(c *Cell, params string) {
	if params == "" {
		params = "0"
	}
	ps := strings.FieldsFunc(params, func(r rune) bool { return r == ';' || r == ':' })
	num := func(k int) int {
		if k >= len(ps) {
			return 0
		}
		n, _ := strconv.Atoi(ps[k])
		return n
	}
	for k := 0; k < len(ps); k++ {
		switch p := num(k); {
		case p == 0:
			*c = Cell{}
		case p == 1:
			c.Bold = true
		case p == 2:
			c.Dim = true
		case p == 3:
			c.Italic = true
		case p == 4:
			c.Under = true
		case p == 7:
			c.Inverse = true
		case p == 22:
			c.Bold, c.Dim = false, false
		case p == 23:
			c.Italic = false
		case p == 24:
			c.Under = false
		case p == 27:
			c.Inverse = false
		case p >= 30 && p <= 37:
			c.Fg = Color{Kind: 1, Index: p - 30}
		case p >= 90 && p <= 97:
			c.Fg = Color{Kind: 1, Index: p - 90 + 8}
		case p >= 40 && p <= 47:
			c.Bg = Color{Kind: 1, Index: p - 40}
		case p >= 100 && p <= 107:
			c.Bg = Color{Kind: 1, Index: p - 100 + 8}
		case p == 39:
			c.Fg = Color{}
		case p == 49:
			c.Bg = Color{}
		case p == 38 || p == 48:
			var col Color
			if num(k+1) == 5 {
				col = Color{Kind: 1, Index: num(k + 2)}
				k += 2
			} else if num(k+1) == 2 {
				col = Color{Kind: 2, R: uint8(num(k + 2)), G: uint8(num(k + 3)), B: uint8(num(k + 4))}
				k += 4
			}
			if p == 38 {
				c.Fg = col
			} else {
				c.Bg = col
			}
		}
	}
}

func (s *Screen) trim() {
	blank := func(row []Cell) bool {
		for _, c := range row {
			if c.Rune != ' ' || c.Bg.Kind != 0 {
				return false
			}
		}
		return true
	}
	for len(s.Rows) > 0 && blank(s.Rows[len(s.Rows)-1]) {
		s.Rows = s.Rows[:len(s.Rows)-1]
	}
	for len(s.Rows) > 0 && blank(s.Rows[0]) {
		s.Rows = s.Rows[1:]
	}
}

// Secrets that are masked by default.
var defaultMasks = []string{
	`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`,
	`sk-[A-Za-z0-9_-]{16,}`,
	`gh[pousr]_[A-Za-z0-9]{20,}`,
	`github_pat_[A-Za-z0-9_]{20,}`,
	`xox[abposr]-[A-Za-z0-9-]{10,}`,
	`AKIA[0-9A-Z]{16}`,
	`eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`,
	`(?i)bearer\s+[A-Za-z0-9._~+/-]{16,}`,
}

// Mask marks the cells that match a secret pattern, and returns how many
// matches it masked.
func (s *Screen) Mask(extra []string) (int, error) {
	var res []*regexp.Regexp
	for _, p := range append(defaultMasks, extra...) {
		re, err := regexp.Compile(p)
		if err != nil {
			return 0, fmt.Errorf("mask %q: %w", p, err)
		}
		res = append(res, re)
	}
	n := 0
	for _, row := range s.Rows {
		// Map byte offsets in the row's text to cells.
		var sb strings.Builder
		var at []int
		for i, c := range row {
			for range len(string(c.Rune)) {
				at = append(at, i)
			}
			sb.WriteRune(c.Rune)
		}
		text := sb.String()
		for _, re := range res {
			for _, m := range re.FindAllStringIndex(text, -1) {
				n++
				for b := m[0]; b < m[1]; b++ {
					row[at[b]].Masked = true
				}
			}
		}
	}
	return n, nil
}
