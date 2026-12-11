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

	"github.com/tornikegomareli/rex-stack/internal/resume"
	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// Target is where feedback goes: the pane whose agent works on the branch,
// or a shell on the branch, where Claude Code starts.
type Target struct {
	Pane    Pane
	Session string // the Claude Code session to resume in a shell, if any
	Account string // the account of a Claude Code that starts
}

// Name is who gets the feedback, as "claude · drooop".
func (t Target) Name() string {
	if a := t.Pane.Agent(); a != "" {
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
	return t.Pane.Agent() != "" && (s == "blocked" || s == "waiting")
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

// accountFor is the account to start Claude Code with in a pane: the one
// that last ran in the pane, or else in another pane of its Rex session.
func accountFor(p Pane, panes []Pane) string {
	if a := resume.Account(p.Block); a != "" {
		return a
	}
	for _, q := range panes {
		if q.SessionID == p.SessionID {
			if a := resume.Account(q.Block); a != "" {
				return a
			}
		}
	}
	return ""
}

// Send gives the message to the agent. An agent that works now gets it when
// its turn ends. In a shell, Claude Code starts with it.
func (t Target) Send(msg string, pr PR) error {
	p := t.Pane
	if t.Waiting() {
		return fmt.Errorf("%s waits for an answer; answer it, then send again", p.Agent())
	}
	if p.Agent() != "" {
		return rex.Input(p.SessionID, p.Block, rex.Part{Paste: msg}, rex.Part{Key: "enter"})
	}
	// A long prompt typed into a shell is hard to read back, so it goes in a
	// file that the command reads.
	file, err := saveMessage(msg, pr)
	if err != nil {
		return err
	}
	return rex.Input(p.SessionID, p.Block, rex.Part{Text: t.command(file)}, rex.Part{Key: "enter"})
}

// command is what the shell runs: Claude Code with the file as its prompt.
func (t Target) command(file string) string {
	cmd := "claude "
	if t.Account != "" {
		cmd = resume.AccountVar + "=" + quote(t.Account) + " " + cmd
	}
	if t.Session != "" {
		cmd += "--resume " + t.Session + " "
	}
	return cmd + `"$(cat ` + quote(file) + `)"`
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func saveMessage(msg string, pr PR) (string, error) {
	dir := filepath.Join(filepath.Dir(cachePath()), "feedback")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := strings.NewReplacer("/", "-").Replace(pr.Repo) + fmt.Sprintf("-%d.md", pr.Number)
	path := filepath.Join(dir, name)
	return path, os.WriteFile(path, []byte(msg), 0o600)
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
