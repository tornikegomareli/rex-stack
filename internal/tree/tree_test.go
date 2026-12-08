package tree

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// mkfiles makes files under dir. A name that ends with a slash is a folder.
func mkfiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(dir, n)
		if strings.HasSuffix(n, "/") {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(n+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// files lists the file paths of a tree, relative to its top.
func files(n *Node, top string) []string {
	var out []string
	for _, k := range n.Kids {
		if k.Dir {
			out = append(out, files(k, top)...)
		} else {
			rel, _ := filepath.Rel(top, k.Path)
			out = append(out, rel)
		}
	}
	return out
}

func TestFilterMatchesNamesWithTheLastWord(t *testing.T) {
	root := t.TempDir()
	list := []string{"internal/diffview/diff.go", "internal/diffview/view.go", "internal/tree/view.go", "README.md"}
	mkfiles(t, root, list...)
	cases := map[string][]string{
		"view":          {"internal/diffview/view.go", "internal/tree/view.go"},
		"diffview view": {"internal/diffview/view.go"},
		"tree/":         {"internal/tree/view.go"},
		"READ":          {"README.md"},
		"nothing":       nil,
	}
	for query, want := range cases {
		top, count := filtered(root, list, query)
		got := files(top, root)
		if strings.Join(got, ",") != strings.Join(want, ",") || count != len(want) {
			t.Errorf("filter %q: got %v (%d), want %v", query, got, count, want)
		}
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]entry{
		"??": {mark: untracked},
		"!!": {mark: ignored},
		" M": {mark: unstaged, change: 'M'},
		"M ": {mark: staged, change: 'M'},
		"A ": {mark: staged, change: 'A'},
		"AM": {mark: unstaged, change: 'A'},
		" D": {mark: unstaged, change: 'D'},
		"UU": {mark: conflict},
		"AA": {mark: conflict},
	}
	for xy, want := range cases {
		if got := classify(xy[0], xy[1]); got != want {
			t.Errorf("classify(%q) = %+v, want %+v", xy, got, want)
		}
	}
}

func TestLoadGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	mkfiles(t, root, "a/tracked.go", "b.txt", ".gitignore")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"add", "."},
		{"-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "first"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	os.WriteFile(filepath.Join(root, ".gitignore"), []byte("build/\n"), 0o644)
	mkfiles(t, root, "new/one.go", "build/out.bin")
	os.WriteFile(filepath.Join(root, "a/tracked.go"), []byte("changed\n"), 0o644)

	g := loadGit(root)
	if g.Top != root || g.Branch != "main" {
		t.Fatalf("top %q branch %q", g.Top, g.Branch)
	}
	check := func(rel string, dir bool, want mark, wantInside bool) {
		t.Helper()
		e, inside := g.of(filepath.Join(root, rel), dir)
		if e.mark != want || inside != wantInside {
			t.Errorf("%s: mark %d inside %v, want %d %v", rel, e.mark, inside, want, wantInside)
		}
	}
	check("a/tracked.go", false, unstaged, false)
	check("a", true, unstaged, true)
	check("b.txt", false, clean, false)
	check("new/one.go", false, untracked, false) // inside an untracked folder
	check("build/out.bin", false, ignored, false)
	if !g.ignored(filepath.Join(root, "build"), true) {
		t.Error("build should be ignored")
	}
}

func TestIndentMarkers(t *testing.T) {
	root := t.TempDir()
	mkfiles(t, root, "a/x/deep.go", "a/one.go", "a/two.go", "b.go", ".hidden")
	m := &model{root: newRoot(root), git: &gitState{}}
	m.root.load()
	m.shown = m.root
	m.root.find(filepath.Join(root, "a/x/deep.go"))
	m.flatten()
	var got []string
	for _, r := range m.rows {
		got = append(got, r.prefix+r.n.Name)
	}
	want := []string{"a", "│ x", "│ └ deep.go", "│ one.go", "└ two.go", "b.go"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	m.hidden = true
	m.flatten()
	shown := false
	for _, r := range m.rows {
		shown = shown || r.n.Name == ".hidden"
	}
	if !shown {
		t.Error("H should show .hidden")
	}
}

func TestLineEdit(t *testing.T) {
	var l line
	l.set("internal/tree/")
	type_ := func(s string) { l.edit(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}) }
	type_("new.go")
	if l.String() != "internal/tree/new.go" {
		t.Fatalf("got %q", l.String())
	}
	l.edit(tea.KeyMsg{Type: tea.KeyCtrlW})
	if l.String() != "internal/tree/" {
		t.Fatalf("ctrl+w: got %q", l.String())
	}
	l.edit(tea.KeyMsg{Type: tea.KeyCtrlW})
	if l.String() != "internal/" {
		t.Fatalf("second ctrl+w: got %q", l.String())
	}
	l.edit(tea.KeyMsg{Type: tea.KeyHome})
	type_("x")
	l.edit(tea.KeyMsg{Type: tea.KeyBackspace})
	if l.String() != "internal/" || l.pos != 0 {
		t.Fatalf("home, x, backspace: got %q at %d", l.String(), l.pos)
	}
}

func TestOps(t *testing.T) {
	root := t.TempDir()
	if err := create(filepath.Join(root, "a/b/c.go"), false); err != nil {
		t.Fatal(err)
	}
	if err := create(filepath.Join(root, "a/b/c.go"), false); err == nil {
		t.Error("create should refuse a file that exists")
	}
	if err := create(filepath.Join(root, "d"), true); err != nil {
		t.Fatal(err)
	}
	if err := copyPath(filepath.Join(root, "a"), filepath.Join(root, "d/a")); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(root, "d/a/b/c.go")) {
		t.Error("copy did not copy the folder")
	}
	if err := move(filepath.Join(root, "a/b/c.go"), filepath.Join(root, "d/a/b/c.go")); err == nil {
		t.Error("move should refuse to replace a file")
	}
	if err := move(filepath.Join(root, "a/b/c.go"), filepath.Join(root, "e/c.go")); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(root, "a/b/c.go")) || !exists(filepath.Join(root, "e/c.go")) {
		t.Error("move did not move the file")
	}
}
