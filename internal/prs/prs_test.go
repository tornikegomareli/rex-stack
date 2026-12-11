package prs

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func TestRepoOf(t *testing.T) {
	cases := map[string]string{
		"git@github.com:InsaneArts/drooop-v2.git":       "insanearts/drooop-v2",
		"https://github.com/tornikegomareli/rex-stack":  "tornikegomareli/rex-stack",
		"https://github.com/tornikegomareli/rex-stack/": "tornikegomareli/rex-stack",
		"https://user@github.com/a/b.git":               "a/b",
		"ssh://git@github.com/a/b.git":                  "a/b",
		"git@github-work:Org/Repo.git":                  "org/repo", // a host alias for a second account
		"/Users/me/src/repo":                            "",
		"https://github.com":                            "",
		"git@github.com:only-owner":                     "",
		"https://example.com/group/sub/project.git":     "", // not GitHub
		"git@gitlab.com:a/b.git":                        "",
		"  git@github.com:a/b.git  ":                    "a/b",
	}
	for url, want := range cases {
		if got := repoOf(url); got != want {
			t.Errorf("repoOf(%q) = %q, want %q", url, got, want)
		}
	}
}

func pane(block, branch, argv0, app, state, at string, repos ...string) Pane {
	p := Pane{Block: block, Branch: branch, Argv0: argv0, Cwd: "/src/" + block, remote: map[string]string{}}
	if app != "" {
		p.Status = []status{{App: app, State: state, UpdatedAt: at}}
	}
	for _, r := range repos {
		p.Repos = append(p.Repos, r)
		p.remote[r] = "origin"
	}
	return p
}

func TestOwnerPrefersTheNewestAgentOnTheBranch(t *testing.T) {
	pr := PR{Repo: "Org/App", HeadRepo: "Org/App", Branch: "fix"}
	panes := []Pane{
		pane("shell", "fix", "-zsh", "", "", "", "org/app"),
		pane("old", "fix", "claude", "claude-code", "idle", "2026-01-01T00:00:00Z", "org/app"),
		pane("new", "fix", "claude", "claude-code", "working", "2026-02-01T00:00:00Z", "org/app"),
		pane("other-branch", "main", "claude", "claude-code", "idle", "2026-03-01T00:00:00Z", "org/app"),
		pane("other-repo", "fix", "claude", "claude-code", "idle", "2026-03-01T00:00:00Z", "org/else"),
		pane("editor", "fix", "nvim", "", "", "", "org/app"),
	}
	if o := Owner(pr, panes); o == nil || o.Block != "new" {
		t.Fatalf("owner = %v, want new", o)
	}
	if o := Owner(pr, panes[:1]); o == nil || o.Block != "shell" {
		t.Fatalf("without agents, the shell owns it: %v", o)
	}
	if o := Owner(pr, panes[5:]); o != nil {
		t.Fatalf("an editor can't take feedback: %v", o)
	}
}

func TestOwnerOfAForkMatchesTheHeadRepository(t *testing.T) {
	pr := PR{Repo: "upstream/app", HeadRepo: "me/app", Branch: "fix"}
	panes := []Pane{pane("p", "fix", "codex", "", "", "", "me/app")}
	if o := Owner(pr, panes); o == nil || o.Agent() != "codex" {
		t.Fatalf("owner = %v", o)
	}
}

func TestAgentIsEmptyAfterTheAgentExits(t *testing.T) {
	// Claude Code's last report stays after it exits, and the shell is back.
	p := pane("p", "fix", "-zsh", "claude-code", "idle", "2026-01-01T00:00:00Z")
	if p.Agent() != "" || !p.Shell() {
		t.Fatalf("agent %q, shell %v", p.Agent(), p.Shell())
	}
}

