// Package prs shows the open pull requests of the person and their agents,
// with the Rex pane whose agent works on each branch. It opens a pull
// request's diff, and sends its review comments and failing checks to that
// agent. It reads GitHub with the gh command.
package prs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// PR is a pull request, as the inbox shows it.
type PR struct {
	Repo      string    `json:"repo"`      // owner/name
	HeadRepo  string    `json:"head_repo"` // where the branch is, which differs for a fork
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	State     string    `json:"state"` // OPEN, CLOSED or MERGED
	Draft     bool      `json:"draft"`
	Author    string    `json:"author"`
	Branch    string    `json:"branch"`
	Base      string    `json:"base"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	Adds      int       `json:"adds"`
	Dels      int       `json:"dels"`
	Files     int       `json:"files"`
	Review    string    `json:"review"` // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or empty
	Checks    Checks    `json:"checks"`
	Comments  int       `json:"comments"` // comments on the pull request itself
	Threads   int       `json:"threads"`  // review threads not resolved
	Asked     bool      `json:"asked"`    // the person's review is requested
	Assignees []string  `json:"assignees"`
	Conflict  bool      `json:"conflict"` // it conflicts with its base branch
	AutoMerge bool      `json:"auto_merge"`
	Head      string    `json:"head"` // its last commit
}

// Key names a pull request across repositories.
func (p PR) Key() string { return strings.ToLower(p.Repo) + "#" + fmt.Sprint(p.Number) }

// Checks counts the checks of a pull request's last commit.
type Checks struct {
	Total   int      `json:"total"`
	Passed  int      `json:"passed"`
	Running int      `json:"running"`
	Failed  []string `json:"failed"` // the names of the checks that failed
}

// State is "", "running", "failed" or "passed".
func (c Checks) State() string {
	switch {
	case c.Total == 0:
		return ""
	case len(c.Failed) > 0:
		return "failed"
	case c.Running > 0:
		return "running"
	}
	return "passed"
}

// Inbox is what GitHub said at one time.
type Inbox struct {
	Login  string    `json:"login"`
	Open   []PR      `json:"open"`   // the person's, and those that ask for their review
	Closed []PR      `json:"closed"` // the person's, closed in the last day
	At     time.Time `json:"at"`
}

// ErrNoGH means the gh command is missing.
var ErrNoGH = errors.New("install the GitHub CLI (gh), then run gh auth login")

// ghPath finds gh. Panes that Rex starts with no shell have a short PATH.
func ghPath() (string, error) {
	if p, err := exec.LookPath("gh"); err == nil {
		return p, nil
	}
	for _, p := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh"} {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	return "", ErrNoGH
}

// gh runs the gh command and returns its output.
func gh(args ...string) ([]byte, error) { return ghRun("", nil, args...) }

// ghIn runs gh in the folder dir.
func ghIn(dir string, args ...string) ([]byte, error) { return ghRun(dir, nil, args...) }

// ghInput runs gh with input on its stdin.
func ghInput(input []byte, args ...string) ([]byte, error) { return ghRun("", input, args...) }

func ghRun(dir string, input []byte, args ...string) ([]byte, error) {
	bin, err := ghPath()
	if err != nil {
		return nil, err
	}
	var out, errb bytes.Buffer
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, errors.New(firstLine(msg))
	}
	return out.Bytes(), nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// graphql runs a GitHub GraphQL query and decodes the data into out.
// Variables are strings or ints.
func graphql(query string, vars map[string]any, out any) error {
	args := []string{"api", "graphql", "-f", "query=" + query}
	for k, v := range vars {
		if _, ok := v.(int); ok {
			args = append(args, "-F", fmt.Sprintf("%s=%d", k, v))
		} else {
			args = append(args, "-f", fmt.Sprintf("%s=%s", k, v))
		}
	}
	b, err := gh(args...)
	if err != nil {
		return err
	}
	var res struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return err
	}
	if len(res.Errors) > 0 && len(res.Data) == 0 {
		return errors.New(res.Errors[0].Message)
	}
	return json.Unmarshal(res.Data, out)
}

const prFields = `
fragment pr on PullRequest {
  number title url state isDraft createdAt updatedAt
  repository { nameWithOwner }
  headRepository { nameWithOwner }
  headRefName baseRefName headRefOid mergeable autoMergeRequest { enabledAt }
  author { login }
  additions deletions changedFiles
  reviewDecision
  assignees(first: 10) { nodes { login } }
  comments { totalCount }
  reviewThreads(first: 100) { nodes { isResolved } }
  commits(last: 1) { nodes { commit { statusCheckRollup { contexts(first: 100) { nodes {
    __typename
    ... on CheckRun { name status conclusion }
    ... on StatusContext { context state }
  } } } } } }
}`

type prNode struct {
	Number     int
	Title      string
	URL        string
	State      string
	IsDraft    bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
	Repository struct{ NameWithOwner string }
	HeadRepo   *struct{ NameWithOwner string } `json:"headRepository"`
	HeadRef    string                          `json:"headRefName"`
	HeadOid    string                          `json:"headRefOid"`
	Mergeable  string
	AutoMerge  *struct{ EnabledAt time.Time } `json:"autoMergeRequest"`
	BaseRef    string                         `json:"baseRefName"`
	Author     *struct{ Login string }
	Additions  int
	Deletions  int
	Changed    int    `json:"changedFiles"`
	Review     string `json:"reviewDecision"`
	Assignees  struct {
		Nodes []struct{ Login string }
	}
	Comments struct{ TotalCount int }
	Threads  struct {
		Nodes []struct{ IsResolved bool }
	} `json:"reviewThreads"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				Rollup *struct {
					Contexts struct {
						Nodes []checkNode
					}
				} `json:"statusCheckRollup"`
			}
		}
	}
}

