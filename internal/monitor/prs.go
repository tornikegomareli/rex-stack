package monitor

import (
	"time"

	"github.com/tornikegomareli/rex-stack/internal/prs"
)

// prChange is a change to a pull request, with who works on it.
type prChange struct {
	prs.Change
	who string
}

// watchPRs reads the person's pull requests each minute and sends what
// changed. The first read only sets what later reads compare with.
func watchPRs(out chan<- []prChange) {
	var last prs.Inbox
	for {
		if in, err := prs.Fetch(); err == nil {
			if changes := prs.Changes(last, in); len(changes) > 0 {
				panes, _ := prs.Panes()
				list := make([]prChange, len(changes))
				for i, c := range changes {
					list[i] = prChange{c, prWho(c.PR, panes)}
				}
				out <- list
			}
			last = in
			prs.Save(in)
		}
		time.Sleep(time.Minute)
	}
}

// prWho names the agent that works on a pull request, as the monitor names
// agents, or else its repository.
func prWho(pr prs.PR, panes []prs.Pane) string {
	if o := prs.Owner(pr, panes); o != nil && o.Agent() != "" {
		return o.Agent() + " · " + o.Folder()
	}
	return pr.Repo
}

func (m *model) logPR(c prChange) {
	p := m.p
	mark, col := "◆", p.accent
	switch c.Kind {
	case "failed", "closed":
		mark, col = "✕", p.red
	case "changes":
		mark, col = "▲", p.red
	case "passed", "approved", "merged":
		mark, col = "✓", p.green
	case "comments", "asked":
		mark, col = "●", p.yellow
	}
	m.log(mark, col, c.who, "PR "+c.Text)
}
