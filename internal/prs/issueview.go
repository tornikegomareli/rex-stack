package prs

import (
	"fmt"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// issueScreen shows an issue in the pane: its labels, description and
// comments.
type issueScreen struct {
	issue  Issue
	read   bool
	fb     IssueFeedback
	err    error
	scroll int
}

type issueReadMsg struct {
	key string
	fb  IssueFeedback
	err error
}

func (m *model) openIssue(is Issue) tea.Cmd {
	m.issue = &issueScreen{issue: is}
	return func() tea.Msg {
		fb, err := GatherIssue(is)
		return issueReadMsg{key: is.Key(), fb: fb, err: err}
	}
}

func (m *model) issueKey(msg tea.KeyMsg) tea.Cmd {
	v := m.issue
	switch msg.String() {
	case "ctrl+c":
		return tea.Quit
	case "esc", "q":
		m.issue = nil
	case "j", "down":
		v.scroll++
	case "k", "up":
		v.scroll = max(0, v.scroll-1)
	case "pgdown", "ctrl+d", " ":
		v.scroll += max(1, m.h/2)
	case "pgup", "ctrl+u":
		v.scroll = max(0, v.scroll-max(1, m.h/2))
	case "g", "home":
		v.scroll = 0
	case "G", "end":
		v.scroll = 1 << 30 // the view clamps it
	case "s":
		is := v.issue
		return m.startSend(item{issue: &is})
	case "o":
		url := v.issue.URL
		return func() tea.Msg { return doneMsg{err: exec.Command("open", url).Run()} }
	}
	return nil
}

// lineKind says how a line of an issue is drawn.
type lineKind int

const (
	textLine lineKind = iota
	titleLine
	headingLine
	codeLine
	quoteLine
	commentLine // who wrote a comment, and when
	noteLine    // a remark of the pane's own, such as "No description."
)

type issueLine struct {
	text string
	kind lineKind
}

// issueLines lays out an issue w cells wide: its title, its description and
// its comments. Markdown stays as written, with headings, code and quotes
// set apart.
func issueLines(fb IssueFeedback, w int) []issueLine {
	var out []issueLine
	for _, l := range wrap(fb.Issue.Title, w) {
		out = append(out, issueLine{l, titleLine})
	}
	out = append(out, issueLine{})
	if strings.TrimSpace(fb.Body) == "" {
		out = append(out, issueLine{"No description.", noteLine})
	} else {
		out = append(out, markdownLines(fb.Body, w)...)
	}
	if n := fb.Issue.Comments; n > len(fb.Comments) {
		out = append(out, issueLine{}, issueLine{fmt.Sprintf("%d earlier comments are on GitHub.", n-len(fb.Comments)), noteLine})
	}
	for _, c := range fb.Comments {
		head := "@" + c.Author
		if !c.At.IsZero() {
			head += " · " + age(c.At)
		}
		out = append(out, issueLine{}, issueLine{head, commentLine})
		out = append(out, markdownLines(c.Body, w)...)
	}
	return out
}

func markdownLines(text string, w int) []issueLine {
	var out []issueLine
	code := false
	for _, raw := range strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")), "\n") {
		trimmed := strings.TrimSpace(raw)
		kind := textLine
		switch {
		case strings.HasPrefix(trimmed, "```"):
			code = !code
			kind = codeLine
		case code:
			kind = codeLine
		case strings.HasPrefix(trimmed, "#"):
			kind = headingLine
		case strings.HasPrefix(trimmed, ">"):
			kind = quoteLine
		}
		for _, l := range wrap(raw, w) {
			out = append(out, issueLine{l, kind})
		}
	}
	return out
}

func (m *model) issueView() string {
	t, v := m.th, m.issue
	is := v.issue
	var out []string
	out = append(out, m.row("", []seg{{fmt.Sprintf(" Issue #%d", is.Number), t.fg, true}}, []seg{{short(is.Repo) + " ", t.faint, false}}))
	by := fmt.Sprintf(" opened by %s · %s", is.Author, age(is.Created))
	if is.Comments > 0 {
		by += " · " + plural(is.Comments, "comment", "comments")
	}
	out = append(out, m.row("", []seg{{by, t.dim, false}}, nil))
	var tags []seg
	if len(is.Labels) > 0 {
		tags = append(tags, seg{" " + strings.Join(is.Labels, " · "), t.yellow, false})
	}
	if len(is.Assignees) > 0 {
		tags = append(tags, seg{"  assigned to " + strings.Join(is.Assignees, ", "), t.accent, false})
	}
	out = append(out, m.row("", tags, nil))
	out = append(out, m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil))

	var body []string
	switch {
	case v.err != nil:
		body = []string{m.row("", []seg{{" " + v.err.Error(), t.red, false}}, nil)}
	case !v.read:
		body = []string{m.row("", []seg{{" Reading it…", t.dim, false}}, nil)}
	default:
		colors := map[lineKind]lipgloss.Color{textLine: t.fg, titleLine: t.fg, headingLine: t.fg, codeLine: t.orange, quoteLine: t.dim, commentLine: t.accent, noteLine: t.faint}
		for _, l := range issueLines(v.fb, m.w-2) {
			bold := l.kind == titleLine || l.kind == headingLine || l.kind == commentLine
			body = append(body, m.row("", []seg{{" " + l.text, colors[l.kind], bold}}, nil))
		}
	}
	h := max(1, m.h-len(out)-2)
	v.scroll = max(0, min(v.scroll, len(body)-h))
	for i := range h {
		if v.scroll+i < len(body) {
			out = append(out, body[v.scroll+i])
		} else {
			out = append(out, "")
		}
	}
	out = append(out, m.row("", []seg{{strings.Repeat("─", m.w), t.rule, false}}, nil))
	out = append(out, m.keys([][2]string{{"s", "send to an agent"}, {"o", "open on GitHub"}, {"j k", "scroll"}, {"esc", "back"}}))
	return strings.Join(out, "\n")
}
