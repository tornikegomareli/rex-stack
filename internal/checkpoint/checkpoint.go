// Package checkpoint saves a repository's files after each turn of a coding
// agent, and shows or restores them later.
//
// A checkpoint is a git commit on the ref refs/rexstack/checkpoints/<id>, one
// ref for each worktree. Each checkpoint's parent is the one before it, so the
// commit's diff is what changed during that turn. Saving uses a copy of the
// index, so it never changes the index, HEAD or a branch.
package checkpoint

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
)

// Repo is the worktree that holds a folder.
type Repo struct {
	Top string // the worktree's top folder
	ref string
}

// Open finds the worktree of dir.
func Open(dir string) (*Repo, error) {
	out, err := git(dir, nil, "", "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errors.New("not in a git repository")
	}
	top := strings.TrimSpace(out)
	sum := sha1.Sum([]byte(top))
	return &Repo{Top: top, ref: "refs/rexstack/checkpoints/" + hex.EncodeToString(sum[:])[:12]}, nil
}

var identity = []string{
	"GIT_AUTHOR_NAME=rex-stack", "GIT_AUTHOR_EMAIL=rex-stack@localhost",
	"GIT_COMMITTER_NAME=rex-stack", "GIT_COMMITTER_EMAIL=rex-stack@localhost",
}

func git(dir string, env []string, stdin string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func (r *Repo) git(args ...string) (string, error) { return git(r.Top, nil, "", args...) }

func (r *Repo) rev(name string) string {
	out, err := r.git("rev-parse", "--verify", "-q", name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// snapshot writes the worktree's files, without ignored ones, as a tree.
func (r *Repo) snapshot() (string, error) {
	tmp, err := os.CreateTemp("", "rexstack-index-")
	if err != nil {
		return "", err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	// Starting from a copy of the real index lets git skip files it already knows.
	if idx, err := r.git("rev-parse", "--path-format=absolute", "--git-path", "index"); err == nil {
		if b, err := os.ReadFile(strings.TrimSpace(idx)); err == nil {
			os.WriteFile(tmp.Name(), b, 0o600)
		}
	}
	env := []string{"GIT_INDEX_FILE=" + tmp.Name()}
	if _, err := git(r.Top, env, "", "add", "-A"); err != nil {
		return "", err
	}
	out, err := git(r.Top, env, "", "write-tree")
	return strings.TrimSpace(out), err
}

// Save makes a checkpoint, unless nothing changed since the last one. It
// returns the new commit, or "" when it saved nothing.
func (r *Repo) Save(agent, pane, note string) (string, error) {
	tree, err := r.snapshot()
	if err != nil {
		return "", err
	}
	parent := r.rev(r.ref)
	if parent == "" {
		parent = r.rev("HEAD") // the first checkpoint compares with HEAD
	}
	if parent != "" && r.rev(parent+"^{tree}") == tree {
		return "", nil
	}
	msg := fmt.Sprintf("%s\n\nRex-Agent: %s\nRex-Pane: %s\n", oneLine(note), agent, pane)
	args := []string{"commit-tree", tree, "-F", "-"}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	out, err := git(r.Top, identity, msg, args...)
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(out)
	if _, err := r.git("update-ref", "-m", "rex-stack checkpoint", r.ref, commit); err != nil {
		return "", err
	}
	return commit, nil
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "turn ended"
	}
	if len([]rune(s)) > 100 {
		s = string([]rune(s)[:99]) + "…"
	}
	return s
}

// Entry is one checkpoint, as list shows it.
type Entry struct {
	Commit string `json:"commit"`
	Short  string `json:"short"`
	When   int64  `json:"when"`
	Ago    string `json:"ago"`
	Agent  string `json:"agent"`
	Pane   string `json:"pane"`
	Note   string `json:"note"`
	Files  int    `json:"files"`
	Adds   int    `json:"adds"`
	Dels   int    `json:"dels"`
	Names  string `json:"names"`
}

// List returns the checkpoints, newest first.
func (r *Repo) List(limit int) ([]Entry, error) {
	if r.rev(r.ref) == "" {
		return nil, nil
	}
	out, err := r.git("log", "--first-parent", "-n", strconv.Itoa(limit), "--numstat",
		"--format=%x1e%H%x1f%ct%x1f%ce%x1f%s%x1f%(trailers:key=Rex-Agent,valueonly,separator=)%x1f%(trailers:key=Rex-Pane,valueonly,separator=)%x1f", r.ref)
	if err != nil {
		return nil, err
	}
	var list []Entry
	for _, rec := range strings.Split(out, "\x1e")[1:] {
		f := strings.SplitN(rec, "\x1f", 7)
		if len(f) < 7 {
			continue
		}
		// The first checkpoint's parent is the HEAD it started from. The
		// checkpoints end there.
		if f[2] != "rex-stack@localhost" {
			break
		}
		f = append(f[:2], f[3:]...)
		when, _ := strconv.ParseInt(f[1], 10, 64)
		e := Entry{Commit: f[0], Short: f[0][:7], When: when, Ago: ago(time.Unix(when, 0)),
			Note: f[2], Agent: strings.TrimSpace(f[3]), Pane: strings.TrimSpace(f[4])}
		var names []string
		for _, line := range strings.Split(strings.TrimSpace(f[5]), "\n") {
			parts := strings.SplitN(line, "\t", 3)
			if len(parts) != 3 {
				continue
			}
			a, _ := strconv.Atoi(parts[0])
			d, _ := strconv.Atoi(parts[1])
			e.Adds, e.Dels, e.Files = e.Adds+a, e.Dels+d, e.Files+1
			names = append(names, filepath.Base(parts[2]))
		}
		if len(names) > 3 {
			names = append(names[:3], "…")
		}
		e.Names = strings.Join(names, ", ")
		list = append(list, e)
	}
	return list, nil
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return t.Format("Jan 2 15:04")
}

// Show opens the diff view of a checkpoint's turn, or, with now, of
// everything that changed since the checkpoint.
func (r *Repo) Show(commit string, now bool) error {
	base, target := commit+"^", commit
	if r.rev(base) == "" {
		base = "4b825dc642cb6eb9a060e54bf8d69288fbee4904" // git's empty tree
	}
	title := "checkpoint " + commit[:min(7, len(commit))]
	if now {
		tree, err := r.snapshot()
		if err != nil {
			return err
		}
		base, target = commit, tree
		title = "since " + title
	}
	subject, _ := r.git("log", "-1", "--format=%s · %cr", commit)
	return r.View(base, target, title, strings.TrimSpace(subject))
}

// View opens the diff view of what changed from base to target.
func (r *Repo) View(base, target, title, subtitle string) error {
	out, err := r.git("diff", "--name-status", "--no-renames", base, target)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "rexstack-view-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	man := diffview.Manifest{Mode: "view", Title: title, Subtitle: subtitle}
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		path := parts[1]
		spec := diffview.FileSpec{Path: path, Status: map[string]string{"A": "new file", "D": "deleted"}[parts[0][:1]]}
		if spec.Status == "" {
			spec.Status = "edit"
		}
		for side, rev := range map[string]string{"old": base, "new": target} {
			body, _ := r.git("show", rev+":"+path) // a missing side is empty
			name := fmt.Sprintf("%s-%d", side, i)
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				return err
			}
			if side == "old" {
				spec.Old = name
			} else {
				spec.New = name
			}
		}
		man.Files = append(man.Files, spec)
	}
	if len(man.Files) == 0 {
		fmt.Println("No changes.")
		return nil
	}
	body, _ := json.Marshal(man)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), body, 0o600); err != nil {
		return err
	}
	_, err = diffview.Run(dir)
	return err
}

