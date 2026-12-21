package screen

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"golang.org/x/sys/unix"
)

// Key is a Key press: a name such as "up", "enter" or "ctrl+c", or the
// character typed.
type Key string

// Click is a mouse press or a turn of the wheel, at a Cell.
type Click struct {
	X, Y   int
	Button int // 0 left, 64 wheel up, 65 wheel down
}

// Term is the terminal in raw mode, on the alternate screen. It remembers the
// cells on screen and writes only the cells that change.
type Term struct {
	fd   int
	old  *unix.Termios
	out  io.Writer
	prev []Cell
	w    int
	buf  []byte
}

func Open() (*Term, error) {
	fd := int(os.Stdin.Fd())
	old, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return nil, err
	}
	raw := *old
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &raw); err != nil {
		return nil, err
	}
	// The alternate screen, no cursor, no wrap at the right edge, and mouse
	// presses in SGR form.
	os.Stdout.WriteString("\x1b[?1049h\x1b[?25l\x1b[?7l\x1b[?1000h\x1b[?1006h")
	return &Term{fd: fd, old: old, out: os.Stdout}, nil
}

func (t *Term) Close() {
	os.Stdout.WriteString("\x1b[?1006l\x1b[?1000l\x1b[?7h\x1b[?25h\x1b[0m\x1b[?1049l")
	unix.IoctlSetTermios(t.fd, unix.TIOCSETA, t.old)
}

func (t *Term) Size() (int, int) {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 {
		return 80, 24
	}
	return int(ws.Col), int(ws.Row)
}

// read sends each Key and Click typed until stdin closes.
func (t *Term) Read(events chan<- any) {
	buf := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			close(events)
			return
		}
		parse(buf[:n], func(e any) { events <- e })
	}
}

// draw writes the cells that changed since the last frame, as one
// synchronized update, so the terminal never shows half a frame.
func (t *Term) Draw(c *Canvas) {
	b := append(t.buf[:0], "\x1b[?2026h\x1b[0m"...)
	if t.w != c.W || len(t.prev) != len(c.cells) {
		// A new size: clear the screen, which leaves every Cell blank.
		b = append(b, "\x1b[2J"...)
		t.prev = make([]Cell, len(c.cells))
		for i := range t.prev {
			t.prev[i] = Cell{ch: ' '}
		}
		t.w = c.W
	}
	cur := Style{fg: RGB{1, 2, 3}} // after a reset, no color is known
	cx, cy := -1, -1
	for y := 0; y < c.H; y++ {
		for x := 0; x < c.W; x++ {
			i := y*c.W + x
			if c.cells[i] == t.prev[i] {
				continue
			}
			// The right half of a wide rune, or a Cell where one was: write
			// from the Cell before it, unless that Cell was just written.
			// Otherwise narrow text over a wide rune steps back to the same
			// Cell forever.
			if x > 0 && (c.cells[i].ch == 0 || t.prev[i].ch == 0) && (cx != x || cy != y) {
				x--
				i--
			}
			p := c.cells[i]
			if p.ch == 0 {
				p.ch = ' '
			}
			if cx != x || cy != y {
				b = append(b, "\x1b["...)
				b = strconv.AppendInt(b, int64(y+1), 10)
				b = append(b, ';')
				b = strconv.AppendInt(b, int64(x+1), 10)
				b = append(b, 'H')
			}
			st := p.st
			blank := p.ch == ' ' && st.hasBg == cur.hasBg && (!st.hasBg || st.bg == cur.bg)
			if !blank && st != cur {
				b = appendStyle(b, cur, st)
				cur = st
			}
			b = utf8.AppendRune(b, p.ch)
			b = append(b, p.mark...)
			t.prev[i] = c.cells[i]
			w := 1
			if runewidth.RuneWidth(p.ch) == 2 && x+1 < c.W {
				w = 2
				t.prev[i+1] = c.cells[i+1]
			}
			x += w - 1
			cx, cy = x+1, y
		}
	}
	b = append(b, "\x1b[?2026l"...)
	t.out.Write(b)
	t.buf = b
}

