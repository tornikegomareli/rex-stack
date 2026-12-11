package prs

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// Finding is a problem a review agent found.
type Finding struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Body     string `json:"body"`
	Old      bool   `json:"-"` // on a removed line, from a Hunk note
	Note     string `json:"-"` // the Hunk note it came from
}

// ReviewRun is a review an agent does of a pull request, in a pane.
type ReviewRun struct {
	Repo    string    `json:"repo"`
	Number  int       `json:"number"`
	Session string    `json:"session"`        // the Claude Code session
	Dir     string    `json:"dir"`            // the worktree it reads
	Base    string    `json:"base"`           // where the branch left its base
	Head    string    `json:"head"`           // the commit it reviews
	Block   string    `json:"block"`          // its pane
	Hunk    string    `json:"hunk,omitempty"` // the pane of the Hunk window it leaves its notes in
	Started time.Time `json:"started"`
	Posted  bool      `json:"posted"`
}

func reviewsPath() string { return filepath.Join(stateDir(), "reviews.json") }

// Reviews are the review runs, by pull request.
func Reviews() map[string]ReviewRun {
	runs := map[string]ReviewRun{}
	if b, err := os.ReadFile(reviewsPath()); err == nil {
		json.Unmarshal(b, &runs)
	}
	return runs
}

// SaveReview records a run, replacing the pull request's last one.
func SaveReview(r ReviewRun) error {
	runs := Reviews()
	runs[PR{Repo: r.Repo, Number: r.Number}.Key()] = r
	return save(reviewsPath(), runs)
}

func newUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// reviewTools are the tools the review agent may not use: it reads and
// reports, and the person decides what goes to GitHub.
var reviewTools = []string{"Edit", "Write", "NotebookEdit", "Bash(git push:*)", "Bash(git commit:*)", "Bash(gh:*)"}

func reviewPrompt(pr PR, base, head string) string {
	return fmt.Sprintf(`Review pull request #%d "%s" in %s: branch %s into %s. This folder is a git worktree of the branch.

See the change with: git diff %s..%s
Read the files around it as you need.

Look for bugs, security problems, missing error handling, and tests that are missing or wrong. Leave out style and naming nits.

Do not change files, commit, push, or post anything on GitHub. The person picks which findings to post.

End your last message with your findings as one JSON array in a json code block, and nothing after it:
[{"path": "src/app.go", "line": 42, "severity": "high", "body": "What is wrong, and how to fix it."}]
path is from the repository's root, line is in the new version of the file, and severity is high, medium or low. Write [] if you find nothing.`,
		pr.Number, pr.Title, pr.Repo, pr.Branch, pr.Base, base, head)
}

// hunkReviewPrompt asks for the findings as notes in the Hunk window that
// shows the change, beside the lines they are about.
func hunkReviewPrompt(pr PR, dir, base, head string) string {
	return fmt.Sprintf(`Review pull request #%d "%s" in %s: branch %s into %s. This folder is a git worktree of the branch, and a Hunk window beside you shows the change (git diff %s..%s).

Run hunk skill show once and follow it. Use hunk session commands with --repo %s to read the change, and leave each finding as an inline note on the line it is about, with hunk session comment apply --repo %s --stdin. Say in each note what is wrong and how to fix it.

Look for bugs, security problems, missing error handling, and tests that are missing or wrong. Leave out style and naming nits.

Do not change files, commit, push, or post anything on GitHub. The person reads your notes in Hunk and picks which to post. When you are done, say how many notes you left.`,
		pr.Number, pr.Title, pr.Repo, pr.Branch, pr.Base, base, head, dir, dir)
}

// StartReview opens a pane beside a clone of the repository, where Claude
// Code reviews the pull request in a worktree of its branch. With Hunk, a
// Hunk window shows the change, and Claude, below it, leaves its findings
// there as notes.
func StartReview(pr PR, panes []Pane, session string) (ReviewRun, error) {
	dir, anchor, err := Worktree(pr, panes, session)
	if err != nil {
		return ReviewRun{}, err
	}
	base, head, err := prRange(dir, anchor.Remote(pr.Repo), pr)
	if err != nil {
		return ReviewRun{}, err
	}
	r := ReviewRun{Repo: pr.Repo, Number: pr.Number, Session: newUUID(), Dir: dir, Base: base, Head: head, Started: time.Now()}
	prompt := reviewPrompt(pr, base[:12], head[:12])
	label := fmt.Sprintf("review #%d", pr.Number)
	if h := hunkPath(); h != "" {
		prompt = hunkReviewPrompt(pr, dir, base[:12], head[:12])
		r.Hunk, err = rex.SplitShell(anchor.SessionID, anchor.Block, fmt.Sprintf("hunk #%d", pr.Number), dir, []string{h, "diff", base + ".." + head}, false)
		if err != nil {
			return ReviewRun{}, err
		}
		waitForHunk(dir) // Claude looks for the window as it starts
	}
	cmd := append([]string{"claude", prompt, "--session-id", r.Session, "--disallowedTools"}, reviewTools...)
	if a := accountFor(*anchor, panes); a != "" {
		cmd = append([]string{"/usr/bin/env", accountVar + "=" + a}, cmd...)
	}
	if r.Hunk != "" {
		r.Block, err = rex.SplitShellBelow(anchor.SessionID, r.Hunk, label, dir, cmd, false)
	} else {
		r.Block, err = rex.SplitShell(anchor.SessionID, anchor.Block, label, dir, cmd, false)
	}
	if err != nil {
		return ReviewRun{}, err
	}
	return r, SaveReview(r)
}

