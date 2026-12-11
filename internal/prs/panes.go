package prs

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// One Lua script reads every terminal pane of every session: its program,
// its folder, and what an agent in it reported to Rex.
const panesLua = `
local out = {}
for _, s in ipairs(rex.call("session.list", {}).sessions or {}) do
  rex.call("session.attach", { session_id = s.session_id })
  local view = rex.call("session.view", { session_id = s.session_id })
  for _, w in ipairs(view and view.windows or {}) do
    for _, l in ipairs(w.layers or {}) do
      for _, b in ipairs(l.blocks or {}) do
        if b.flavor == "com.superlogical.terminal.shell" then
          local function call(method)
            return rex.call("block.method", { session_id = s.session_id, block_id = b.block_id, method = method })
          end
          local p = call("process")
          local fg = p and p.foreground
          if fg and fg.cwd then
            local st = call("program_status")
            out[#out + 1] = { session_id = s.session_id, session = s.label or "", block = b.block_id,
              cwd = fg.cwd, argv0 = fg.argv0 or "", name = fg.name or "", pid = fg.pid or 0,
              status = st and st.records and #st.records > 0 and st.records or nil }
          end
        end
      end
    end
  end
end
return { panes = #out > 0 and out or nil }
`

// Pane is a terminal pane in Rex, with the git branch of its folder.
type Pane struct {
	SessionID string   `json:"session_id"`
	Session   string   `json:"session"` // the session's label
	Block     string   `json:"block"`
	Cwd       string   `json:"cwd"`
	Argv0     string   `json:"argv0"`
	Name      string   `json:"name"`
	Pid       int      `json:"pid"` // the foreground program's
	Status    []status `json:"status"`

	Branch string   `json:"-"`
	Repos  []string `json:"-"` // owner/name of each remote, in lower case
	remote map[string]string
}

// Agents that don't report to Rex are found by their program's name.
var agentNames = []string{"claude", "codex", "opencode", "gemini", "aider", "amp", "goose", "cursor-agent", "droid", "crush"}

var shells = []string{"zsh", "bash", "fish", "sh", "dash", "ksh", "tcsh", "nu"}

func (p Pane) program() string { return filepath.Base(strings.TrimPrefix(p.Argv0, "-")) }

// Shell says whether the pane shows a shell prompt.
func (p Pane) Shell() bool { return slices.Contains(shells, p.program()) }

// Agent names the agent the pane runs, such as claude, or is empty.
func (p Pane) Agent() string {
	if p.Shell() {
		return ""
	}
	if s := p.newest(); s.App != "" {
		return strings.TrimSuffix(s.App, "-code") // Claude Code reports itself as claude-code
	}
	if slices.Contains(agentNames, p.program()) {
		return p.program()
	}
	if strings.Contains(p.Name, "claude") {
		return "claude"
	}
	return ""
}

// State is what the agent last reported, such as working, idle or blocked.
func (p Pane) State() string { return p.newest().State }

// status is what a program reported to Rex with OSC 7501.
type status struct {
	App       string `json:"effective_app"`
	State     string `json:"state"`
	UpdatedAt string `json:"updated_at"`
}

func (p Pane) newest() (s status) {
	for _, r := range p.Status {
		if r.App != "" && r.UpdatedAt > s.UpdatedAt {
			s = r
		}
	}
	return s
}

// Folder is the last part of the pane's folder.
func (p Pane) Folder() string { return filepath.Base(p.Cwd) }

// Remote is the name of the pane's git remote for a repository.
func (p Pane) Remote(repo string) string { return p.remote[strings.ToLower(repo)] }

// Panes lists the terminal panes in Rex, with each one's git branch and
// GitHub repositories.
func Panes() ([]Pane, error) {
	bin, err := rex.Bin()
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(bin, "do", "-e", panesLua).Output()
	if err != nil {
		return nil, err
	}
	var res struct {
		Panes []Pane `json:"panes"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return nil, err
	}
	// Panes often share a folder, so each folder is read once.
	infos := map[string]*gitInfo{}
	for _, p := range res.Panes {
		infos[p.Cwd] = &gitInfo{}
	}
	var wg sync.WaitGroup
	for dir, info := range infos {
		wg.Go(func() { *info = readGit(dir) })
	}
	wg.Wait()
	for i := range res.Panes {
		info := infos[res.Panes[i].Cwd]
		res.Panes[i].Branch, res.Panes[i].remote = info.branch, info.remote
		for repo := range info.remote {
			res.Panes[i].Repos = append(res.Panes[i].Repos, repo)
		}
	}
	return res.Panes, nil
}

type gitInfo struct {
	branch string
	remote map[string]string // owner/name: remote name
}

func readGit(dir string) gitInfo {
	info := gitInfo{remote: map[string]string{}}
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--quiet", "--short", "HEAD").Output()
	if err != nil {
		return info // not a repository, or no branch
	}
	info.branch = strings.TrimSpace(string(out))
	out, _ = exec.Command("git", "-C", dir, "config", "--get-regexp", `^remote\..*\.url$`).Output()
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		key, url, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
		if repo := repoOf(url); repo != "" {
			if _, taken := info.remote[repo]; !taken || name == "origin" {
				info.remote[repo] = name
			}
		}
	}
	return info
}

// repoOf reads owner/name, in lower case, from the URL of a remote on
// GitHub, such as git@github.com:owner/name.git or
// https://github.com/owner/name. An SSH alias counts if its name has github
// in it, as github.com-work does.
func repoOf(url string) string {
	url = strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(url), "/"), ".git")
	var host string
	if i := strings.Index(url, "://"); i >= 0 {
		var ok bool
		if host, url, ok = strings.Cut(url[i+3:], "/"); !ok {
			return ""
		}
	} else if h, path, ok := strings.Cut(url, ":"); ok {
		host, url = h, path // scp form: host:owner/name
	} else {
		return "" // a local path
	}
	if _, h, ok := strings.Cut(host, "@"); ok {
		host = h
	}
	if !strings.Contains(strings.ToLower(host), "github") {
		return ""
	}
	parts := strings.Split(url, "/")
	if len(parts) < 2 || parts[len(parts)-2] == "" || parts[len(parts)-1] == "" {
		return ""
	}
	return strings.ToLower(parts[len(parts)-2] + "/" + parts[len(parts)-1])
}

// Owner is the pane that works on a pull request's branch: one whose agent
// reported last, or else a shell on the branch. It returns nil if no pane is
// on the branch.
func Owner(pr PR, panes []Pane) *Pane {
	repos := []string{strings.ToLower(pr.Repo), strings.ToLower(pr.HeadRepo)}
	var best *Pane
	rank := func(p *Pane) (int, string) {
		switch {
		case p.Agent() != "":
			return 2, p.newest().UpdatedAt
		case p.Shell():
			return 1, ""
		}
		return 0, ""
	}
	for i := range panes {
		p := &panes[i]
		if p.Branch != pr.Branch || !slices.ContainsFunc(p.Repos, func(r string) bool { return slices.Contains(repos, r) }) {
			continue
		}
		r, at := rank(p)
		if r == 0 {
			continue
		}
		if best == nil {
			best = p
			continue
		}
		if br, bat := rank(best); r > br || (r == br && at > bat) {
			best = p
		}
	}
	return best
}

// Checkout is a folder with a clone of the repository, for reading its diff.
func Checkout(repo string, panes []Pane) (dir, remote string) {
	for _, p := range panes {
		if r := p.Remote(repo); r != "" {
			return p.Cwd, r
		}
	}
	return "", ""
}
