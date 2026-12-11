package prs

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// Target is where feedback goes: a pane whose agent gets it, a shell where
// Claude Code starts with it, or a new pane beside a pane, where Claude Code
// starts in a worktree of its own.
type Target struct {
	Pane     Pane
	New      bool   // open a new pane beside Pane, in its folder
	Worktree string // the new pane's worktree
	Session  string // a Claude Code session to resume in a shell
	Account  string // the account of a Claude Code that starts
}

// Name is who gets the feedback, as "claude · drooop".
func (t Target) Name() string {
	if a := t.Pane.Agent(); a != "" && !t.New {
		return a + " · " + t.Pane.Folder()
	}
	return "Claude Code · " + t.Pane.Folder()
}

// Describe says where the feedback goes and what happens there.
func (t Target) Describe() string {
	where := t.Name()
	if t.Pane.Session != "" {
		where += " (" + t.Pane.Session + ")"
	}
	switch {
	case t.New:
		return where + ", new pane, worktree " + t.Worktree
	case t.Pane.Agent() != "" && t.Pane.State() != "":
		return where + ", " + t.Pane.State()
	case t.Pane.Agent() != "":
		return where
	case t.Session != "":
		return where + ", resumes in the shell"
	}
	return where + ", starts in the shell"
}

// Waiting says whether the agent waits for an answer, such as a permission.
// Text sent then would answer it.
func (t Target) Waiting() bool {
	s := t.Pane.State()
	return !t.New && t.Pane.Agent() != "" && (s == "blocked" || s == "waiting")
}

// FindTarget finds where to send a pull request's feedback, from the panes
// as they are now.
func FindTarget(pr PR) (Target, error) {
	panes, err := Panes()
	if err != nil {
		return Target{}, err
	}
	p := Owner(pr, panes)
	if p == nil {
		return Target{}, fmt.Errorf("no pane is on branch %s; open one there, or start an agent there", pr.Branch)
	}
	t := Target{Pane: *p}
	if p.Agent() == "" {
		t.Session = lastSession(claudeDir(), p.Cwd, pr.Branch)
		t.Account = accountFor(*p, panes)
	}
	return t, nil
}

// IssueTargets lists where an issue can go, best first: agents in a clone of
// its repository that wait for work, a new pane beside one of those panes,
// then agents that work now. Agents that wait for an answer are left out.
func IssueTargets(is Issue) ([]Target, error) {
	panes, err := Panes()
	if err != nil {
		return nil, err
	}
	return issueTargets(is, panes)
}

func issueTargets(is Issue, panes []Pane) ([]Target, error) {
	var free, busy []Target
	var anchor *Pane
	for i := range panes {
		p := &panes[i]
		if !slices.Contains(p.Repos, strings.ToLower(is.Repo)) {
			continue
		}
		if anchor == nil || p.Agent() != "" && anchor.Agent() == "" {
			anchor = p // a new pane opens beside an agent if it can
		}
		t := Target{Pane: *p}
		switch {
		case p.Agent() == "" || t.Waiting():
		case p.State() == "working":
			busy = append(busy, t)
		default:
			free = append(free, t)
		}
	}
	if anchor == nil {
		return nil, fmt.Errorf("no pane has a clone of %s; open one there", is.Repo)
	}
	newest := func(a, b Target) int { return cmp.Compare(b.Pane.newest().UpdatedAt, a.Pane.newest().UpdatedAt) }
	slices.SortStableFunc(free, newest)
	slices.SortStableFunc(busy, newest)
	fresh := Target{Pane: *anchor, New: true, Worktree: fmt.Sprintf("issue-%d", is.Number), Account: accountFor(*anchor, panes)}
	return append(append(free, fresh), busy...), nil
}

// accountVar is the variable the claude-accounts plugin sets on Claude Code
// to pick the account it logs in to. Without it, Claude Code uses the
// default login.
const accountVar = "CLAUDE_SECURESTORAGE_CONFIG_DIR"

// accountFor is the account to start Claude Code with beside a pane: the one
// that a Claude Code in the pane runs with, or else one in another pane of
// its Rex session. Empty is the default login.
func accountFor(p Pane, panes []Pane) string {
	if a, ok := accountOf(p); ok {
		return a
	}
	for _, q := range panes {
		if q.SessionID == p.SessionID {
			if a, ok := accountOf(q); ok {
				return a
			}
		}
	}
	return ""
}