// Restore puts the worktree's files back as they were at a checkpoint. It
// saves the current files as a checkpoint first, so a restore can be undone.
func (r *Repo) Restore(commit string) error {
	if _, err := r.Save("rex-stack", "", "before restoring "+commit[:min(7, len(commit))]); err != nil {
		return err
	}
	current, err := r.snapshot()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "rexstack-index-")
	if err != nil {
		return err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	env := []string{"GIT_INDEX_FILE=" + tmp.Name()}
	if _, err := git(r.Top, env, "", "read-tree", commit+"^{tree}"); err != nil {
		return err
	}
	// Write back only the files that differ, so the rest keep their times.
	changed, err := r.git("diff", "--name-only", "--no-renames", "--diff-filter=MDT", commit, current)
	if err != nil {
		return err
	}
	if strings.TrimSpace(changed) != "" {
		if _, err := git(r.Top, env, changed, "checkout-index", "-f", "--stdin"); err != nil {
			return err
		}
	}
	// Remove the files that the checkpoint did not have.
	added, err := r.git("diff", "--name-only", "--no-renames", "--diff-filter=A", commit, current)
	if err != nil {
		return err
	}
	for _, p := range strings.Split(strings.TrimSpace(added), "\n") {
		if p != "" {
			os.Remove(filepath.Join(r.Top, p))
		}
	}
	return nil
}