// appendStyle writes the codes that change one Style into the next.
func appendStyle(b []byte, from, to Style) []byte {
	if (from.bold && !to.bold) || (from.hasBg && !to.hasBg) {
		b = append(b, "\x1b[0m"...)
		from = Style{fg: RGB{1, 2, 3}} // not a color in use, so the color is written
	}
	if to.bold && !from.bold {
		b = append(b, "\x1b[1m"...)
	}
	if to.fg != from.fg {
		b = appendColor(b, 38, to.fg)
	}
	if to.hasBg && (!from.hasBg || to.bg != from.bg) {
		b = appendColor(b, 48, to.bg)
	}
	return b
}

func appendColor(b []byte, kind int, c RGB) []byte {
	b = append(b, "\x1b["...)
	b = strconv.AppendInt(b, int64(kind), 10)
	b = append(b, ";2;"...)
	b = strconv.AppendInt(b, int64(c.R), 10)
	b = append(b, ';')
	b = strconv.AppendInt(b, int64(c.G), 10)
	b = append(b, ';')
	b = strconv.AppendInt(b, int64(c.B), 10)
	return append(b, 'm')
}

var sequences = map[string]Key{
	"\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left",
	"\x1bOA": "up", "\x1bOB": "down", "\x1bOC": "right", "\x1bOD": "left",
	"\x1b[H": "home", "\x1b[F": "end", "\x1bOH": "home", "\x1bOF": "end",
	"\x1b[1~": "home", "\x1b[4~": "end", "\x1b[7~": "home", "\x1b[8~": "end",
	"\x1b[5~": "pgup", "\x1b[6~": "pgdown", "\x1b[Z": "shift+tab",
	"\x1b[1;2A": "shift+up", "\x1b[1;2B": "shift+down",
}

var controls = map[byte]Key{
	0x03: "ctrl+c", 0x04: "ctrl+d", 0x09: "tab", 0x0a: "enter", 0x0d: "enter",
	0x0e: "ctrl+n", 0x10: "ctrl+p", 0x13: "ctrl+s", 0x15: "ctrl+u", 0x08: "backspace", 0x7f: "backspace", 0x1b: "esc",
}

// parse splits what the terminal sent into keys and clicks. It drops
// sequences it does not know.
func parse(b []byte, emit func(any)) {
	for len(b) > 0 {
		n := 1
		switch {
		case b[0] == 0x1b && len(b) > 2 && b[1] == '[':
			// A control sequence: parameters, then one final byte.
			n = 2
			for n < len(b) && (b[n] < 0x40 || b[n] > 0x7e) {
				n++
			}
			n = min(n+1, len(b))
			seq := string(b[:n])
			if c, ok := mouse(seq); ok {
				emit(c)
			} else if p, ok := pixels(seq); ok {
				emit(p)
			} else if k, ok := sequences[seq]; ok {
				emit(k)
			}
		case b[0] == 0x1b && len(b) > 2 && b[1] == 'O':
			n = 3
			if k, ok := sequences[string(b[:3])]; ok {
				emit(k)
			}
		case controls[b[0]] != "":
			emit(controls[b[0]])
		case b[0] < 0x20:
		default:
			r, size := utf8.DecodeRune(b)
			n = size
			emit(Key(string(r)))
		}
		b = b[n:]
	}
}

// Pixels is the size of the terminal's text area in pixels, which it sends
// when asked with CSI 14 t.
type Pixels struct{ W, H int }

func pixels(seq string) (Pixels, bool) {
	var p Pixels
	if _, err := fmt.Sscanf(seq, "\x1b[4;%d;%dt", &p.H, &p.W); err != nil || p.W <= 0 || p.H <= 0 {
		return p, false
	}
	return p, true
}

// mouse reads an SGR mouse report: ESC [ < button ; x ; y M for a press.
func mouse(seq string) (Click, bool) {
	if !strings.HasPrefix(seq, "\x1b[<") || !strings.HasSuffix(seq, "M") {
		return Click{}, false
	}
	f := strings.Split(seq[3:len(seq)-1], ";")
	if len(f) != 3 {
		return Click{}, false
	}
	b, e1 := strconv.Atoi(f[0])
	x, e2 := strconv.Atoi(f[1])
	y, e3 := strconv.Atoi(f[2])
	if e1 != nil || e2 != nil || e3 != nil {
		return Click{}, false
	}
	return Click{X: x - 1, Y: y - 1, Button: b}, true
}
