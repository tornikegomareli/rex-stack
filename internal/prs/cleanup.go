package prs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// Merged is a pull request that merged, whose branch may be left behind.
type Merged struct {
	Number int       `json:"number"`
	Title  string    `json:"title"`
	Branch string    `json:"branch"`
	Head   string    `json:"head"` // the last commit that merged
	At     time.Time `json:"at"`
}

// Leftover is what a merged pull request left in a clone: its branch, maybe
// a worktree of it, and panes there.
type Leftover struct {
	PR       Merged
	Clone    string // the clone's main folder
	Worktree string // a worktree of the branch, if any
	Panes    []Pane // panes in that worktree
	Why      string // why it can't go, if it can't
}

// What says what cleaning up removes.
func (l Leftover) What() string {
	parts := []string{"branch " + l.PR.Branch}
	if l.Worktree != "" {
		parts = append(parts, "worktree "+tildePath(l.Worktree))
	}
	for _, p := range l.Panes {
		name := "shell"
		if a := p.Agent(); a != "" {
			name = a
			if s := p.State(); s != "" {
				name += " (" + s + ")"
			}
		}
		parts = append(parts, "pane "+name)
	}
	return strings.Join(parts, " · ")
}

func tildePath(p string) string {
	home, _ := os.UserHomeDir()
	if within(p, home) && home != "" {
		rel, _ := filepath.Rel(home, p)
		return "~/" + rel
	}
	return p
}

// Leftovers finds, in the clones of the repository that panes have open,
// the branches of pull requests that merged.
func Leftovers(repo string, merged []Merged, panes []Pane) []Leftover {
	clones := map[string]bool{}
	for _, p := range panes {
		if p.Remote(repo) == "" {
			continue
		}
		// Worktrees of one clone share its common folder.
		if common, err := git(p.Cwd, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil {
			clones[filepath.Dir(strings.TrimSpace(common))] = true
		}
	}
	var out []Leftover
	for clone := range clones {
		refs, err := git(clone, "for-each-ref", "refs/heads", "--format=%(refname:short) %(objectname)")
		if err != nil {
			continue
		}
		tips := map[string]string{}
		for _, line := range strings.Split(strings.TrimSpace(refs), "\n") {
			if name, oid, ok := strings.Cut(line, " "); ok {
				tips[name] = oid
			}
		}
		list, _ := worktrees(clone)
		for _, pr := range merged {
			tip, ok := tips[pr.Branch]
			if !ok {
				continue
			}
			l := Leftover{PR: pr, Clone: clone}
			for i, w := range list {
				if w.branch != pr.Branch {
					continue
				}
				if i == 0 { // the clone's own folder
					l.Why = "it is checked out in " + tildePath(w.path) + "; switch that to another branch first"
				} else {
					l.Worktree = w.path
				}
			}
			if l.Worktree != "" {
				for _, p := range panes {
					if within(p.Cwd, l.Worktree) {
						l.Panes = append(l.Panes, p)
					}
				}
			}
			switch {
			case l.Why != "":
			case tip != pr.Head:
				l.Why = "the branch has commits that did not merge"
			case slices.ContainsFunc(l.Panes, func(p Pane) bool { return p.Agent() != "" && p.State() == "working" }):
				l.Why = "an agent still works there"
			}
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b Leftover) int { return b.PR.At.Compare(a.PR.At) })
	return out
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// Clean closes the panes, removes the worktree and deletes the branch.
// git refuses to remove a worktree with changes, and then the branch stays.
func (l Leftover) Clean() error {
	if l.Why != "" {
		return errors.New(l.Why)
	}
	for _, p := range l.Panes {
		rex.Close(p.SessionID, p.Block)
	}
	if l.Worktree != "" {
		if _, err := git(l.Clone, "worktree", "remove", l.Worktree); err != nil {
			return err
		}
	}
	// -D, since a squash merge leaves the branch's commits out of the base.
	// The tip matched the commit that merged, so nothing is lost.
	_, err := git(l.Clone, "branch", "-D", l.PR.Branch)
	return err
}

// CleanAll cleans each leftover, and says what happened.
func CleanAll(list []Leftover) (string, error) {
	var done []string
	var errs []error
	for _, l := range list {
		if err := l.Clean(); err != nil {
			errs = append(errs, fmt.Errorf("#%d: %w", l.PR.Number, err))
			continue
		}
		done = append(done, fmt.Sprintf("#%d", l.PR.Number))
	}
	text := ""
	if len(done) > 0 {
		text = "cleaned up " + strings.Join(done, ", ")
	}
	return text, errors.Join(errs...)
}
