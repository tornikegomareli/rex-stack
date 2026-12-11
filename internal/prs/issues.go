package prs

import (
	"fmt"
	"strings"
	"time"
)

// Issue is an open issue.
type Issue struct {
	Repo      string    `json:"repo"`
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	URL       string    `json:"url"`
	Author    string    `json:"author"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	Labels    []string  `json:"labels"`
	Assignees []string  `json:"assignees"`
	Comments  int       `json:"comments"`
}

// Key names an issue across repositories.
func (i Issue) Key() string { return strings.ToLower(i.Repo) + "#" + fmt.Sprint(i.Number) }

// IssueFeedback is an issue with its description and its last comments, to
// show or to send to an agent.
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
						Author    *author
						Body      string
						CreatedAt time.Time
					}
				}
			}
		}
	}
	err := graphql(`query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { issue(number: $number) { body comments(last: 30) { nodes { author { login } body createdAt } } } } }`,
		map[string]any{"owner": owner, "name": name, "number": is.Number}, &res)
	if err != nil {
		return IssueFeedback{}, err
	}
	f := IssueFeedback{Issue: is, Body: res.Repository.Issue.Body}
	for _, c := range res.Repository.Issue.Comments.Nodes {
		f.Comments = append(f.Comments, Comment{Author: c.Author.name(), Body: c.Body, At: c.CreatedAt})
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
	if body := clip(f.Body, 4*bodyBytes); body != "" {
		b.WriteString("\n" + body + "\n")
	}
	if len(f.Comments) > 0 {
		b.WriteString("\n## Comments\n")
		for _, c := range f.Comments {
			fmt.Fprintf(&b, "\n@%s: %s\n", c.Author, clip(c.Body, bodyBytes))
		}
	}
	if note = strings.TrimSpace(note); note != "" {
		fmt.Fprintf(&b, "\n## Note\n\n%s\n", note)
	}
	fmt.Fprintf(&b, "\nResolve this issue on a new branch. When it is ready, open a pull request that closes #%d.\n", is.Number)
	return b.String()
}