// accountOf reads the account of the Claude Code a pane runs. ok is false if
// the pane runs none.
func accountOf(p Pane) (string, bool) {
	if p.Pid == 0 || p.Agent() != "claude" {
		return "", false
	}
	_, env := procArgs(p.Pid)
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, accountVar+"="); ok {
			return v, true
		}
	}
	return "", true
}

// Refresh reads the target's pane again, since its agent may have changed
// state or ended since the target was found.
func (t Target) Refresh() (Target, error) {
	panes, err := Panes()
	if err != nil {
		return t, err
	}
	for _, p := range panes {
		if p.Block == t.Pane.Block {
			if !t.New && t.Pane.Agent() != "" && p.Agent() == "" {
				return t, fmt.Errorf("%s ended; send again", t.Name())
			}
			t.Pane = p
			return t, nil
		}
	}
	return t, errors.New("the pane closed")
}

// Send gives the message to the target. An agent that works now gets it
// when its turn ends. name is the file the message is kept in when it is too
// long to type.
func (t Target) Send(msg, name string) error {
	p := t.Pane
	switch {
	case t.Waiting():
		return fmt.Errorf("%s waits for an answer; answer it, then send again", p.Agent())
	case t.New:
		_, err := rex.SplitShell(p.SessionID, p.Block, "claude", p.Cwd, t.argv(msg), false)
		return err
	case p.Agent() != "":
		return rex.Input(p.SessionID, p.Block, rex.Part{Paste: msg}, rex.Part{Key: "enter"})
	}
	// A long prompt typed into a shell is hard to read back, so it goes in a
	// file that the command reads.
	file, err := saveMessage(msg, name)
	if err != nil {
		return err
	}
	return rex.Input(p.SessionID, p.Block, rex.Part{Text: t.command(file)}, rex.Part{Key: "enter"})
}

// argv is the command of a new pane: Claude Code in a worktree, logged in to
// the account, with the message as its prompt.
func (t Target) argv(msg string) []string {
	cmd := []string{"claude", "--worktree=" + t.Worktree, msg}
	if t.Account != "" {
		cmd = append([]string{"/usr/bin/env", accountVar + "=" + t.Account}, cmd...)
	}
	return cmd
}

// command is what the shell runs: Claude Code with the file as its prompt.
func (t Target) command(file string) string {
	cmd := "claude "
	if t.Account != "" {
		cmd = accountVar + "=" + quote(t.Account) + " " + cmd
	}
	if t.Session != "" {
		cmd += "--resume " + t.Session + " "
	}
	return cmd + `"$(cat ` + quote(file) + `)"`
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func saveMessage(msg, name string) (string, error) {
	dir := filepath.Join(filepath.Dir(cachePath()), "feedback")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name+".md")
	return path, os.WriteFile(path, []byte(msg), 0o600)
}

// FileName names the file a message about a pull request or an issue is kept
// in, as owner-name-12.
func FileName(repo string, number int) string {
	return strings.ReplaceAll(repo, "/", "-") + fmt.Sprintf("-%d", number)
}

// claudeDir is where Claude Code keeps its sessions.
func claudeDir() string {
	if d := os.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude")
}

var notWord = regexp.MustCompile(`[^A-Za-z0-9]`)

// lastSession finds the newest Claude Code session that ran in dir and was
// on branch when it ended. Claude Code keeps each session as
// projects/<dir with each other character as ->/<id>.jsonl, and writes the
// branch into its lines.
func lastSession(config, dir, branch string) string {
	folder := filepath.Join(config, "projects", notWord.ReplaceAllString(dir, "-"))
	files, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	type file struct {
		path string
		mod  int64
	}
	var list []file
	for _, f := range files {
		if info, err := os.Stat(f); err == nil {
			list = append(list, file{f, info.ModTime().UnixNano()})
		}
	}
	slices.SortFunc(list, func(a, b file) int { return cmp.Compare(b.mod, a.mod) })
	want := []byte(`"gitBranch":"` + branch + `"`)
	for _, f := range list[:min(len(list), 30)] {
		tail, err := readTail(f.path, 256<<10)
		if err != nil {
			continue
		}
		i := bytes.LastIndex(tail, []byte(`"gitBranch":"`))
		if i >= 0 && bytes.HasPrefix(tail[i:], want) {
			return strings.TrimSuffix(filepath.Base(f.path), ".jsonl")
		}
	}
	return ""
}

func readTail(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	off := max(0, info.Size()-n)
	b := make([]byte, info.Size()-off)
	if _, err := f.ReadAt(b, off); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b, nil
}
