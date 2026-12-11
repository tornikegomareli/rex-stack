package prs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
		"https://example.com/group/sub/project.git":     "sub/project",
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

func TestCommandStartsWithTheAccount(t *testing.T) {
	got := (Target{Account: "/Users/me/.claude-work"}).command("/f.md")
	if want := `CLAUDE_SECURESTORAGE_CONFIG_DIR='/Users/me/.claude-work' claude "$(cat '/f.md')"`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestAccountComesFromThePaneOrItsSession(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	os.MkdirAll(filepath.Join(state, "rex-stack"), 0o700)
	os.WriteFile(filepath.Join(state, "rex-stack", "resume.json"), []byte(`{"panes":{"agent":{"account":"/work"},"own":{"account":"/own"}}}`), 0o600)
	panes := []Pane{
		{Block: "shell", SessionID: "s1"},
		{Block: "agent", SessionID: "s1"},
		{Block: "own", SessionID: "s2"},
		{Block: "alone", SessionID: "s3"},
	}
	for block, want := range map[string]string{"own": "/own", "shell": "/work", "alone": ""} {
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