type checkNode struct {
	Type       string `json:"__typename"`
	Name       string // a check run's
	Status     string
	Conclusion string
	Context    string // a commit status's
	State      string
}

// verdict is "passed", "running" or "failed".
func (c checkNode) verdict() string {
	if c.Type == "StatusContext" {
		switch c.State {
		case "SUCCESS":
			return "passed"
		case "PENDING", "EXPECTED":
			return "running"
		}
		return "failed"
	}
	if c.Status != "COMPLETED" {
		return "running"
	}
	switch c.Conclusion {
	case "SUCCESS", "NEUTRAL", "SKIPPED":
		return "passed"
	}
	return "failed"
}

func (c checkNode) name() string {
	if c.Type == "StatusContext" {
		return c.Context
	}
	return c.Name
}

func (n prNode) pr() PR {
	p := PR{
		Repo: n.Repository.NameWithOwner, Number: n.Number, Title: n.Title, URL: n.URL, State: n.State,
		Draft: n.IsDraft, Branch: n.HeadRef, Base: n.BaseRef, Created: n.CreatedAt, Updated: n.UpdatedAt, Head: n.HeadOid,
		Conflict: n.Mergeable == "CONFLICTING", AutoMerge: n.AutoMerge != nil,
		Adds: n.Additions, Dels: n.Deletions, Files: n.Changed, Review: n.Review, Comments: n.Comments.TotalCount,
	}
	p.HeadRepo = p.Repo
	if n.HeadRepo != nil {
		p.HeadRepo = n.HeadRepo.NameWithOwner
	}
	if n.Author != nil {
		p.Author = n.Author.Login
	}
	for _, a := range n.Assignees.Nodes {
		p.Assignees = append(p.Assignees, a.Login)
	}
	for _, t := range n.Threads.Nodes {
		if !t.IsResolved {
			p.Threads++
		}
	}
	if len(n.Commits.Nodes) > 0 && n.Commits.Nodes[0].Commit.Rollup != nil {
		for _, c := range n.Commits.Nodes[0].Commit.Rollup.Contexts.Nodes {
			p.Checks.Total++
			switch c.verdict() {
			case "passed":
				p.Checks.Passed++
			case "running":
				p.Checks.Running++
			default:
				p.Checks.Failed = append(p.Checks.Failed, c.name())
			}
		}
	}
	return p
}

// search runs one GitHub search for pull requests. It also returns the
// person's login.
func search(q string, first int) ([]PR, string, error) {
	query := fmt.Sprintf(`query($q: String!) { viewer { login } search(query: $q, type: ISSUE, first: %d) { nodes { ...pr } } }`, first) + prFields
	var res struct {
		Viewer struct{ Login string }
		Search struct{ Nodes []prNode }
	}
	if err := graphql(query, map[string]any{"q": q}, &res); err != nil {
		return nil, "", err
	}
	var out []PR
	for _, n := range res.Search.Nodes {
		if n.Number != 0 { // a search can return issues, which have no fields here
			out = append(out, n.pr())
		}
	}
	return out, res.Viewer.Login, nil
}

// Fetch asks GitHub for the person's open pull requests, those that ask for
// their review, and theirs that closed in the last day. The searches run at
// once, because each one takes a few seconds.
func Fetch() (Inbox, error) {
	day := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	queries := []struct {
		q     string
		first int
	}{
		{"is:pr is:open author:@me archived:false sort:updated-desc", 100},
		{"is:pr is:open review-requested:@me archived:false sort:updated-desc", 50},
		{"is:pr is:closed author:@me updated:>=" + day + " sort:updated-desc", 30},
	}
	results := make([][]PR, len(queries))
	errs := make([]error, len(queries))
	var login string
	var wg sync.WaitGroup
	for i, q := range queries {
		wg.Go(func() {
			var who string
			results[i], who, errs[i] = search(q.q, q.first)
			if i == 0 {
				login = who
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return Inbox{}, err
		}
	}
	in := Inbox{Login: login, At: time.Now(), Closed: results[2]}
	seen := map[string]bool{}
	for i, list := range results[:2] {
		for _, p := range list {
			if seen[p.Key()] {
				continue
			}
			seen[p.Key()] = true
			p.Asked = i == 1
			in.Open = append(in.Open, p)
		}
	}
	return in, nil
}

// The last inbox is kept, so the pane shows it at once when it opens.
func cachePath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "rex-stack", "github", "prs.json")
}

// Cached returns the last inbox that was saved, or an empty one.
func Cached() Inbox {
	var in Inbox
	if b, err := os.ReadFile(cachePath()); err == nil {
		json.Unmarshal(b, &in)
	}
	return in
}

// Save keeps the inbox for the next start.
func Save(in Inbox) error { return save(cachePath(), in) }

func save(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d", path, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
