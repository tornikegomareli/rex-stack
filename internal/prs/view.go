package prs

import (
	"fmt"
	"slices"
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

// The tabs are this far apart, and the filters have this between them.
const (
	tabGap    = 3
	filterSep = " · "
)

func (m *model) tabLabels() []string {
	var out []string
	for _, t := range m.tabs() {
		label := tabNames[t]
		switch {
		case t == prTab && !m.view.At.IsZero():
			label += fmt.Sprintf(" %d", m.view.PRTotal)
		case t == issueTab && !m.view.At.IsZero():
			label += fmt.Sprintf(" %d", m.view.IssueTotal)
		}
		out = append(out, label)
	}
	return out
}

func (m *model) filterLabels() []string {
	var out []string
	for i, f := range filters[m.tab] {
		out = append(out, fmt.Sprintf("%s %d", f, m.counts[i]))
	}
	return out
}

func (m *model) View() string {
	if m.w == 0 || m.h == 0 {
		return ""
	}
	if m.ask != nil {
		return m.askView()
	}
	if m.review != nil {
		return m.reviewView()
	}
	if m.cleanup != nil {
		return m.cleanupView()
	}
	if m.help {
		return m.helpView()
	}
	if m.send != nil {
		return m.sendView()
	}
	if m.issue != nil {
		return m.issueView()
	}
	t := m.th
	out := make([]string, 0, m.h)

	loading, at, errText := m.loading, m.view.At, m.err
	title := m.view.Repo
	if title == "" {
		title = m.repo
	}
	if m.tab == allTab {
		loading, at, errText, title = m.allLoading, m.inbox.At, m.allErr, "Your pull requests"
	}
	var status []seg
	switch {
	case loading:
		status = []seg{{"reading GitHub…", t.faint, false}}
	case !at.IsZero():
		status = []seg{{"updated " + ago(at), t.faint, false}}
	}
	out = append(out, m.row("", []seg{{" " + title, t.fg, true}}, append(status, seg{s: " "})))

	tabs := []seg{{s: " "}}
	for i, label := range m.tabLabels() {
		if m.tabs()[i] == m.tab {
			tabs = append(tabs, seg{label, t.accent, true})
		} else {
			tabs = append(tabs, seg{label, t.faint, false})
		}
		tabs = append(tabs, seg{s: strings.Repeat(" ", tabGap)})
	}
	out = append(out, m.row("", tabs, nil))

	switch {
	case m.typing:
		out = append(out, m.row("", []seg{{" / ", t.accent, true}, {m.search + "▏", t.fg, false}}, nil))
	case m.search != "":
		out = append(out, m.row("", []seg{{" / ", t.faint, false}, {m.search, t.dim, false}, {"   esc clears", t.faint, false}}, nil))
	default:
		chips := []seg{{s: " "}}
		for i, label := range m.filterLabels() {
			if i > 0 {
				chips = append(chips, seg{filterSep, t.faint, false})
			}
			if i == m.filter[m.tab] {
				chips = append(chips, seg{label, t.fg, true})
			} else {
				chips = append(chips, seg{label, t.faint, false})
			}
		}
		var hint []seg
		if n := m.cleanable(); n > 0 && m.tab == prTab {
			hint = []seg{{"x", t.yellow, true}, {fmt.Sprintf(" cleans up %d merged ", n), t.yellow, false}}
		}
		out = append(out, m.row("", chips, hint))
	}

	body := m.listLines()
	for i := range m.h - head - 2 {
		if 2*m.top+i < len(body) {
			out = append(out, body[2*m.top+i])
		} else {
			out = append(out, "")
		}
	}

	switch {
	case errText != "":
		out = append(out, m.row("", []seg{{" " + errText, t.red, false}}, nil))
	case m.said != "" && time.Since(m.saidAt) < sayFor:
		out = append(out, m.row("", []seg{{" " + m.said, m.sayCol, false}}, nil))
	default:
		out = append(out, "")
	}
	if m.tab == issueTab {
		out = append(out, m.keys([][2]string{{"enter", "open"}, {"s", "send"}, {"f", "filter"}, {"/", "search"}, {"tab", "next"}, {"?", "keys"}}))
	} else {
		out = append(out, m.keys([][2]string{{"enter", "diff"}, {"s", "send"}, {"c", "checkout"}, {"R", "review"}, {"m", "merge"}, {"f", "filter"}, {"?", "keys"}}))
	}
	return strings.Join(out, "\n")
}

func (m *model) keys(pairs [][2]string) string {
	segs := []seg{{s: " "}}
	for _, p := range pairs {
		segs = append(segs, seg{p[0], m.th.dim, true}, seg{" " + p[1] + "  ", m.th.faint, false})
	}
	return m.row("", segs, nil)
}

// opened is when an entry was opened. A read saved before it was kept has
// only the update.
func opened(created, updated time.Time) time.Time {
	if created.IsZero() {
		return updated
	}
	return created
}

func ago(t time.Time) string {
	if time.Since(t) < time.Minute {
		return "just now"
	}
	return age(t) + " ago"
}

// listLines draws the list: two lines for each item.
func (m *model) listLines() []string {
	t := m.th
	if len(m.items) == 0 {
		read, failed := !m.view.At.IsZero(), m.err != ""
		if m.tab == allTab {
			read, failed = !m.inbox.At.IsZero(), m.allErr != ""
		}
		msg := ""
		switch {
		case !read && !failed:
			msg = "Reading GitHub…"
		case !read:
		case m.search != "" || m.filter[m.tab] > 0 && m.tab != allTab:
			msg = "Nothing matches."
		case m.tab == issueTab:
			msg = "No open issues."
		default:
			msg = "No open pull requests."
		}
		return []string{m.row("", []seg{{"  " + msg, t.dim, false}}, nil)}
	}
	var out []string
	for i, it := range m.items {
		var a, b string
		if it.pr != nil {
			a, b = m.prLines(it, i == m.cur)
		} else {
			a, b = m.issueLines(*it.issue, i == m.cur)
		}
		out = append(out, a, b)
	}
	// A repository can have more than were read.
	shown, total := len(m.view.PRs), m.view.PRTotal
	if m.tab == issueTab {
		shown, total = len(m.view.Issues), m.view.IssueTotal
	}
	if m.tab != allTab && total > shown {
		out = append(out, "", m.row("", []seg{{fmt.Sprintf("  The %d newest of %d show here.", shown, total), t.faint, false}}, nil))
	}
	return out
}

// prLines draws a pull request: its checks, number, title and when it was
// opened, then who opened it, or its repository across repositories, the
// pane that works on it, and its review.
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
	first := m.row(bg, []seg{bar, {s: " "}, glyph, {fmt.Sprintf(" #%d ", p.Number), t.dim, false}, title}, []seg{{age(opened(p.Created, p.Updated)) + " ", t.faint, false}})

	dot := seg{" · ", t.faint, false}
	// In a repository's tab, who opened it; across repositories, where it is.
	line := []seg{{s: "      "}, {"by " + p.Author, t.dim, false}}
	if m.tab == allTab {
		line = []seg{{s: "      "}, {short(p.Repo), t.dim, false}}
		if p.Asked {
			line = append(line, dot, seg{"by " + p.Author, t.dim, false})
		}
	}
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
	}
	// An agent's review comes early, so a long line does not cut it off.
	if rs := m.reviews[p.Key()]; rs != nil {
		switch {
		case rs.run.Posted:
			line = append(line, dot, seg{"review posted", t.faint, false})
		case rs.err != nil:
			line = append(line, dot, seg{"review failed", t.red, false})
		case rs.done:
			line = append(line, dot, seg{plural(len(rs.findings), "finding", "findings"), t.violet, true})
		default:
			line = append(line, dot, seg{"reviewing", t.accent, false})
		}
	}
	if p.Asked && m.tab != allTab {
		line = append(line, dot, seg{"review requested", t.yellow, false})
	}
	if p.Conflict {
		line = append(line, dot, seg{"conflicts", t.red, false})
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
	if p.AutoMerge {
		line = append(line, dot, seg{"auto-merge", t.accent, false})
	}
	if p.Draft {
		line = append(line, dot, seg{"draft", t.faint, false})
	}
	return first, m.row(bg, line, nil)
}

