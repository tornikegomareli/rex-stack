package prs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// RepoView is what GitHub shows for a repository: its newest open pull
// requests and issues, and how many are open.
type RepoView struct {
	Repo       string    `json:"repo"` // owner/name, as GitHub writes it
	Login      string    `json:"login"`
	PRs        []PR      `json:"prs"`
	Issues     []Issue   `json:"issues"`
	Merged     []Merged  `json:"merged"` // the last that merged
	PRTotal    int       `json:"pr_total"`
	IssueTotal int       `json:"issue_total"`
	At         time.Time `json:"at"`
}

// perRepo is how many of the newest open pull requests, and issues, are
// read. A hundred pull requests with their checks and threads in one query
// can take GitHub past its time limit.
const perRepo = 50

// FetchRepo reads a repository's newest open pull requests and issues. Its
// three queries run at once: the pull requests, the issues, and a search for
// the pull requests that ask for the person's review, which counts requests
// to their teams too.
func FetchRepo(repo string) (RepoView, error) {
	owner, name, _ := strings.Cut(repo, "/")
	vars := map[string]any{"owner": owner, "name": name}
	var prs struct {
		Viewer     struct{ Login string }
		Repository *struct {
			NameWithOwner string
			PullRequests  struct {
				TotalCount int
				Nodes      []prNode
			}
			Merged struct {
				Nodes []struct {
					Number                         int
					Title, HeadRefName, HeadRefOid string
					MergedAt                       time.Time
				}
			}
		}
	}
	var issues struct {
		Repository *struct {
			Issues struct {
				TotalCount int
				Nodes      []struct {
					Number               int
					Title, URL           string
					CreatedAt, UpdatedAt time.Time
					Author               *author
					Labels               struct{ Nodes []struct{ Name string } }
					Assignees            struct{ Nodes []struct{ Login string } }
					Comments             struct{ TotalCount int }
				}
			}
		}
	}
	var asked struct {
		Search struct{ Nodes []struct{ Number int } }
	}
	newest := fmt.Sprintf("states: OPEN, first: %d, orderBy: {field: CREATED_AT, direction: DESC}", perRepo)
	errs := make([]error, 3)
	var wg sync.WaitGroup
	wg.Go(func() {
		errs[0] = graphql(`query($owner: String!, $name: String!) { viewer { login } repository(owner: $owner, name: $name) {
  nameWithOwner pullRequests(`+newest+`) { totalCount nodes { ...pr } }
  merged: pullRequests(states: MERGED, first: 30, orderBy: {field: UPDATED_AT, direction: DESC}) { nodes { number title headRefName headRefOid mergedAt } } } }`+prFields, vars, &prs)
	})
	wg.Go(func() {
		errs[1] = graphql(`query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) { issues(`+newest+`) {
  totalCount nodes { number title url createdAt updatedAt author { login }
  labels(first: 5) { nodes { name } } assignees(first: 5) { nodes { login } } comments { totalCount } } } } }`, vars, &issues)
	})
	wg.Go(func() {
		errs[2] = graphql(`query($q: String!) { search(query: $q, type: ISSUE, first: 100) { nodes { ... on PullRequest { number } } } }`,
			map[string]any{"q": fmt.Sprintf("repo:%s is:pr is:open review-requested:@me", repo)}, &asked)
	})
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return RepoView{}, err
		}
	}
	if prs.Repository == nil || issues.Repository == nil {
		return RepoView{}, fmt.Errorf("GitHub has no repository %s that you can see", repo)
	}
	r := prs.Repository
	v := RepoView{Repo: r.NameWithOwner, Login: prs.Viewer.Login, At: time.Now(),
		PRTotal: r.PullRequests.TotalCount, IssueTotal: issues.Repository.Issues.TotalCount}
	var requested []int
	for _, n := range asked.Search.Nodes {
		requested = append(requested, n.Number)
	}
	for _, n := range r.PullRequests.Nodes {
		p := n.pr()
		p.Asked = slices.Contains(requested, p.Number)
		v.PRs = append(v.PRs, p)
	}
	for _, n := range r.Merged.Nodes {
		v.Merged = append(v.Merged, Merged{Number: n.Number, Title: n.Title, Branch: n.HeadRefName, Head: n.HeadRefOid, At: n.MergedAt})
	}
	for _, n := range issues.Repository.Issues.Nodes {
		is := Issue{Repo: r.NameWithOwner, Number: n.Number, Title: n.Title, URL: n.URL, Author: n.Author.name(),
			Created: n.CreatedAt, Updated: n.UpdatedAt, Comments: n.Comments.TotalCount}
		for _, l := range n.Labels.Nodes {
			is.Labels = append(is.Labels, l.Name)
		}
		for _, a := range n.Assignees.Nodes {
			is.Assignees = append(is.Assignees, a.Login)
		}
		v.Issues = append(v.Issues, is)
	}
	return v, nil
}

func stateDir() string { return filepath.Dir(cachePath()) }

func repoCache(repo string) string {
	return filepath.Join(stateDir(), "repos", strings.ToLower(strings.ReplaceAll(repo, "/", "-"))+".json")
}

// CachedRepo returns what was saved last for a repository.
func CachedRepo(repo string) RepoView {
	var v RepoView
	if b, err := os.ReadFile(repoCache(repo)); err == nil {
		json.Unmarshal(b, &v)
	}
	return v
}

// SaveRepo keeps a repository's view for the next start.
func SaveRepo(v RepoView) error { return save(repoCache(v.Repo), v) }

// home is the repository a clone's pull requests and issues are in: its
// upstream remote's, as in a fork, or else its origin's, or else the first.
func home(remote map[string]string) string {
	var repos []string
	for repo := range remote {
		repos = append(repos, repo)
	}
	slices.Sort(repos)
	for _, want := range []string{"upstream", "origin"} {
		for _, repo := range repos {
			if remote[repo] == want {
				return repo
			}
		}
	}
	if len(repos) > 0 {
		return repos[0]
	}
	return ""
}

// The inbox shows the repository of the pane that its key was pressed in.
// The key writes that repository to a file for the pane's Rex session, which
// the inbox reads.
func scopePath(session string) string {
	return filepath.Join(stateDir(), "scope", notWord.ReplaceAllString(session, "-"))
}

// SetScope makes the inbox of block's Rex session show the repository of
// block's folder, or every repository when the folder is not a clone.
func SetScope(block string) error {
	place, err := rex.Locate(block)
	if err != nil {
		return err
	}
	var res struct {
		Foreground struct{ Cwd string } `json:"foreground"`
	}
	if err := rex.Call(place.Session, rex.Terminal+".process", map[string]any{"block_id": block}, &res); err != nil {
		return err
	}
	repo := ""
	if res.Foreground.Cwd != "" {
		repo = home(readGit(res.Foreground.Cwd).remote)
	}
	path := scopePath(place.Session)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(repo), 0o600)
}

// Scope is the repository the inbox of a Rex session shows. It is empty for
// every repository.
func Scope(session string) string {
	b, _ := os.ReadFile(scopePath(session))
	return strings.TrimSpace(string(b))
}