// prRange is where a pull request's branch left its base, and its last
// commit on GitHub, fetched into the clone if missing.
func prRange(dir, remote string, pr PR) (base, head string, err error) {
	out, err := gh("pr", "view", fmt.Sprint(pr.Number), "-R", pr.Repo, "--json", "baseRefOid,headRefOid")
	if err != nil {
		return "", "", err
	}
	var oids struct {
		Base string `json:"baseRefOid"`
		Head string `json:"headRefOid"`
	}
	if err := json.Unmarshal(out, &oids); err != nil {
		return "", "", err
	}
	base, err = mergeBase(dir, remote, pr.Number, pr.Base, oids.Base, oids.Head)
	return base, oids.Head, err
}

// mergeBase is where a pull request's branch left its base. It fetches the
// commits from remote first if the clone lacks them; the objects land in
// the clone, and no ref changes.
func mergeBase(dir, remote string, number int, baseRef, base, head string) (string, error) {
	has := func(oid string) bool { _, err := git(dir, "cat-file", "-e", oid+"^{commit}"); return err == nil }
	if !has(base) || !has(head) {
		if remote == "" {
			remote = "origin"
		}
		if _, err := git(dir, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head", remote,
			fmt.Sprintf("refs/pull/%d/head", number), "refs/heads/"+baseRef); err != nil {
			return "", err
		}
	}
	mb, err := git(dir, "merge-base", base, head)
	if err != nil {
		return "", fmt.Errorf("the branch and %s share no commit", baseRef)
	}
	return strings.TrimSpace(mb), nil
}

var jsonBlock = regexp.MustCompile("(?s)```json\\s*\\n(.*?)\\n```")

// ReadFindings reads the findings of a review: the notes in its Hunk window,
// or else the JSON in the agent's last message. done is false until the
// agent's turn ends.
func ReadFindings(r ReviewRun) (findings []Finding, done bool, err error) {
	path := filepath.Join(claudeDir(), "projects", notWord.ReplaceAllString(r.Dir, "-"), r.Session+".jsonl")
	if r.Hunk != "" {
		for _, n := range hunkNotes("--repo", r.Dir) {
			findings = append(findings, Finding{Path: n.Path, Line: n.Line, Body: n.Body, Old: n.Old, Note: n.ID})
		}
		return findings, turnEnded(path), nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, false, nil // it has not started yet
	} else if err != nil {
		return nil, false, err
	}
	defer f.Close()
	var last string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte("```json")) {
			continue
		}
		var entry struct {
			Type    string
			Message struct {
				Content json.RawMessage
			}
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "assistant" {
			continue
		}
		var parts []struct{ Type, Text string }
		if json.Unmarshal(entry.Message.Content, &parts) != nil {
			continue
		}
		for _, p := range parts {
			if p.Type == "text" && strings.Contains(p.Text, "```json") {
				last = p.Text
			}
		}
	}
	if last == "" {
		return nil, false, sc.Err()
	}
	blocks := jsonBlock.FindAllStringSubmatch(last, -1)
	if blocks == nil {
		return nil, false, nil
	}
	if err := json.Unmarshal([]byte(blocks[len(blocks)-1][1]), &findings); err != nil {
		return nil, false, fmt.Errorf("the review's findings are not JSON: %w", err)
	}
	return findings, true, nil
}

// turnEnded says whether an agent's session file shows a finished turn.
func turnEnded(path string) bool {
	b, err := os.ReadFile(path)
	return err == nil && bytes.Contains(b, []byte(`"subtype":"turn_duration"`))
}

var hunk = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// commentable lists the lines GitHub takes comments on: the lines of the new
// files in the diff's hunks.
func commentable(diff string) map[string]map[int]bool {
	out := map[string]map[int]bool{}
	var path string
	line := 0
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "+++ "):
			path = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
			if out[path] == nil {
				out[path] = map[int]bool{}
			}
		case strings.HasPrefix(l, "--- "), strings.HasPrefix(l, "diff "), strings.HasPrefix(l, "index "):
		case strings.HasPrefix(l, "@@"):
			if m := hunk.FindStringSubmatch(l); m != nil {
				line, _ = strconv.Atoi(m[1])
			}
		case path == "":
		case strings.HasPrefix(l, "+"), strings.HasPrefix(l, " "):
			out[path][line] = true
			line++
		}
	}
	return out
}

// reviewBody is the review GitHub gets: each finding on a line of the diff
// as a comment there, and the rest in the review's text.
func reviewBody(head string, picked []Finding, lines map[string]map[int]bool) map[string]any {
	var comments []map[string]any
	var rest []string
	for _, f := range picked {
		if !f.Old && lines[f.Path][f.Line] {
			comments = append(comments, map[string]any{"path": f.Path, "line": f.Line, "side": "RIGHT", "body": f.Body})
		} else if f.Path != "" && f.Line > 0 {
			rest = append(rest, fmt.Sprintf("- `%s:%d`: %s", f.Path, f.Line, f.Body))
		} else {
			rest = append(rest, "- "+f.Body)
		}
	}
	body := map[string]any{"commit_id": head, "event": "COMMENT", "body": strings.Join(rest, "\n")}
	if comments != nil {
		body["comments"] = comments
	}
	return body
}

// PostReview posts the picked findings to GitHub as one review, as the
// person, and records that it went.
func PostReview(r ReviewRun, picked []Finding) error {
	diff, err := git(r.Dir, "diff", "--no-color", "--no-ext-diff", r.Base, r.Head)
	if err != nil {
		return err
	}
	body, err := json.Marshal(reviewBody(r.Head, picked, commentable(diff)))
	if err != nil {
		return err
	}
	if _, err := ghInput(body, "api", "-X", "POST", fmt.Sprintf("repos/%s/pulls/%d/reviews", r.Repo, r.Number), "--input", "-"); err != nil {
		return err
	}
	r.Posted = true
	return SaveReview(r)
}
