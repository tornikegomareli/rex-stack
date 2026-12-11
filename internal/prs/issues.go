package prs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Issue is an open issue in a repository that a pane has a clone of.
type Issue struct {
	Repo      string    `json:"repo"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Author    string    `json:"author"`
	Updated   time.Time `json:"updated"`
	Labels    []string  `json:"labels"`
	Assignees []string  `json:"assignees"`
	Comments  int       `json:"comments"`
}

// Key names an issue across repositories.
func (i Issue) Key() string { return strings.ToLower(i.Repo) + "#" + fmt.Sprint(i.Number) }

// Issues is what GitHub said about the issues of some repositories.
type Issues struct {
	Repos []string  `json:"repos"` // owner/name in lower case, sorted
	List  []Issue   `json:"list"`
	At    time.Time `json:"at"`
}

const issuesPerRepo = 30

// Repos lists the GitHub repositories that panes have clones of.
func Repos(panes []Pane) []string {
	var out []string
	for _, p := range panes {
		for _, r := range p.Repos {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	slices.Sort(out)
	return out
}

// FetchIssues reads the open issues of each repository, the most recently
// updated first, in one query.
func FetchIssues(repos []string) (Issues, error) {
	res := Issues{Repos: repos, At: time.Now()}
	if len(repos) == 0 {
		return res, nil
	}
	var q strings.Builder
	q.WriteString("query {")
	for i, r := range repos {
		owner, name, _ := strings.Cut(r, "/")
		o, _ := json.Marshal(owner)
		n, _ := json.Marshal(name)
		fmt.Fprintf(&q, ` r%d: repository(owner: %s, name: %s) { nameWithOwner issues(states: OPEN, first: %d, orderBy: {field: UPDATED_AT, direction: DESC}) { nodes {
  number title url updatedAt author { login }
  labels(first: 5) { nodes { name } } assignees(first: 5) { nodes { login } } comments { totalCount } } } }`, i, o, n, issuesPerRepo)
	}
	q.WriteString(" }")
	// A repository that is gone, or that the person can't see, is null, and
	// the rest still come back.
	var data map[string]*struct {
		NameWithOwner string
		Issues        struct {
			Nodes []struct {
				Number    int
				Title     string
				URL       string
				UpdatedAt time.Time
				Author    *author
				Labels    struct{ Nodes []struct{ Name string } }
				Assignees struct{ Nodes []struct{ Login string } }
				Comments  struct{ TotalCount int }
			}
		}
	}
	if err := graphql(q.String(), nil, &data); err != nil {
		return Issues{}, err
	}
	for i := range repos {
		r := data[fmt.Sprintf("r%d", i)]
		if r == nil {
			continue
		}
		for _, n := range r.Issues.Nodes {
			is := Issue{Repo: r.NameWithOwner, Number: n.Number, Title: n.Title, URL: n.URL, Author: n.Author.name(),
				Updated: n.UpdatedAt, Comments: n.Comments.TotalCount}
			for _, l := range n.Labels.Nodes {
				is.Labels = append(is.Labels, l.Name)
			}
			for _, a := range n.Assignees.Nodes {
				is.Assignees = append(is.Assignees, a.Login)
			}
			res.List = append(res.List, is)
		}
	}
	return res, nil
}

func issuesPath() string { return filepath.Join(filepath.Dir(cachePath()), "issues.json") }

// CachedIssues returns the issues that were saved last.
func CachedIssues() Issues {
	var is Issues
	if b, err := os.ReadFile(issuesPath()); err == nil {
		json.Unmarshal(b, &is)
	}
	return is
}

// SaveIssues keeps the issues for the next start.
func SaveIssues(is Issues) error { return save(issuesPath(), is) }

// IssueFeedback is an issue with its description and comments, to send to
// an agent.
type IssueFeedback struct {
	Issue    Issue
	Body     string
	Comments []Comment
}

// GatherIssue reads an issue's description and its last comments.
func GatherIssue(is Issue) (IssueFeedback, error) {
	owner, name, _ := strings.Cut(is.Repo, "/")
	var res struct {
		Repository struct {
			Issue struct {
				Body     string
				Comments struct {
					Nodes []struct {
						Author *author
						Body   string
					}
				}
			}
		}
	}
	err := graphql(`query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { issue(number: $number) { body comments(last: 30) { nodes { author { login } body } } } } }`,
		map[string]any{"owner": owner, "name": name, "number": is.Number}, &res)
	if err != nil {
		return IssueFeedback{}, err
	}
	f := IssueFeedback{Issue: is, Body: clip(res.Repository.Issue.Body, 4*bodyBytes)}
	for _, c := range res.Repository.Issue.Comments.Nodes {
		f.Comments = append(f.Comments, Comment{Author: c.Author.name(), Body: clip(c.Body, bodyBytes)})
	}
	return f, nil
}

// Count says what the issue has, as "2 comments".
func (f IssueFeedback) Count() string {
	if len(f.Comments) == 0 {
		return "the description"
	}
	return "the description and " + plural(len(f.Comments), "comment", "comments")
}

// Message is the prompt for the agent: the issue, and the person's note.
func (f IssueFeedback) Message(note string) string {
	is := f.Issue
	var b strings.Builder
	fmt.Fprintf(&b, "GitHub issue #%d \"%s\" in %s.\n%s\n", is.Number, is.Title, is.Repo, is.URL)
	if f.Body != "" {
		b.WriteString("\n" + f.Body + "\n")
	}
	if len(f.Comments) > 0 {
		b.WriteString("\n## Comments\n")
		for _, c := range f.Comments {
			fmt.Fprintf(&b, "\n@%s: %s\n", c.Author, c.Body)
		}
	}
	if note = strings.TrimSpace(note); note != "" {
		fmt.Fprintf(&b, "\n## Note\n\n%s\n", note)
	}
	fmt.Fprintf(&b, "\nResolve this issue on a new branch. When it is ready, open a pull request that closes #%d.\n", is.Number)
	return b.String()
}
