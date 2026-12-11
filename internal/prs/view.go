package prs

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

// seg is a run of text in one color.
type seg struct {
	s    string
	c    lipgloss.Color
	bold bool
}

// row draws a line m.w cells wide on bg: left from the left edge, cut where
// it would meet right, and right against the right edge.
func (m *model) row(bg lipgloss.Color, left, right []seg) string {
	rw := 0
	for _, s := range right {
		rw += runewidth.StringWidth(s.s)
	}
	room := m.w - rw
	var b strings.Builder
	paint := func(s seg) {
		st := lipgloss.NewStyle().Foreground(s.c).Bold(s.bold)
		if bg != "" {
			st = st.Background(bg)
		}
		b.WriteString(st.Render(s.s))
	}
	used := 0
	for _, s := range left {
		w := runewidth.StringWidth(s.s)
		if used+w > room-1 && len(right) > 0 || used+w > room {
			s.s = runewidth.Truncate(s.s, max(0, room-used-1), "…")
			if s.s != "" {
				paint(s)
				used += runewidth.StringWidth(s.s)
			}
			break
		}
		paint(s)
		used += w
	}
	paint(seg{s: strings.Repeat(" ", max(0, room-used))})
	for _, s := range right {
		paint(s)
	}
	return b.String()
}

func (m *model) View() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	if m.send != nil {
		return m.sendView()
	}
	t := m.th
	out := make([]string, 0, m.h)

	var status []seg
	switch {
	case m.loading:
		status = []seg{{"reading GitHub…", t.faint, false}}
	case !m.inbox.At.IsZero():
		status = []seg{{"updated " + ago(m.inbox.At), t.faint, false}}
	}
	out = append(out, m.row("", []seg{{" Pull requests", t.fg, true}}, append(status, seg{s: " "})))
	switch {
	case m.typing:
		out = append(out, m.row("", []seg{{" / ", t.accent, true}, {m.filter + "▏", t.fg, false}}, nil))
	case m.filter != "":
		out = append(out, m.row("", []seg{{" / ", t.faint, false}, {m.filter, t.dim, false}, {"   esc clears", t.faint, false}}, nil))
	default:
		out = append(out, "")
	}

	body := m.listLines()
	h := m.listH()
	for i := range h {
		if m.top+i < len(body) {
			out = append(out, body[m.top+i])
		} else {
			out = append(out, "")
		}
	}

	switch {
	case m.err != "":
		out = append(out, m.row("", []seg{{" " + m.err, t.red, false}}, nil))
	case m.said != "" && time.Since(m.saidAt) < sayFor:
		out = append(out, m.row("", []seg{{" " + m.said, m.sayCol, false}}, nil))
	default:
		out = append(out, "")
	}
	out = append(out, m.keys([][2]string{{"enter", "diff"}, {"s", "send to agent"}, {"o", "open"}, {"/", "filter"}, {"r", "refresh"}, {"q", "quit"}}))
	return strings.Join(out, "\n")
}

func (m *model) keys(pairs [][2]string) string {
	segs := []seg{{s: " "}}
	for _, p := range pairs {
		segs = append(segs, seg{p[0], m.th.dim, true}, seg{" " + p[1] + "  ", m.th.faint, false})
	}
	return m.row("", segs, nil)
}

func ago(t time.Time) string {
	if time.Since(t) < time.Minute {
		return "just now"
	}
	return age(t) + " ago"
}

// listLines draws every line of the list, as lines() places them.
func (m *model) listLines() []string {
	t := m.th
	if len(m.items) == 0 {
		msg := "No open pull requests."
		switch {
		case m.filter != "":
			msg = "No pull request matches."
		case m.inbox.At.IsZero() && m.err == "":
			msg = "Reading GitHub…"
		case m.inbox.At.IsZero():
			msg = ""
		}
		return []string{m.row("", []seg{{"  " + msg, t.dim, false}}, nil)}
	}
	var out []string
	for i, it := range m.items {
		if it.pr == nil {
			if i > 0 {
				out = append(out, "")
			}
			out = append(out, m.row("", []seg{{"  " + it.header, t.faint, true}, {fmt.Sprintf("  %d", it.count), t.faint, false}}, nil))
			continue
		}
		a, b := m.prLines(it, i == m.cur)
		out = append(out, a, b)
	}
	return out
}