// issueLines draws an issue: whether it is yours, its number, title and age,
// then who opened it, its labels, who it is assigned to, and its comments.
func (m *model) issueLines(is Issue, sel bool) (string, string) {
	t := m.th
	var bg lipgloss.Color
	bar := seg{s: " "}
	if sel {
		bg, bar = t.sel, seg{"▌", t.accent, false}
	}
	mine := m.login() != "" && slices.Contains(is.Assignees, m.login())
	glyph := seg{"○", t.faint, false}
	if mine {
		glyph = seg{"●", t.accent, false}
	}
	first := m.row(bg, []seg{bar, {s: " "}, glyph, {fmt.Sprintf(" #%d ", is.Number), t.dim, false}, {is.Title, t.fg, sel}}, []seg{{age(opened(is.Created, is.Updated)) + " ", t.faint, false}})

	dot := seg{" · ", t.faint, false}
	line := []seg{{s: "      "}, {"by " + is.Author, t.dim, false}}
	if len(is.Labels) > 0 {
		line = append(line, dot, seg{strings.Join(is.Labels, ", "), t.violet, false})
	}
	switch {
	case mine:
		line = append(line, dot, seg{"assigned to you", t.accent, false})
	case len(is.Assignees) > 0:
		line = append(line, dot, seg{"assigned to " + strings.Join(is.Assignees, ", "), t.dim, false})
	}
	if is.Comments > 0 {
		line = append(line, dot, seg{plural(is.Comments, "comment", "comments"), t.faint, false})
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

// reviewView shows a review's findings, to pick the ones to post.
func (m *model) reviewView() string {
	t, r := m.th, m.review
	rs := m.reviews[r.key]
	picked := 0
	for _, ok := range r.picked {
		if ok {
			picked++
		}
	}
	out := []string{
		m.row("", []seg{{fmt.Sprintf(" Review of #%d", rs.run.Number), t.fg, true}}, []seg{{short(rs.run.Repo) + " ", t.faint, false}}),
		m.row("", []seg{{fmt.Sprintf(" %s, %d picked", plural(len(rs.findings), "finding", "findings"), picked), t.dim, false}}, nil),
		m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil),
	}
	var body []string
	at := 0 // the line where the cursor's finding starts
	for i, f := range rs.findings {
		if i == r.cur {
			at = len(body)
		}
		var bg lipgloss.Color
		if i == r.cur {
			bg = t.sel
		}
		box := seg{"[ ] ", t.faint, false}
		if r.picked[i] {
			box = seg{"[x] ", t.accent, true}
		}
		sev := seg{fmt.Sprintf("%-7s", f.Severity), t.dim, false}
		if f.Severity == "" {
			sev.s = "" // a note from Hunk has none
		}
		switch f.Severity {
		case "high":
			sev.c = t.red
		case "medium":
			sev.c = t.yellow
		}
		where := f.Path
		if f.Line > 0 {
			where += fmt.Sprintf(":%d", f.Line)
		}
		body = append(body, m.row(bg, []seg{{s: " "}, box, sev, {where, t.fg, false}}, nil))
		for _, l := range wrap(f.Body, m.w-6) {
			body = append(body, m.row(bg, []seg{{"     " + l, t.dim, false}}, nil))
		}
		body = append(body, "")
	}
	if len(rs.findings) == 0 {
		body = []string{m.row("", []seg{{" The agent found nothing to fix.", t.dim, false}}, nil)}
	}
	h := max(1, m.h-len(out)-2)
	top := max(0, min(at-h/3, len(body)-h))
	for i := range h {
		if top+i < len(body) {
			out = append(out, body[top+i])
		} else {
			out = append(out, "")
		}
	}
	out = append(out, m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil))
	keys := [][2]string{{"space", "pick"}, {"a", "all"}}
	if rs.run.Hunk != "" {
		keys = append(keys, [2]string{"enter", "show in Hunk"})
	}
	if picked > 0 {
		keys = append(keys, [2]string{"p", "post"})
	}
	keys = append(keys, [][2]string{{"n", "new review"}, {"esc", "back"}}...)
	out = append(out, m.keys(keys))
	return strings.Join(out, "\n")
}

