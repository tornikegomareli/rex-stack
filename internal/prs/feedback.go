package prs

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Feedback is what a pull request asks its author to fix: failing checks,
// review threads not resolved, reviews that request changes, and comments
// since the last commit.
type Feedback struct {
	PR       PR
	Conflict bool // the branch conflicts with its base
	Failing  []Failure
	Threads  []Thread
	Reviews  []Comment
	Comments []Comment
	Notes    []HunkNote // what the person wrote in a Hunk window on the pull request
}

// Failure is a check that failed, with the end of its log when GitHub
// Actions ran it.
type Failure struct {
	Name, URL, Summary, Log string
}

// Thread is a review thread on a line of a file.
type Thread struct {
	Path     string
	Line     int
	Outdated bool
	Comments []Comment
}

// Comment is a comment or a review.
type Comment struct {
	Author, State, Body string
	At                  time.Time // when it was written, where it is known
}

const (
	logLines  = 60   // the lines of a failed job's log to send
	bodyBytes = 3000 // the longest comment to send
	maxFailed = 4    // the failed jobs whose logs are read
)

const feedbackQuery = `
query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      mergeable
      commits(last: 1) { nodes { commit { committedDate statusCheckRollup { contexts(first: 100) { nodes {
        __typename
        ... on CheckRun { name status conclusion detailsUrl title summary }
        ... on StatusContext { context state targetUrl description }
      } } } } } }
      reviewThreads(first: 100) { nodes { isResolved isOutdated path line originalLine
        comments(first: 50) { nodes { author { login } body } } } }
      reviews(last: 50) { nodes { author { login } state body submittedAt } }
      comments(last: 50) { nodes { author { login } body createdAt } }
    }
  }
}`

type author struct{ Login string }

func (a *author) name() string {
	if a == nil {
		return "ghost" // GitHub's name for a deleted account
	}
	return a.Login
}

// Gather reads the feedback on a pull request. login is the person's GitHub
// account: their own reviews and comments are left out, because their agents
// write as them too.
func Gather(pr PR, login string) (Feedback, error) {
	owner, name, _ := strings.Cut(pr.Repo, "/")
	var res struct {
		Repository struct {
			PullRequest struct {
				Mergeable string
				Commits   struct {
					Nodes []struct {
						Commit struct {
							CommittedDate time.Time
							Rollup        *struct {
								Contexts struct {
									Nodes []struct {
										checkNode
										DetailsURL  string `json:"detailsUrl"`
										Title       string
										Summary     string
										TargetURL   string `json:"targetUrl"`
										Description string
									}
								}
							} `json:"statusCheckRollup"`
						}
					}
				}
				ReviewThreads struct {
					Nodes []struct {
						IsResolved, IsOutdated bool
						Path                   string
						Line, OriginalLine     int
						Comments               struct {
							Nodes []struct {
								Author *author
								Body   string
							}
						}
					}
				}
				Reviews struct {
					Nodes []struct {
						Author      *author
						State, Body string
						SubmittedAt time.Time
					}
				}
				Comments struct {
					Nodes []struct {
						Author    *author
						Body      string
						CreatedAt time.Time
					}
				}
			}
		}
	}
	err := graphql(feedbackQuery, map[string]any{"owner": owner, "name": name, "number": pr.Number}, &res)
	if err != nil {
		return Feedback{}, err
	}
	p := res.Repository.PullRequest
	f := Feedback{PR: pr, Conflict: p.Mergeable == "CONFLICTING"}

	var since time.Time // the last commit; what came before it may be fixed
	if len(p.Commits.Nodes) > 0 {
		c := p.Commits.Nodes[0].Commit
		since = c.CommittedDate
		if c.Rollup != nil {
			for _, n := range c.Rollup.Contexts.Nodes {
				if n.verdict() != "failed" {
					continue
				}
				url, summary := n.DetailsURL, strings.TrimSpace(n.Title+"\n"+n.Summary)
				if n.Type == "StatusContext" {
					url, summary = n.TargetURL, n.Description
				}
				f.Failing = append(f.Failing, Failure{Name: n.name(), URL: url, Summary: clip(summary, 1000)})
			}
		}
	}
	readLogs(pr.Repo, f.Failing)
	f.Notes = userNotes(pr)

	for _, t := range p.ReviewThreads.Nodes {
		if t.IsResolved {
			continue
		}
		th := Thread{Path: t.Path, Line: t.Line, Outdated: t.IsOutdated}
		if th.Line == 0 {
			th.Line = t.OriginalLine
		}
		for _, c := range t.Comments.Nodes {
			th.Comments = append(th.Comments, Comment{Author: c.Author.name(), Body: clip(c.Body, bodyBytes)})
		}
		f.Threads = append(f.Threads, th)
	}

	// A request for changes stands until its reviewer approves or it is
	// dismissed. A review that only comments counts if it came after the
	// last commit.
	decided := map[string]int{}
	for i, r := range p.Reviews.Nodes {
		if r.State == "APPROVED" || r.State == "CHANGES_REQUESTED" || r.State == "DISMISSED" {
			decided[r.Author.name()] = i
		}
	}
	for i, r := range p.Reviews.Nodes {
		who := r.Author.name()
		if who == login {
			continue
		}
		stands := r.State == "CHANGES_REQUESTED" && decided[who] == i
		recent := r.State == "COMMENTED" && strings.TrimSpace(r.Body) != "" && r.SubmittedAt.After(since)
		if stands || recent {
			f.Reviews = append(f.Reviews, Comment{Author: who, State: r.State, Body: clip(r.Body, bodyBytes)})
		}
	}
	for _, c := range p.Comments.Nodes {
		if c.Author.name() != login && c.CreatedAt.After(since) {
			f.Comments = append(f.Comments, Comment{Author: c.Author.name(), Body: clip(c.Body, bodyBytes)})
		}
	}
	return f, nil
}

