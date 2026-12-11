package prs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// worktreesDir holds the worktrees the inbox makes, one for each pull
// request, outside the clones, so they add nothing to a clone's status.
func worktreesDir() string { return filepath.Join(stateDir(), "worktrees") }

func git(dir string, args ...string) (string, error) {
	var out, errb bytes.Buffer
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// worktree is one entry of git worktree list.
type worktree struct {
	path, head, branch string
}

func worktrees(dir string) ([]worktree, error) {
	out, err := git(dir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []worktree
	for _, block := range strings.Split(strings.TrimSpace(out), "\n\n") {
		var w worktree
		for _, line := range strings.Split(block, "\n") {
			key, val, _ := strings.Cut(line, " ")
			switch key {
			case "worktree":
				w.path = val
			case "HEAD":
				w.head = val
			case "branch":
				w.branch = strings.TrimPrefix(val, "refs/heads/")
			}
		}
		if w.path != "" {
			list = append(list, w)
		}
	}
	return list, nil
}

// clonePane is a pane in a clone of the repository, one in the inbox's Rex
// session if there is one, so a new pane opens where the person looks.
func clonePane(repo string, panes []Pane, session string) *Pane {
	var found *Pane
	for i := range panes {
		p := &panes[i]
		if p.Remote(repo) == "" {
			continue
		}
		if p.SessionID == session {
			return p
		}
		if found == nil {
			found = p
		}
	}
	return found
}

// Worktree finds the worktree that has a pull request's branch, or makes one
// with gh pr checkout, which also sets up a fork's branch to push to. It
// returns the folder, and the pane in a clone that a new pane opens beside.
func Worktree(pr PR, panes []Pane, session string) (string, *Pane, error) {
	anchor := clonePane(pr.Repo, panes, session)
	if anchor == nil {
		return "", nil, fmt.Errorf("no pane has a clone of %s; open one there", pr.Repo)
	}
	list, err := worktrees(anchor.Cwd)
	if err != nil {
		return "", nil, err
	}
	for _, w := range list {
		if w.branch == pr.Branch || pr.Head != "" && w.head == pr.Head {
			return w.path, anchor, nil
		}
	}
	path := filepath.Join(worktreesDir(), strings.ToLower(strings.ReplaceAll(pr.Repo, "/", "-")), fmt.Sprintf("pr-%d", pr.Number))
	if _, err := os.Stat(path); err == nil {
		return "", nil, fmt.Errorf("%s is there already, but is not a worktree of this clone", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", nil, err
	}
	if _, err := git(anchor.Cwd, "worktree", "add", "--detach", path); err != nil {
		return "", nil, err
	}
	if _, err := ghIn(path, "pr", "checkout", fmt.Sprint(pr.Number), "-R", pr.Repo); err != nil {
		// The worktree is new and has nothing of the person's in it.
		git(anchor.Cwd, "worktree", "remove", "--force", path)
		return "", nil, errors.New("gh pr checkout: " + err.Error())
	}
	return path, anchor, nil
}