// cleanupView lists what merged pull requests left, and what goes.
func (m *model) cleanupView() string {
	t, c := m.th, m.cleanup
	n := 0
	for _, ok := range c.picked {
		if ok {
			n++
		}
	}
	out := []string{
		m.row("", []seg{{" Clean up merged pull requests", t.fg, true}}, []seg{{short(m.view.Repo) + " ", t.faint, false}}),
		m.row("", []seg{{" Closes their panes, removes their worktrees, deletes their branches.", t.dim, false}}, nil),
		m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil),
	}
	for i, l := range m.leftovers {
		var bg lipgloss.Color
		if i == c.cur {
			bg = t.sel
		}
		box := seg{"[ ] ", t.faint, false}
		if c.picked[i] {
			box = seg{"[x] ", t.accent, true}
		}
		if l.Why != "" {
			box = seg{" –  ", t.faint, false}
		}
		out = append(out, m.row(bg, []seg{{s: " "}, box, {fmt.Sprintf("#%d ", l.PR.Number), t.dim, false}, {l.PR.Title, t.fg, false}}, nil))
		for _, line := range wrap(l.What(), m.w-6) {
			out = append(out, m.row(bg, []seg{{"     " + line, t.dim, false}}, nil))
		}
		if l.Why != "" {
			for _, line := range wrap("stays: "+l.Why, m.w-6) {
				out = append(out, m.row(bg, []seg{{"     " + line, t.yellow, false}}, nil))
			}
		}
	}
	for len(out) < m.h-2 {
		out = append(out, "")
	}
	out = out[:max(0, m.h-2)]
	out = append(out, m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil))
	switch {
	case c.busy:
		out = append(out, m.row("", []seg{{" cleaning up…", t.dim, false}}, nil))
	case n > 0:
		out = append(out, m.keys([][2]string{{"enter", fmt.Sprintf("clean up %d", n)}, {"space", "pick"}, {"esc", "back"}}))
	default:
		out = append(out, m.keys([][2]string{{"space", "pick"}, {"esc", "back"}}))
	}
	return strings.Join(out, "\n")
}