// prLines draws a pull request: its checks, number, title and age, then its
// repository, the pane that works on it, and its review.
func (m *model) prLines(it item, sel bool) (string, string) {
	t, p := m.th, it.pr
	var bg lipgloss.Color
	bar := seg{s: " "}
	if sel {
		bg, bar = t.sel, seg{"▌", t.accent, false}
	}
	glyph := seg{"○", t.faint, false}
	switch p.Checks.State() {
	case "passed":
		glyph = seg{"✓", t.green, true}
	case "failed":
		glyph = seg{"✕", t.red, true}
	case "running":
		glyph = seg{"●", t.yellow, false}
	}
	title := seg{p.Title, t.fg, sel}
	if p.Draft {
		title.c = t.dim
	}
	first := m.row(bg, []seg{bar, {s: " "}, glyph, {fmt.Sprintf(" #%d ", p.Number), t.dim, false}, title}, []seg{{age(p.Updated) + " ", t.faint, false}})

	dot := seg{" · ", t.faint, false}
	line := []seg{{s: "      "}, {short(p.Repo), t.dim, false}}
	if o := it.owner; o != nil {
		line = append(line, dot)
		if a := o.Agent(); a != "" {
			line = append(line, seg{a, m.stateColor(o.State()), true}, seg{" " + o.Folder(), t.dim, false})
			if s := o.State(); s != "" {
				line = append(line, seg{" " + s, m.stateColor(s), false})
			}
		} else {
			line = append(line, seg{"shell " + o.Folder(), t.faint, false})
		}
	} else if p.Asked && p.Author != "" {
		line = append(line, dot, seg{"by " + p.Author, t.dim, false})
	}
	if n := len(p.Checks.Failed); n > 0 {
		line = append(line, dot, seg{plural(n, "check failed", "checks failed"), t.red, false})
	} else if p.Checks.Running > 0 {
		line = append(line, dot, seg{fmt.Sprintf("%d running", p.Checks.Running), t.yellow, false})
	}
	switch p.Review {
	case "APPROVED":
		line = append(line, dot, seg{"approved", t.green, false})
	case "CHANGES_REQUESTED":
		line = append(line, dot, seg{"changes requested", t.red, false})
	}
	if p.Threads > 0 {
		line = append(line, dot, seg{plural(p.Threads, "open thread", "open threads"), t.yellow, false})
	}
	if p.Draft {
		line = append(line, dot, seg{"draft", t.faint, false})
	}
	return first, m.row(bg, line, nil)
}

func (m *model) stateColor(state string) lipgloss.Color {
	switch state {
	case "working":
		return m.th.accent
	case "blocked", "waiting":
		return m.th.yellow
	case "error":
		return m.th.red
	}
	return m.th.violet
}

// sendView shows what goes to the agent, and where.
func (m *model) sendView() string {
	t, s := m.th, m.send
	var out []string
	out = append(out, m.row("", []seg{{fmt.Sprintf(" Send #%d", s.pr.Number), t.fg, true}, {" " + s.pr.Title, t.dim, false}}, []seg{{short(s.pr.Repo) + " ", t.faint, false}}))

	var to []seg
	switch {
	case !s.gathered:
		to = []seg{{" Reading the feedback…", t.dim, false}}
	case s.tErr != nil:
		to = []seg{{" " + s.tErr.Error(), t.red, false}}
	case s.target.Waiting():
		to = []seg{{" " + s.target.Pane.Agent() + " waits for an answer in " + s.target.Pane.Folder() + ". Answer it, then send.", t.yellow, false}}
	default:
		to = []seg{{" to ", t.faint, false}, {s.target.Describe(), t.accent, false}}
	}
	out = append(out, m.row("", to, nil))
	what := ""
	if s.gathered && s.fbErr == nil {
		what = s.fb.Count()
		if what == "" {
			what = "Nothing to fix. Press n to write a note."
		}
	}
	out = append(out, m.row("", []seg{{" " + what, t.dim, false}}, nil))
	out = append(out, m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil))

	var body []string
	switch {
	case s.fbErr != nil:
		body = []string{m.row("", []seg{{" " + s.fbErr.Error(), t.red, false}}, nil)}
	case s.gathered:
		for _, l := range wrap(s.fb.Message(s.note), m.w-2) {
			col := t.dim
			if strings.HasPrefix(l, "#") {
				col = t.fg
			}
			body = append(body, m.row("", []seg{{" " + l, col, strings.HasPrefix(l, "#")}}, nil))
		}
	}
	h := max(1, m.h-len(out)-3)
	s.scroll = max(0, min(s.scroll, len(body)-h))
	for i := range h {
		if s.scroll+i < len(body) {
			out = append(out, body[s.scroll+i])
		} else {
			out = append(out, "")
		}
	}
	out = append(out, m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil))
	switch {
	case s.noting:
		out = append(out, m.row("", []seg{{" note ", t.accent, true}, {s.note + "▏", t.fg, false}}, nil))
	case s.busy:
		out = append(out, m.row("", []seg{{" sending…", t.dim, false}}, nil))
	case s.sendErr != nil:
		out = append(out, m.row("", []seg{{" " + s.sendErr.Error(), t.red, false}}, nil))
	case s.note != "":
		out = append(out, m.row("", []seg{{" note ", t.faint, false}, {s.note, t.dim, false}}, nil))
	default:
		out = append(out, "")
	}
	if s.noting {
		out = append(out, m.keys([][2]string{{"enter", "done"}, {"ctrl+u", "clear"}}))
	} else {
		keys := [][2]string{{"n", "note"}, {"j k", "scroll"}, {"esc", "back"}}
		if m.canSend() {
			keys = append([][2]string{{"enter", "send"}}, keys...)
		}
		out = append(out, m.keys(keys))
	}
	return strings.Join(out, "\n")
}

// wrap breaks text into lines w cells wide, at spaces where it can.
func wrap(text string, w int) []string {
	var out []string
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		for runewidth.StringWidth(line) > w {
			cut := runewidth.Truncate(line, w, "")
			if i := strings.LastIndexByte(cut, ' '); i > w/3 {
				cut = cut[:i]
			}
			out = append(out, cut)
			line = strings.TrimLeft(line[len(cut):], " ")
		}
		out = append(out, line)
	}
	return out
}
