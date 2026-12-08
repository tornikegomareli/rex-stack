package tree

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// mark is a file's git state. A bigger mark wins when a folder shows what it holds.
type mark int

const (
	clean mark = iota
	ignored
	untracked
	staged
	unstaged
	conflict
)

type entry struct {
	mark   mark
	change byte // A, M, D or R
}

// gitState is `git status` for the repository that holds the tree.
type gitState struct {
	Top    string
	Branch string
	files  map[string]entry
	dirs   map[string]entry // untracked or ignored folders: what is inside has their state
	inside map[string]mark  // folders: the biggest mark of what they hold
}

func loadGit(root string) *gitState {
	g := &gitState{files: map[string]entry{}, dirs: map[string]entry{}, inside: map[string]mark{}}
	top, err := git(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return g
	}
	g.Top = strings.TrimSpace(top)
	// --no-optional-locks keeps git from writing the index, which the watcher sees.
	out, err := git(g.Top, "--no-optional-locks", "status", "--porcelain=v1", "-z", "--branch", "--ignored", "--untracked-files=normal")
	if err != nil {
		return g
	}
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		p := parts[i]
		if strings.HasPrefix(p, "## ") {
			g.Branch = branchName(p[3:])
			continue
		}
		if len(p) < 4 {
			continue
		}
		x, y, rel := p[0], p[1], p[3:]
		if x == 'R' || x == 'C' {
			i++ // the old path follows
		}
		e := classify(x, y)
		path := filepath.Join(g.Top, rel)
		if strings.HasSuffix(rel, "/") {
			g.dirs[path] = e
		} else {
			g.files[path] = e
		}
		if e.mark < untracked {
			continue
		}
		for d := filepath.Dir(path); within(d, g.Top) && g.inside[d] < e.mark; d = filepath.Dir(d) {
			g.inside[d] = e.mark
		}
	}
	return g
}

func git(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return string(out), err
}

func branchName(s string) string {
	s = strings.TrimPrefix(s, "No commits yet on ")
	if i := strings.Index(s, "..."); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, ' '); i >= 0 {
		s = s[:i]
	}
	return s
}

func classify(x, y byte) entry {
	switch {
	case x == '?':
		return entry{mark: untracked}
	case x == '!':
		return entry{mark: ignored}
	case x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
		return entry{mark: conflict}
	}
	change := x
	if change == ' ' {
		change = y
	}
	if y != ' ' {
		return entry{mark: unstaged, change: change}
	}
	return entry{mark: staged, change: change}
}

// of returns a path's state. For a folder with no state of its own, inside is
// true and the mark is the biggest mark of what it holds.
func (g *gitState) of(path string, dir bool) (e entry, inside bool) {
	if g == nil || g.Top == "" || !within(path, g.Top) {
		return entry{}, false
	}
	if e, ok := g.files[path]; ok {
		return e, false
	}
	for d := path; within(d, g.Top); d = filepath.Dir(d) {
		if e, ok := g.dirs[d]; ok {
			return e, false
		}
		if d == g.Top {
			break
		}
	}
	if dir {
		if m := g.inside[path]; m != clean {
			return entry{mark: m}, true
		}
	}
	return entry{}, false
}

func (g *gitState) ignored(path string, dir bool) bool {
	e, inside := g.of(path, dir)
	return !inside && e.mark == ignored
}