// helpView lists every key.
func (m *model) helpView() string {
	t := m.th
	out := []string{m.row("", []seg{{" Keys", t.fg, true}}, nil), m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil)}
	for _, k := range helpKeys {
		out = append(out, m.row("", []seg{{fmt.Sprintf(" %-9s", k[0]), t.accent, true}, {k[1], t.dim, false}}, nil))
	}
	for len(out) < m.h-1 {
		out = append(out, "")
	}
	out = append(out[:max(0, m.h-1)], m.keys([][2]string{{"any key", "back"}}))
	return strings.Join(out, "\n")
}

// askView shows a question that waits for y.
func (m *model) askView() string {
	t, a := m.th, m.ask
	out := []string{
		m.row("", []seg{{" " + a.title, t.fg, true}}, nil),
		m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil),
		"",
	}
	col := t.fg
	if !a.ready {
		col = t.dim
	}
	text := a.text
	if a.err != nil {
		text, col = a.err.Error(), t.red
	}
	for _, l := range wrap(text, m.w-2) {
		out = append(out, m.row("", []seg{{" " + l, col, false}}, nil))
	}
	if a.warn != "" && a.err == nil {
		out = append(out, "")
		for _, l := range wrap(a.warn, m.w-2) {
			out = append(out, m.row("", []seg{{" " + l, t.yellow, false}}, nil))
		}
	}
	for len(out) < m.h-1 {
		out = append(out, "")
	}
	switch {
	case a.busy:
		out = append(out, m.row("", []seg{{" working…", t.dim, false}}, nil))
	case a.ready && a.err == nil:
		out = append(out, m.keys([][2]string{{"y", "yes"}, {"esc", "cancel"}}))
	default:
		out = append(out, m.keys([][2]string{{"esc", "back"}}))
	}
	return strings.Join(out[:m.h], "\n")
}

// sendView shows what goes to the agent, and where.
func (m *model) sendView() string {
	t, s := m.th, m.send
	var out []string
	out = append(out, m.row("", []seg{{" Send " + s.label, t.fg, true}, {" " + s.title, t.dim, false}}, []seg{{short(s.repo) + " ", t.faint, false}}))

	var to, which []seg
	tg := s.target()
	if len(s.targets) > 1 {
		which = []seg{{fmt.Sprintf("%d of %d ", s.ti+1, len(s.targets)), t.faint, false}}
	}
	switch {
	case !s.gathered:
		to = []seg{{" Reading it…", t.dim, false}}
	case s.tErr != nil:
		to = []seg{{" " + s.tErr.Error(), t.red, false}}
	case tg.Waiting():
		to = []seg{{" " + tg.Pane.Agent() + " waits for an answer in " + tg.Pane.Folder() + ". Answer it, then send.", t.yellow, false}}
	default:
		to = []seg{{" to ", t.faint, false}, {tg.Describe(), t.accent, false}}
	}
	out = append(out, m.row("", to, which))
	what := ""
	if s.gathered && s.err == nil {
		what = s.count
		if s.empty {
			what = "Nothing to fix. Press n to write a note."
		}
	}
	out = append(out, m.row("", []seg{{" " + what, t.dim, false}}, nil))
	out = append(out, m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil))

	var body []string
	switch {
	case s.err != nil:
		body = []string{m.row("", []seg{{" " + s.err.Error(), t.red, false}}, nil)}
	case s.gathered:
		for _, l := range wrap(s.compose(s.note), m.w-2) {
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
		var keys [][2]string
		if m.canSend() {
			keys = append(keys, [2]string{"enter", "send"})
		}
		if len(s.targets) > 1 {
			keys = append(keys, [2]string{"t", "other target"})
		}
		keys = append(keys, [][2]string{{"n", "note"}, {"j k", "scroll"}, {"esc", "back"}}...)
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