// An Actions job's page: .../actions/runs/RUN/job/JOB.
var jobURL = regexp.MustCompile(`/actions/runs/\d+/job/(\d+)`)

// readLogs adds the end of the log of each failed GitHub Actions job.
func readLogs(repo string, fails []Failure) {
	var wg sync.WaitGroup
	for i := range fails[:min(len(fails), maxFailed)] {
		m := jobURL.FindStringSubmatch(fails[i].URL)
		if m == nil {
			continue
		}
		wg.Go(func() {
			if out, err := gh("run", "view", "--job", m[1], "--log-failed", "-R", repo); err == nil {
				fails[i].Log = tailLog(string(out), logLines)
			}
		})
	}
	wg.Wait()
}

var (
	ansi  = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	stamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT[\d:.]+Z ?`)
)

// tailLog keeps n lines of gh's failed-steps log: those that end at the last
// error GitHub marked, or else the last ones. Each line starts with the job,
// the step and a time, which it drops.
func tailLog(log string, n int) string {
	var lines []string
	end := 0
	for _, l := range strings.Split(strings.TrimRight(log, "\n"), "\n") {
		if parts := strings.SplitN(l, "\t", 3); len(parts) == 3 {
			l = parts[2]
		}
		l = stamp.ReplaceAllString(ansi.ReplaceAllString(l, ""), "")
		lines = append(lines, strings.TrimRight(l, " \r"))
		if strings.Contains(l, "##[error]") {
			end = len(lines)
		}
	}
	if end == 0 {
		end = len(lines) // steps after the error clean up, and say nothing
	}
	return strings.Join(lines[max(0, end-n):end], "\n")
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && cut < len(s) && s[cut]&0xC0 == 0x80 {
		cut-- // not inside a UTF-8 character
	}
	return s[:cut] + " …"
}

// Empty says whether there is nothing to fix.
func (f Feedback) Empty() bool {
	return !f.Conflict && len(f.Failing)+len(f.Threads)+len(f.Reviews)+len(f.Comments)+len(f.Notes) == 0
}

// Count says what the feedback has, as "2 failing checks, 3 review threads".
func (f Feedback) Count() string {
	var parts []string
	add := func(n int, one, many string) {
		if n == 1 {
			parts = append(parts, "1 "+one)
		} else if n > 1 {
			parts = append(parts, fmt.Sprintf("%d %s", n, many))
		}
	}
	if f.Conflict {
		parts = append(parts, "conflicts with "+f.PR.Base)
	}
	add(len(f.Failing), "failing check", "failing checks")
	add(len(f.Threads), "review thread", "review threads")
	add(len(f.Reviews), "review", "reviews")
	add(len(f.Comments), "comment", "comments")
	add(len(f.Notes), "note of yours in Hunk", "notes of yours in Hunk")
	return strings.Join(parts, ", ")
}

// Message is the prompt for the agent: the feedback, and the person's note.
func (f Feedback) Message(note string) string {
	p := f.PR
	var b strings.Builder
	fmt.Fprintf(&b, "Feedback on pull request #%d \"%s\" in %s, branch %s into %s.\n%s\n", p.Number, p.Title, p.Repo, p.Branch, p.Base, p.URL)
	if f.Conflict {
		fmt.Fprintf(&b, "\n## Conflicts\n\nThe branch conflicts with %s. Rebase it on the newest %s, resolve the conflicts, run the checks, and push with --force-with-lease.\n", p.Base, p.Base)
	}
	if len(f.Failing) > 0 {
		b.WriteString("\n## Failing checks\n")
		for _, c := range f.Failing {
			fmt.Fprintf(&b, "\n### %s\n", c.Name)
			if c.URL != "" {
				b.WriteString(c.URL + "\n")
			}
			if c.Log != "" {
				fmt.Fprintf(&b, "The end of its log:\n```\n%s\n```\n", c.Log)
			} else if c.Summary != "" {
				b.WriteString(c.Summary + "\n")
			}
		}
	}
	if len(f.Threads) > 0 {
		b.WriteString("\n## Review threads not resolved\n")
		for _, t := range f.Threads {
			fmt.Fprintf(&b, "\n### %s:%d", t.Path, t.Line)
			if t.Outdated {
				b.WriteString(" (on an older version of the file)")
			}
			b.WriteString("\n")
			for _, c := range t.Comments {
				fmt.Fprintf(&b, "@%s: %s\n", c.Author, c.Body)
			}
		}
	}
	if len(f.Reviews) > 0 {
		b.WriteString("\n## Reviews\n")
		for _, r := range f.Reviews {
			verb := "commented"
			if r.State == "CHANGES_REQUESTED" {
				verb = "requested changes"
			}
			fmt.Fprintf(&b, "\n@%s %s", r.Author, verb)
			if r.Body != "" {
				b.WriteString(": " + r.Body)
			}
			b.WriteString("\n")
		}
	}
	if len(f.Comments) > 0 {
		b.WriteString("\n## Comments since the last commit\n")
		for _, c := range f.Comments {
			fmt.Fprintf(&b, "\n@%s: %s\n", c.Author, c.Body)
		}
	}
	if len(f.Notes) > 0 {
		b.WriteString("\n## My notes on the diff\n")
		for _, n := range f.Notes {
			fmt.Fprintf(&b, "\n### %s\n%s\n", n.where(), n.Body)
		}
	}
	if note = strings.TrimSpace(note); note != "" {
		fmt.Fprintf(&b, "\n## Note\n\n%s\n", note)
	}
	fmt.Fprintf(&b, "\nFix this on branch %s, then commit and push.\n", p.Branch)
	return b.String()
}