func TestChanges(t *testing.T) {
	at := time.Now()
	base := PR{Repo: "o/r", Number: 1, Checks: Checks{Total: 2, Running: 2}}
	old := Inbox{At: at, Open: []PR{base, {Repo: "o/r", Number: 2}}}
	if Changes(Inbox{}, old) != nil {
		t.Fatal("the first read has no changes")
	}
	now := base
	now.Checks = Checks{Total: 2, Passed: 1, Failed: []string{"build"}}
	now.Review = "CHANGES_REQUESTED"
	now.Threads = 2
	now.Comments = 1
	fresh := PR{Repo: "o/r", Number: 3, Asked: true}
	next := Inbox{At: at, Open: []PR{now, fresh}, Closed: []PR{{Repo: "o/r", Number: 2, State: "MERGED"}}}
	var got []string
	for _, c := range Changes(old, next) {
		got = append(got, c.Kind+": "+c.Text)
	}
	want := []string{
		"failed: #1 checks failed: build",
		"changes: #1 changes requested",
		"comments: #1 3 new comments",
		"asked: #3 asks for your review",
		"merged: #2 merged",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("changes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	passed := now
	passed.Checks = Checks{Total: 2, Passed: 2}
	if c := Changes(next, Inbox{At: at, Open: []PR{passed}}); len(c) != 1 || c[0].Kind != "passed" {
		t.Fatalf("passed: %+v", c)
	}
}

func TestTailLogEndsAtTheLastError(t *testing.T) {
	log := "build\tRun tests\t2026-12-09T11:34:03.4439440Z compiling\n" +
		"build\tRun tests\t2026-12-09T11:34:04.0000000Z \x1b[31mFAIL\x1b[0m TestX\n" +
		"build\tRun tests\t2026-12-09T11:34:05.0000000Z ##[error]Process completed with exit code 1.\n" +
		"build\tPost\t2026-12-09T11:34:06.0000000Z Cleaning up orphan processes\n"
	if got, want := tailLog(log, 2), "FAIL TestX\n##[error]Process completed with exit code 1."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := tailLog("a\tb\t2026-12-09T11:34:03Z one\na\tb\t2026-12-09T11:34:03Z two\n", 5); got != "one\ntwo" {
		t.Fatalf("without an error it keeps the end: %q", got)
	}
}

func TestMessage(t *testing.T) {
	f := Feedback{
		PR:      PR{Repo: "o/r", Number: 9, Title: "Paper", Branch: "docs", Base: "main", URL: "https://github.com/o/r/pull/9"},
		Failing: []Failure{{Name: "test", URL: "u", Log: "FAIL"}},
		Threads: []Thread{{Path: "a.go", Line: 4, Outdated: true, Comments: []Comment{{Author: "eke", Body: "rename"}, {Author: "me", Body: "ok"}}}},
		Reviews: []Comment{{Author: "eke", State: "CHANGES_REQUESTED", Body: "migrate first"}},
	}
	msg := f.Message("  keep the links ")
	for _, want := range []string{
		`#9 "Paper" in o/r, branch docs into main`,
		"### test\nu\nThe end of its log:\n```\nFAIL\n```",
		"### a.go:4 (on an older version of the file)\n@eke: rename\n@me: ok",
		"@eke requested changes: migrate first",
		"## Note\n\nkeep the links\n",
		"Fix this on branch docs, then commit and push.",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(f.Message(""), "## Note") {
		t.Error("no note, no note section")
	}
	if got := f.Count(); got != "1 failing check, 1 review thread, 1 review" {
		t.Errorf("count: %q", got)
	}
	if !(Feedback{}).Empty() || f.Empty() {
		t.Error("empty")
	}
}

func TestClipKeepsCharactersWhole(t *testing.T) {
	// á takes two bytes, so a cut inside one moves back before it.
	for n, want := range []string{" …", " …", "á …", "á …", "áá …", "áá …", "ááá"} {
		if got := clip("ááá", n); got != want {
			t.Errorf("clip(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestLastSessionFindsTheNewestOnTheBranch(t *testing.T) {
	config := t.TempDir()
	dir := "/Users/me/src/my.app"
	folder := filepath.Join(config, "projects", "-Users-me-src-my-app")
	os.MkdirAll(folder, 0o755)
	write := func(id, branch string, age time.Duration) {
		path := filepath.Join(folder, id+".jsonl")
		os.WriteFile(path, []byte(`{"gitBranch":"main"}`+"\n"+`{"cwd":"x","gitBranch":"`+branch+`","sessionId":"`+id+`"}`+"\n"), 0o600)
		at := time.Now().Add(-age)
		os.Chtimes(path, at, at)
	}
	write("old-fix", "fix", 2*time.Hour)
	write("new-fix", "fix", time.Hour)
	write("newest-main", "main", time.Minute)
	if got := lastSession(config, dir, "fix"); got != "new-fix" {
		t.Fatalf("got %q", got)
	}
	if got := lastSession(config, dir, "other"); got != "" {
		t.Fatalf("no session ran on the branch: %q", got)
	}
}

func TestCommandStartsWithTheAccount(t *testing.T) {
	got := (Target{Account: "/Users/me/.claude-work"}).command("/f.md")
	if want := `CLAUDE_SECURESTORAGE_CONFIG_DIR='/Users/me/.claude-work' claude "$(cat '/f.md')"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	argv := Target{New: true, Worktree: "issue-7", Account: "/acct"}.argv("fix it")
	if want := []string{"/usr/bin/env", "CLAUDE_SECURESTORAGE_CONFIG_DIR=/acct", "claude", "--worktree=issue-7", "fix it"}; !slices.Equal(argv, want) {
		t.Errorf("argv %q", argv)
	}
	if argv := (Target{New: true, Worktree: "issue-7"}).argv("x"); !slices.Equal(argv, []string{"claude", "--worktree=issue-7", "x"}) {
		t.Errorf("without an account: %q", argv)
	}
}

func TestIssueTargetsPutFreeAgentsFirst(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir()) // no recorded accounts
	is := Issue{Repo: "Org/App", Number: 7}
	panes := []Pane{
		pane("shell", "main", "-zsh", "", "", "", "org/app"),
		pane("busy", "fix", "claude", "claude-code", "working", "2026-03-01T00:00:00Z", "org/app"),
		pane("asking", "fix", "claude", "claude-code", "blocked", "2026-03-01T00:00:00Z", "org/app"),
		pane("idle-old", "main", "claude", "claude-code", "idle", "2026-01-01T00:00:00Z", "org/app"),
		pane("idle-new", "x", "codex", "codex", "done", "2026-02-01T00:00:00Z", "org/app"),
		pane("elsewhere", "main", "claude", "claude-code", "idle", "2026-04-01T00:00:00Z", "org/other"),
	}
	got, err := issueTargets(is, panes)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tg := range got {
		n := tg.Pane.Block
		if tg.New {
			n = "new beside " + n + " in " + tg.Worktree
		}
		names = append(names, n)
	}
	if want := []string{"idle-new", "idle-old", "new beside busy in issue-7", "busy"}; !slices.Equal(names, want) {
		t.Fatalf("targets %q, want %q", names, want)
	}
	if _, err := issueTargets(Issue{Repo: "nobody/here"}, panes); err == nil {
		t.Fatal("no clone, no target")
	}
}

func TestIssueMessage(t *testing.T) {
	f := IssueFeedback{
		Issue:    Issue{Repo: "o/r", Number: 7, Title: "Crash", URL: "https://github.com/o/r/issues/7"},
		Body:     "It crashes on start.",
		Comments: []Comment{{Author: "ann", Body: "Me too"}},
	}
	msg := f.Message("look at the logs")
	for _, want := range []string{
		"GitHub issue #7 \"Crash\" in o/r.\nhttps://github.com/o/r/issues/7\n\nIt crashes on start.\n",
		"## Comments\n\n@ann: Me too\n",
		"## Note\n\nlook at the logs\n",
		"open a pull request that closes #7.",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("the message lacks %q:\n%s", want, msg)
		}
	}
	if f.Count() != "the description and 1 comment" {
		t.Errorf("count %q", f.Count())
	}
}

func TestHomePrefersUpstreamThenOrigin(t *testing.T) {
	cases := []struct {
		remote map[string]string
		want   string
	}{
		{map[string]string{"me/app": "origin", "org/app": "upstream"}, "org/app"},
		{map[string]string{"me/app": "origin", "x/y": "backup"}, "me/app"},
		{map[string]string{"b/b": "one", "a/a": "two"}, "a/a"},
		{map[string]string{}, ""},
	}
	for _, c := range cases {
		if got := home(c.remote); got != c.want {
			t.Errorf("home(%v) = %q, want %q", c.remote, got, c.want)
		}
	}
}

func TestScopeIsReadForTheRexSession(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if repo := Scope("session:1"); repo != "" {
		t.Fatalf("no scope yet: %q", repo)
	}
	path := scopePath("session:1")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte("org/app"), 0o600)
	if repo := Scope("session:1"); repo != "org/app" {
		t.Fatalf("scope %q", repo)
	}
	if repo := Scope("session:2"); repo != "" {
		t.Fatalf("another session has its own scope: %q", repo)
	}
}

func TestFiltersAndOrderAreGitHubs(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	m := &model{tab: prTab, view: RepoView{Login: "me", At: day(20), PRs: []PR{
		{Repo: "o/r", Number: 1, Author: "me", Created: day(1)},
		{Repo: "o/r", Number: 2, Author: "ann", Created: day(3), Assignees: []string{"me"}},
		{Repo: "o/r", Number: 3, Author: "bob", Created: day(2), Asked: true},
	}, Issues: []Issue{
		{Repo: "o/r", Number: 4, Author: "me", Created: day(1)},
		{Repo: "o/r", Number: 5, Author: "ann", Created: day(2), Assignees: []string{"me"}},
	}}}
	numbers := func() []int {
		var out []int
		for _, it := range m.items {
			if it.pr != nil {
				out = append(out, it.pr.Number)
			} else {
				out = append(out, it.issue.Number)
			}
		}
		return out
	}
	m.build()
	if got := numbers(); !slices.Equal(got, []int{2, 3, 1}) {
		t.Fatalf("all, newest first: %v", got)
	}
	if !slices.Equal(m.counts, []int{3, 1, 1, 1}) {
		t.Fatalf("counts %v", m.counts)
	}
	for f, want := range [][]int{1: {1}, 2: {2}, 3: {3}} {
		if f == 0 {
			continue
		}
		m.setFilter(f)
		if got := numbers(); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", filters[prTab][f], got, want)
		}
	}
	m.tab = issueTab
	m.build()
	if got := numbers(); !slices.Equal(got, []int{5, 4}) || !slices.Equal(m.counts, []int{2, 1, 1}) {
		t.Fatalf("issues %v, counts %v", got, m.counts)
	}
	m.search = "#4"
	m.build()
	if got := numbers(); !slices.Equal(got, []int{4}) {
		t.Fatalf("search: %v", got)
	}
}

func TestEveryRepositoryWithoutAScope(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := &model{session: "session:1"}
	m.rescope()
	if m.tab != allTab || !slices.Equal(m.tabs(), []int{allTab}) {
		t.Fatalf("tab %d, tabs %v", m.tab, m.tabs())
	}
	path := scopePath("session:1")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte("org/app"), 0o600)
	m.rescope()
	if m.repo != "org/app" || m.tab != prTab {
		t.Fatalf("the key set org/app: repo %q, tab %d", m.repo, m.tab)
	}
	m.tab, m.filter[prTab] = issueTab, 1
	m.rescope() // nothing changed since
	if m.tab != issueTab || m.filter[prTab] != 1 {
		t.Fatal("the tab and filter stay when the scope does")
	}
	os.WriteFile(path, []byte("org/other"), 0o600)
	m.rescope()
	if m.repo != "org/other" || m.tab != prTab || m.filter[prTab] != 0 {
		t.Fatalf("another repository opens on all its pull requests: %q tab %d filter %d", m.repo, m.tab, m.filter[prTab])
	}
}

func TestCommandResumesWithTheFileAsThePrompt(t *testing.T) {
	file := "/state/it's.md"
	if got, want := (Target{}).command(file), `claude "$(cat '/state/it'\''s.md')"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := (Target{Session: "abc"}).command(file), `claude --resume abc "$(cat '/state/it'\''s.md')"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestChecksState(t *testing.T) {
	for want, c := range map[string]Checks{
		"":        {},
		"passed":  {Total: 2, Passed: 2},
		"running": {Total: 2, Passed: 1, Running: 1},
		"failed":  {Total: 3, Running: 1, Failed: []string{"x"}},
	} {
		if got := c.State(); got != want {
			t.Errorf("%+v: %q, want %q", c, got, want)
		}
	}
}

func TestWrap(t *testing.T) {
	got := wrap("one two three four\n\nlongwordthatdoesnotfit", 9)
	want := []string{"one two", "three", "four", "", "longwordt", "hatdoesno", "tfit"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// TestHelperWaits stands in for a program in a pane.
func TestHelperWaits(t *testing.T) {
	if os.Getenv("PRS_TEST_WAIT") == "1" {
		time.Sleep(30 * time.Second)
	}
}

func TestAccountComesFromAClaudeInThePaneOrItsSession(t *testing.T) {
	// Each fake Claude Code is this test program, waiting, with the account in
	// its environment. macOS hides the environment of its own programs, such
	// as sleep, from other processes.
	start := func(env ...string) int {
		cmd := exec.Command(os.Args[0], "-test.run=TestHelperWaits")
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, accountVar+"=") {
				cmd.Env = append(cmd.Env, kv)
			}
		}
		cmd.Env = append(cmd.Env, append(env, "PRS_TEST_WAIT=1")...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		return cmd.Process.Pid
	}
	claude := func(block, session string, pid int) Pane {
		return Pane{Block: block, SessionID: session, Argv0: "claude", Pid: pid}
	}
	panes := []Pane{
		{Block: "shell", SessionID: "s1", Argv0: "-zsh"},
		claude("agent", "s1", start(accountVar+"=/work")),
		claude("own", "s2", start(accountVar+"=/own")),
		{Block: "alone", SessionID: "s3", Argv0: "-zsh"},
		{Block: "shell4", SessionID: "s4", Argv0: "-zsh"},
		claude("plain", "s4", start()),
		claude("later", "s4", start(accountVar+"=/other")),
	}
	for block, want := range map[string]string{"own": "/own", "shell": "/work", "alone": "", "shell4": ""} {
		var p Pane
		for _, q := range panes {
			if q.Block == block {
				p = q
			}
		}
		if got := accountFor(p, panes); got != want {
			t.Errorf("%s: %q, want %q", block, got, want)
		}
	}
}

func TestAConflictIsFeedback(t *testing.T) {
	f := Feedback{PR: PR{Number: 3, Branch: "fix", Base: "main"}, Conflict: true}
	if f.Empty() {
		t.Fatal("a conflict is something to fix")
	}
	if f.Count() != "conflicts with main" {
		t.Errorf("count %q", f.Count())
	}
	if msg := f.Message(""); !strings.Contains(msg, "## Conflicts\n\nThe branch conflicts with main. Rebase it on the newest main") {
		t.Errorf("message:\n%s", msg)
	}
}

func TestPlanMerge(t *testing.T) {
	pr := PR{Repo: "o/r", Number: 5, Base: "main"}
	cases := []struct {
		st      MergeState
		args    string // the gh command, or the start of the error
		warning bool
	}{
		{MergeState{Method: "SQUASH", Status: "CLEAN"}, "pr merge 5 -R o/r --squash", false},
		{MergeState{Method: "REBASE", Status: "UNSTABLE"}, "pr merge 5 -R o/r --rebase", true},
		{MergeState{Method: "MERGE", Status: "BLOCKED", AutoAllowed: true, CanAuto: true}, "pr merge 5 -R o/r --merge --auto", false},
		{MergeState{Method: "MERGE", Status: "BLOCKED"}, "error: #5 waits for required checks", false},
		{MergeState{Status: "CLEAN", AutoOn: true}, "pr merge 5 -R o/r --disable-auto", false},
		{MergeState{Status: "CLEAN", Draft: true}, "error: #5 is a draft", false},
		{MergeState{Status: "DIRTY"}, "error: #5 conflicts with main", false},
		{MergeState{Status: "BEHIND"}, "error: #5 must be up to date", false},
		{MergeState{Status: "UNKNOWN"}, "error: GitHub is still checking", false},
	}
	for _, c := range cases {
		plan, err := PlanMerge(pr, c.st)
		got := strings.Join(plan.Args, " ")
		if err != nil {
			got = "error: " + err.Error()
		}
		if !strings.HasPrefix(got, c.args) || (plan.Warn != "") != c.warning {
			t.Errorf("%+v: %q, warn %q; want %q", c.st, got, plan.Warn, c.args)
		}
		if err == nil && plan.Ask == "" {
			t.Errorf("%+v: no question", c.st)
		}
	}
}

func TestWorktreeReusesTheOneOnTheBranch(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		out, err := git(dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	run("init", "-q", "-b", "main")
	run("-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one")
	run("remote", "add", "origin", "git@github.com:o/r.git")
	other := filepath.Join(t.TempDir(), "fix")
	run("worktree", "add", "-q", "-b", "fix", other)
	list, err := worktrees(dir)
	if err != nil || len(list) != 2 || list[1].branch != "fix" || list[0].branch != "main" {
		t.Fatalf("worktrees %+v %v", list, err)
	}
	panes := []Pane{{Block: "a", SessionID: "s", Cwd: dir, remote: map[string]string{"o/r": "origin"}}}
	got, anchor, err := Worktree(PR{Repo: "O/R", Number: 4, Branch: "fix"}, panes, "s")
	if err != nil || anchor.Block != "a" {
		t.Fatalf("%v %v", anchor, err)
	}
	if want, _ := filepath.EvalSymlinks(other); got != want && got != other {
		t.Fatalf("got %s, want %s", got, other)
	}
	if _, _, err := Worktree(PR{Repo: "x/y", Number: 4, Branch: "fix"}, panes, "s"); err == nil {
		t.Fatal("no clone of x/y")
	}
}

func TestReadFindingsTakesTheLastJSONBlock(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	r := ReviewRun{Dir: "/src/my.app", Session: "abc"}
	folder := filepath.Join(config, "projects", "-src-my-app")
	if _, done, err := ReadFindings(r); done || err != nil {
		t.Fatalf("no session yet: %v %v", done, err)
	}
	os.MkdirAll(folder, 0o755)
	line := func(typ, text string) string {
		b, _ := json.Marshal(map[string]any{"type": typ, "message": map[string]any{"content": []map[string]string{{"type": "text", "text": text}}}})
		return string(b) + "\n"
	}
	path := filepath.Join(folder, "abc.jsonl")
	os.WriteFile(path, []byte(line("user", "```json\n[{\"path\":\"no\"}]\n```")+line("assistant", "Reading the diff.")), 0o600)
	if _, done, _ := ReadFindings(r); done {
		t.Fatal("not done before a block")
	}
	final := "Two problems.\n\n```json\n[{\"path\":\"a.go\",\"line\":3,\"severity\":\"high\",\"body\":\"nil map\"},{\"path\":\"b.go\",\"line\":0,\"severity\":\"low\",\"body\":\"no test\"}]\n```"
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(line("assistant", "Draft:\n```json\n[]\n```") + line("assistant", final))
	f.Close()
	got, done, err := ReadFindings(r)
	if err != nil || !done || len(got) != 2 || got[0].Path != "a.go" || got[0].Line != 3 || got[1].Severity != "low" {
		t.Fatalf("%+v %v %v", got, done, err)
	}
}

func TestCommentableLinesAreTheNewSideOfTheHunks(t *testing.T) {
	diff := `diff --git a/a.go b/a.go
index 1..2 100644
--- a/a.go
+++ b/a.go
@@ -10,4 +10,5 @@ func f() {
 ten
-old
+new
+added
 thirteen
@@ -40 +41 @@
-x
+y
diff --git a/gone.go b/gone.go
--- a/gone.go
+++ /dev/null
@@ -1 +0,0 @@
-bye`
	lines := commentable(diff)
	var got []int
	for l := range lines["a.go"] {
		got = append(got, l)
	}
	slices.Sort(got)
	if !slices.Equal(got, []int{10, 11, 12, 13, 41}) {
		t.Fatalf("a.go lines %v", got)
	}
	body := reviewBody("abc", []Finding{
		{Path: "a.go", Line: 12, Body: "in the diff"},
		{Path: "a.go", Line: 30, Body: "outside it"},
		{Body: "about the whole change"},
	}, lines)
	comments := body["comments"].([]map[string]any)
	if len(comments) != 1 || comments[0]["line"] != 12 || comments[0]["side"] != "RIGHT" || body["commit_id"] != "abc" || body["event"] != "COMMENT" {
		t.Fatalf("comments %v, body %v", comments, body)
	}
	if body["body"] != "- `a.go:30`: outside it\n- about the whole change" {
		t.Fatalf("text %q", body["body"])
	}
}

func TestReviewAgentCannotWriteOrPost(t *testing.T) {
	for _, tool := range []string{"Edit", "Write", "Bash(git push:*)", "Bash(gh:*)"} {
		if !slices.Contains(reviewTools, tool) {
			t.Errorf("the review agent may use %s", tool)
		}
	}
	p := reviewPrompt(PR{Number: 9, Title: "T", Repo: "o/r", Branch: "b", Base: "main"}, "aaa", "bbb")
	if !strings.Contains(p, "git diff aaa..bbb") || !strings.Contains(p, "json code block") {
		t.Errorf("prompt:\n%s", p)
	}
	if id := newUUID(); !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(id) {
		t.Errorf("uuid %s", id)
	}
}

func TestLeftoversAndCleanup(t *testing.T) {
	root := t.TempDir()
	clone := filepath.Join(root, "clone")
	os.MkdirAll(clone, 0o755)
	run := func(dir string, args ...string) string {
		out, err := git(dir, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	commit := func(dir, msg string) string {
		run(dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", msg)
		return run(dir, "rev-parse", "HEAD")
	}
	run(clone, "init", "-q", "-b", "main")
	commit(clone, "base")
	run(clone, "remote", "add", "origin", "https://github.com/o/r.git")
	run(clone, "branch", "plain")
	plain := run(clone, "rev-parse", "plain")
	run(clone, "branch", "extra")
	extraMerged := run(clone, "rev-parse", "extra")
	wtPath := filepath.Join(root, "wt")
	run(clone, "worktree", "add", "-q", "-b", "inwt", wtPath)
	inwt := commit(wtPath, "work")
	dirtyPath := filepath.Join(root, "dirty")
	run(clone, "worktree", "add", "-q", "-b", "dirty", dirtyPath)
	dirty := run(dirtyPath, "rev-parse", "HEAD")
	os.WriteFile(filepath.Join(dirtyPath, "notes.txt"), []byte("mine"), 0o600)
	run(clone, "checkout", "-q", "-b", "here")
	here := run(clone, "rev-parse", "HEAD")
	run(clone, "checkout", "-q", "extra")
	commit(clone, "not merged")
	run(clone, "checkout", "-q", "here")

	wtReal, _ := filepath.EvalSymlinks(wtPath)
	panes := []Pane{
		{Block: "main", Cwd: clone, remote: map[string]string{"o/r": "origin"}},
		{Block: "wt-shell", Cwd: wtReal, Argv0: "-zsh", remote: map[string]string{"o/r": "origin"}},
	}
	merged := []Merged{
		{Number: 1, Branch: "plain", Head: plain},
		{Number: 2, Branch: "extra", Head: extraMerged},
		{Number: 3, Branch: "inwt", Head: inwt},
		{Number: 4, Branch: "here", Head: here},
		{Number: 5, Branch: "dirty", Head: dirty},
		{Number: 6, Branch: "gone", Head: "abc"},
	}
	got := map[int]Leftover{}
	for _, l := range Leftovers("O/R", merged, panes) {
		got[l.PR.Number] = l
	}
	if len(got) != 5 {
		t.Fatalf("leftovers: %v", got)
	}
	if l := got[2]; l.Why != "the branch has commits that did not merge" {
		t.Errorf("extra: %q", l.Why)
	}
	if l := got[4]; !strings.Contains(l.Why, "is checked out in") {
		t.Errorf("here: %q", l.Why)
	}
	if l := got[3]; l.Why != "" || l.Worktree == "" || len(l.Panes) != 1 || l.Panes[0].Block != "wt-shell" {
		t.Errorf("inwt: %+v", l)
	}
	l3 := got[3]
	l3.Panes = nil // closing a pane needs Rex
	text, err := CleanAll([]Leftover{got[1], l3, got[5], got[2]})
	if text != "cleaned up #1, #3" || err == nil || !strings.Contains(err.Error(), "#5:") || !strings.Contains(err.Error(), "#2: the branch has commits") {
		t.Fatalf("%q %v", text, err)
	}
	branches := run(clone, "for-each-ref", "refs/heads", "--format=%(refname:short)")
	for _, b := range []string{"plain", "inwt"} {
		if slices.Contains(strings.Split(branches, "\n"), b) {
			t.Errorf("%s is still there", b)
		}
	}
	for _, b := range []string{"extra", "here", "dirty", "main"} {
		if !slices.Contains(strings.Split(branches, "\n"), b) {
			t.Errorf("%s is gone", b)
		}
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Error("the clean worktree is still there")
	}
	if b, _ := os.ReadFile(filepath.Join(dirtyPath, "notes.txt")); string(b) != "mine" {
		t.Error("the worktree with changes lost them")
	}
}

func TestParseHunkNotesReadsAgentAndUserNotes(t *testing.T) {
	// As hunk 0.25.0 prints them.
	out := []byte(`{"comments":[
	  {"commentId":"mcp:6c85","filePath":"AGENTS.md","hunkIndex":1,"side":"new","line":64,"summary":"Read the design over MCP.","author":"claude","createdAt":"2026-12-11T11:56:50.460Z"},
	  {"noteId":"user:1796990234404-1","source":"user","filePath":"AGENTS.md","hunkIndex":0,"newRange":[7,9],"body":"Link it from the roadmap.","author":"user","editable":true},
	  {"noteId":"user:2","source":"user","filePath":"old.go","oldRange":[3,3],"body":"Keep this.","author":"user"},
	  {"commentId":"mcp:empty","filePath":"x.go","side":"new","line":1,"summary":""}
	]}`)
	got := parseHunkNotes(out)
	want := []HunkNote{
		{ID: "mcp:6c85", Path: "AGENTS.md", Line: 64, Body: "Read the design over MCP.", Author: "claude"},
		{ID: "user:1796990234404-1", Path: "AGENTS.md", Line: 9, Body: "Link it from the roadmap.", Author: "user", User: true},
		{ID: "user:2", Path: "old.go", Line: 3, Old: true, Body: "Keep this.", Author: "user", User: true},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if parseHunkNotes([]byte("hunk: No active session matches repoRoot /x.")) != nil {
		t.Error("no window, no notes")
	}
}

func TestHunkWindowsOfAPullRequest(t *testing.T) {
	pr := PR{Head: "1ccbb5e", URL: "https://github.com/o/r/pull/9"}
	var s1, s2, s3 hunkSession
	s1.ID, s1.Review.Head = "range", "1ccbb5e"
	s2.ID, s2.Review.URL = "gh", "https://github.com/o/r/pull/9"
	s3.ID, s3.Review.Head = "other", "abc"
	var ids []string
	for _, s := range hunkSessionsFor(pr, []hunkSession{s1, s2, s3}) {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"range", "gh"}) {
		t.Fatalf("%v", ids)
	}
}

func TestNotesFromHunkGoToTheAgent(t *testing.T) {
	f := Feedback{PR: PR{Branch: "b", Base: "main"}, Notes: []HunkNote{{Path: "a.go", Line: 4, Body: "Rename this."}, {Path: "b.go", Line: 2, Old: true, Body: "Keep it."}}}
	if f.Empty() || f.Count() != "2 notes of yours in Hunk" {
		t.Fatalf("empty %v, count %q", f.Empty(), f.Count())
	}
	msg := f.Message("")
	if !strings.Contains(msg, "## My notes on the diff\n\n### a.go:4\nRename this.\n\n### b.go:2 (a removed line)\nKeep it.\n") {
		t.Fatalf("message:\n%s", msg)
	}
}

func TestANoteOnARemovedLineGoesInTheReviewText(t *testing.T) {
	lines := map[string]map[int]bool{"a.go": {3: true}}
	body := reviewBody("h", []Finding{{Path: "a.go", Line: 3, Body: "old side", Old: true}, {Path: "a.go", Line: 3, Body: "new side"}}, lines)
	comments := body["comments"].([]map[string]any)
	if len(comments) != 1 || comments[0]["body"] != "new side" || !strings.Contains(body["body"].(string), "old side") {
		t.Fatalf("%v", body)
	}
}

func TestTurnEnded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	os.WriteFile(path, []byte(`{"type":"assistant"}`+"\n"), 0o600)
	if turnEnded(path) {
		t.Fatal("not yet")
	}
	os.WriteFile(path, []byte(`{"type":"assistant"}`+"\n"+`{"type":"system","subtype":"turn_duration"}`+"\n"), 0o600)
	if !turnEnded(path) || turnEnded(path+".missing") {
		t.Fatal("turn_duration ends a turn")
	}
}

func TestHunkReviewPromptNamesTheWindow(t *testing.T) {
	p := hunkReviewPrompt(PR{Number: 9, Title: "T", Repo: "o/r", Branch: "b", Base: "main"}, "/w/pr-9", "aaa", "bbb")
	for _, want := range []string{"hunk skill show", "--repo /w/pr-9", "comment apply", "git diff aaa..bbb", "Do not change files"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestEnterShowsAnIssueInThePane(t *testing.T) {
	is := Issue{Repo: "o/r", Number: 6, Title: "Sort stations", URL: "https://github.com/o/r/issues/6", Author: "ann", Created: time.Now()}
	m := &model{tab: issueTab, w: 60, h: 20, th: theme{}, view: RepoView{Issues: []Issue{is}}}
	m.build()
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.issue == nil || m.issue.issue.Number != 6 {
		t.Fatal("enter did not open the issue screen")
	}
	if !strings.Contains(m.View(), "Reading it…") {
		t.Fatalf("before it is read:\n%s", m.View())
	}
	m.Update(issueReadMsg{key: is.Key(), fb: IssueFeedback{Issue: is, Body: "Sort them by distance."}})
	if v := m.View(); !strings.Contains(v, "Sort them by distance.") || !strings.Contains(v, "Issue #6") {
		t.Fatalf("after:\n%s", v)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.issue != nil {
		t.Fatal("esc did not go back")
	}
}

func TestIssueLines(t *testing.T) {
	at := time.Now().Add(-3 * time.Hour)
	fb := IssueFeedback{
		Issue:    Issue{Title: "Sort stations by distance", Comments: 3},
		Body:     "## Why\nWith more stations.\n```console\n$ tidewise stations\n```\n> a quote",
		Comments: []Comment{{Author: "bob", Body: "+1", At: at}},
	}
	var got []string
	for _, l := range issueLines(fb, 40) {
		got = append(got, fmt.Sprintf("%d %s", l.kind, l.text))
	}
	want := []string{
		fmt.Sprintf("%d Sort stations by distance", titleLine), "0 ",
		fmt.Sprintf("%d ## Why", headingLine), fmt.Sprintf("%d With more stations.", textLine),
		fmt.Sprintf("%d ```console", codeLine), fmt.Sprintf("%d $ tidewise stations", codeLine), fmt.Sprintf("%d ```", codeLine),
		fmt.Sprintf("%d > a quote", quoteLine),
		"0 ", fmt.Sprintf("%d 2 earlier comments are on GitHub.", noteLine),
		"0 ", fmt.Sprintf("%d @bob · 3h", commentLine), fmt.Sprintf("%d +1", textLine),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if l := issueLines(IssueFeedback{Issue: Issue{Title: "T"}}, 40); l[2].kind != noteLine {
		t.Fatalf("no description: %+v", l)
	}
}

func TestIssueMessageClipsWhatTheScreenShowsWhole(t *testing.T) {
	long := strings.Repeat("z", 5*bodyBytes)
	fb := IssueFeedback{Issue: Issue{Number: 1, Repo: "o/r"}, Body: long, Comments: []Comment{{Author: "x", Body: long}}}
	msg := fb.Message("")
	if strings.Count(msg, "z") != 4*bodyBytes+bodyBytes || strings.Count(msg, " …") != 2 {
		t.Fatalf("message keeps %d letters", strings.Count(msg, "z"))
	}
	var shown int
	for _, l := range issueLines(fb, 100) {
		shown += strings.Count(l.text, "z")
	}
	if shown != 2*5*bodyBytes {
		t.Fatalf("screen shows %d letters", shown)
	}
}
