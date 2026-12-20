package anatomy

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repo writes files into a new folder and returns it.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func edge(g *Graph, from, to string, kind EdgeKind) *Edge {
	return g.Edges[edgeKey{from, to, kind}]
}

func TestGoCallsAndRoles(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	dir := repo(t, map[string]string{
		"go.mod": "module example.com/app\n\ngo 1.22\n",
		"main.go": `package main

import "example.com/app/store"

func main() { store.Save(store.Item{}) }
`,
		"store/store.go": `// Package store keeps items on disk.
package store

import (
	"encoding/json"
	"os"
)

// Item is one thing kept.
type Item struct{ Name string }

// Save writes an item.
func Save(i Item) error {
	data, _ := json.Marshal(i)
	return os.WriteFile("item.json", data, 0o644)
}
`,
	})
	g, err := Analyze(dir)
	if err != nil {
		t.Fatal(err)
	}
	if g.Levels["Go"] != Semantic {
		t.Fatalf("levels %v, partial %v", g.Levels, g.Partial)
	}
	e := edge(g, "fn:example.com/app.main", "fn:example.com/app/store.Save", Calls)
	if e == nil || e.Proof != Resolved || len(e.Refs) == 0 || e.Refs[0].Path != "main.go" {
		t.Fatalf("call main -> Save: %+v", e)
	}
	if len(e.Carries) != 1 || e.Carries[0] != "→ Item" {
		t.Errorf("carries %v", e.Carries)
	}
	if edge(g, "m:.", "m:store", Imports) == nil {
		t.Error("no import of store")
	}
	save := g.Nodes["fn:example.com/app/store.Save"]
	if _, ok := save.Roles[Storage]; !ok {
		t.Errorf("Save roles %v", save.Roles)
	}
	if _, ok := save.Roles[Decode]; !ok {
		t.Errorf("Save roles %v", save.Roles)
	}
	if _, ok := g.Nodes["fn:example.com/app.main"].Roles[Entry]; !ok {
		t.Error("main is not an entry")
	}
	if g.Nodes["m:store"].Doc != "Package store keeps items on disk." {
		t.Errorf("doc %q", g.Nodes["m:store"].Doc)
	}
}

// A pane that Rex starts without a shell has a short PATH, with no go on it.
func TestGoWithAShortPath(t *testing.T) {
	if !slices.ContainsFunc(goDirs, func(d string) bool {
		_, err := os.Stat(filepath.Join(d, "go"))
		return err == nil
	}) {
		t.Skip("go is not in a usual place")
	}
	dir := repo(t, map[string]string{
		"go.mod":  "module example.com/app\n\ngo 1.22\n",
		"main.go": "package main\n\nfunc main() { run() }\n\nfunc run() {}\n",
	})
	t.Setenv("PATH", "/usr/bin:/bin")
	g, err := Analyze(dir)
	if err != nil {
		t.Fatal(err)
	}
	if edge(g, "fn:example.com/app.main", "fn:example.com/app.run", Calls) == nil {
		t.Fatalf("no call main -> run, partial %v", g.Partial)
	}
}

func TestSwiftByName(t *testing.T) {
	dir := repo(t, map[string]string{
		"App/LoginView.swift": `import SwiftUI

struct LoginView: View {
    @State var model = LoginModel()
    var body: some View {
        Button("Log in") { model.logIn() }
    }
}
`,
		"App/LoginModel.swift": `import Foundation

@Observable
final class LoginModel {
    // Sends the name and the password. "{" in a string is not a brace.
    func logIn() {
        let url = URL(string: "https://example.com/{x}")!
        URLSession.shared.dataTask(with: url) { data, _, _ in
            _ = try? JSONDecoder().decode(Session.self, from: data!)
        }.resume()
    }
}

struct Session: Decodable { let token: String }
`,
	})
	g, err := Analyze(dir)
	if err != nil {
		t.Fatal(err)
	}
	view, model := "t:App/LoginView.swift:LoginView", "t:App/LoginModel.swift:LoginModel"
	if g.Nodes[view] == nil || g.Nodes[model] == nil {
		t.Fatalf("types missing: %v", keys(g))
	}
	if e := edge(g, view, model, Uses); e == nil || e.Proof != Matched {
		t.Errorf("view uses model: %+v", e)
	}
	logIn := g.Nodes["fn:App/LoginModel.swift:LoginModel.logIn"]
	if logIn == nil {
		t.Fatalf("logIn missing: %v", keys(g))
	}
	if logIn.Parent != model {
		t.Errorf("logIn parent %q", logIn.Parent)
	}
	for _, r := range []Role{Network, Decode} {
		if _, ok := logIn.Roles[r]; !ok {
			t.Errorf("logIn lacks %v: %v", r, logIn.Roles)
		}
	}
	if _, ok := g.Nodes[view].Roles[UI]; !ok {
		t.Errorf("view roles %v", g.Nodes[view].Roles)
	}
	if e := edge(g, "t:App/LoginView.swift:LoginView.body", "fn:App/LoginModel.swift:LoginModel.logIn", Calls); e == nil {
		// body is a var, not a func; the call is in the type.
		if e := edge(g, view, "fn:App/LoginModel.swift:LoginModel.logIn", Calls); e == nil {
			t.Errorf("no call to logIn")
		}
	}
}

func TestScriptImports(t *testing.T) {
	dir := repo(t, map[string]string{
		"src/app.ts":       "import { load } from './data/load'\nexport function main() { load() }\n",
		"src/data/load.ts": "export async function load() { return JSON.parse(await (await fetch('/x')).text()) }\n",
		"py/main.py":       "from .util import helper\n\nif __name__ == \"__main__\":\n    helper()\n",
		"py/util.py":       "import requests\n\ndef helper():\n    return requests.get('x')\n",
		"src/app.test.ts":  "import { main } from './app'\n",
	})
	g, err := Analyze(dir)
	if err != nil {
		t.Fatal(err)
	}
	if edge(g, "f:src/app.ts", "f:src/data/load.ts", Imports) == nil {
		t.Error("ts import not resolved")
	}
	if edge(g, "f:py/main.py", "f:py/util.py", Imports) == nil {
		t.Error("python import not resolved")
	}
	if g.Nodes["f:src/app.test.ts"] != nil {
		t.Error("test file analyzed")
	}
	if _, ok := g.Nodes["fn:src/data/load.ts:load"].Roles[Network]; !ok {
		t.Error("load is not network")
	}
	if _, ok := g.Nodes["f:py/main.py"].Roles[Entry]; !ok {
		t.Errorf("main.py roles %v", g.Nodes["f:py/main.py"].Roles)
	}
}

func TestOverviewCycleAndRanks(t *testing.T) {
	g := NewGraph("/x")
	for _, m := range []string{"a", "b", "c", "d"} {
		g.Add(&Node{ID: "m:" + m, Kind: Module, Name: m, Path: m})
		g.Add(&Node{ID: "f:" + m, Kind: File, Name: m, Parent: "m:" + m, Path: m + "/x.go", Lines: 10})
	}
	g.Link("f:a", "f:b", Calls, Resolved, Ref{"a/x.go", 1})
	g.Link("f:b", "f:c", Calls, Resolved, Ref{"b/x.go", 1})
	g.Link("f:c", "f:b", Calls, Resolved, Ref{"c/x.go", 1})
	g.Link("f:b", "f:d", Calls, Resolved, Ref{"b/x.go", 2})
	o := NewOverview(g)
	byName := map[string]*Unit{}
	for _, u := range o.Units {
		byName[u.Name] = u
	}
	if byName["b"].Cycle == 0 || byName["b"].Cycle != byName["c"].Cycle || byName["a"].Cycle != 0 {
		t.Errorf("cycles: a %d b %d c %d", byName["a"].Cycle, byName["b"].Cycle, byName["c"].Cycle)
	}
	// The cycle becomes a chain with one link pointing back up.
	if !(byName["a"].Rank > byName["b"].Rank && byName["b"].Rank > byName["d"].Rank) {
		t.Errorf("ranks a %d b %d c %d d %d", byName["a"].Rank, byName["b"].Rank, byName["c"].Rank, byName["d"].Rank)
	}
	back := 0
	for _, lk := range o.Links {
		if lk.Back {
			back++
			if o.Units[lk.From].Rank >= o.Units[lk.To].Rank {
				t.Errorf("a back link %s -> %s does not point up", o.Units[lk.From].Name, o.Units[lk.To].Name)
			}
		} else if o.Units[lk.From].Rank <= o.Units[lk.To].Rank {
			t.Errorf("link %s -> %s does not point down", o.Units[lk.From].Name, o.Units[lk.To].Name)
		}
	}
	if back != 1 {
		t.Errorf("%d back links, want 1", back)
	}
	l := NewLayout(o, 2000, 1000, 20)
	for i := range o.Units {
		for j := i + 1; j < len(o.Units); j++ {
			a, b := l.Boxes[i], l.Boxes[j]
			if a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H {
				t.Errorf("boxes %d and %d overlap", i, j)
			}
		}
	}
}

func keys(g *Graph) []string {
	var out []string
	for k := range g.Nodes {
		out = append(out, k)
	}
	return out
}

func TestTraceFollowsSourceOrder(t *testing.T) {
	g := NewGraph("/x")
	g.Add(&Node{ID: "m:a", Kind: Module, Name: "a", Path: "a"})
	g.Add(&Node{ID: "f:a", Kind: File, Name: "a.go", Parent: "m:a", Path: "a/a.go"})
	for _, f := range []string{"main", "load", "parse", "save"} {
		g.Add(&Node{ID: "fn:" + f, Kind: Func, Name: f, Parent: "f:a", Path: "a/a.go"})
	}
	g.Link("fn:main", "fn:save", Calls, Resolved, Ref{"a/a.go", 20})
	g.Link("fn:main", "fn:load", Calls, Resolved, Ref{"a/a.go", 10})
	g.Link("fn:load", "fn:parse", Calls, Resolved, Ref{"a/a.go", 30})
	g.Link("fn:parse", "fn:main", Calls, Resolved, Ref{"a/a.go", 40}) // back to the start: not followed
	steps := Trace(g, "fn:main", 5, 10)
	var got []string
	for _, s := range steps {
		got = append(got, s.To)
	}
	want := []string{"fn:load", "fn:parse", "fn:save"}
	if len(got) != len(want) {
		t.Fatalf("steps %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("steps %v, want %v", got, want)
		}
	}
	if steps[1].Depth != 1 || steps[2].Depth != 0 {
		t.Errorf("depths %d %d", steps[1].Depth, steps[2].Depth)
	}
}

func TestFindingsShowACycleWithEvidence(t *testing.T) {
	g := NewGraph("/x")
	for _, m := range []string{"a", "b"} {
		g.Add(&Node{ID: "m:" + m, Kind: Module, Name: m, Path: m})
		g.Add(&Node{ID: "f:" + m, Kind: File, Name: m, Parent: "m:" + m, Path: m + "/x.go", Lines: 10})
	}
	g.Link("f:a", "f:b", Calls, Resolved, Ref{"a/x.go", 3})
	g.Link("f:b", "f:a", Calls, Resolved, Ref{"b/x.go", 4})
	fs := Findings(g, NewOverview(g))
	if len(fs) == 0 || fs[0].Kind != "cycle" || len(fs[0].Units) != 2 || fs[0].At.Path == "" {
		t.Fatalf("findings %+v", fs)
	}
}

func TestInsideAFile(t *testing.T) {
	g := NewGraph("/x")
	g.Add(&Node{ID: "m:a", Kind: Module, Name: "a", Path: "a"})
	g.Add(&Node{ID: "f:a", Kind: File, Name: "a.go", Parent: "m:a", Path: "a/a.go", Lines: 50})
	g.Add(&Node{ID: "t:T", Kind: Type, Name: "T", Parent: "f:a", Path: "a/a.go", Line: 3, Lines: 4})
	g.Add(&Node{ID: "fn:T.run", Kind: Func, Name: "T.run", Parent: "t:T", Path: "a/a.go", Line: 9, Lines: 10})
	g.Add(&Node{ID: "fn:main", Kind: Func, Name: "main", Parent: "f:a", Path: "a/a.go", Line: 20, Lines: 5})
	g.Link("fn:main", "fn:T.run", Calls, Resolved, Ref{"a/a.go", 21})
	o := Inside(g, "f:a")
	if len(o.Units) != 2 || len(o.Links) != 1 {
		t.Fatalf("units %d links %d", len(o.Units), len(o.Links))
	}
	lk := o.Links[0]
	if o.Units[lk.From].ID != "fn:main" || o.Units[lk.To].ID != "t:T" {
		t.Errorf("link %s -> %s", o.Units[lk.From].ID, o.Units[lk.To].ID)
	}
	if o.Units[o.index["t:T"]].Lines != 14 {
		t.Errorf("type lines %d, want its own and its method's", o.Units[o.index["t:T"]].Lines)
	}
}

func TestSearchRanksPrefixFirst(t *testing.T) {
	g := NewGraph("/x")
	g.Add(&Node{ID: "fn:load", Kind: Func, Name: "load"})
	g.Add(&Node{ID: "fn:reload", Kind: Func, Name: "reload"})
	g.Add(&Node{ID: "fn:lsod", Kind: Func, Name: "list_of_docs"})
	hits := search(g, "lo")
	if len(hits) != 3 || hits[0].n.ID != "fn:load" || hits[1].n.ID != "fn:reload" {
		var ids []string
		for _, h := range hits {
			ids = append(ids, h.n.ID)
		}
		t.Fatalf("hits %v", ids)
	}
}

func TestNarrowStrataWrap(t *testing.T) {
	g := NewGraph("/x")
	g.Add(&Node{ID: "m:top", Kind: Module, Name: "top", Path: "top"})
	g.Add(&Node{ID: "f:top", Kind: File, Name: "top", Parent: "m:top", Path: "top/x.go", Lines: 10})
	for i := range 8 {
		m := string(rune('a' + i))
		g.Add(&Node{ID: "m:" + m, Kind: Module, Name: m, Path: m})
		g.Add(&Node{ID: "f:" + m, Kind: File, Name: m, Parent: "m:" + m, Path: m + "/x.go", Lines: 100})
		g.Link("f:top", "f:"+m, Calls, Resolved, Ref{"top/x.go", i + 1})
	}
	o := NewOverview(g)
	l := NewLayout(o, 600, 2000, 20) // room for about four boxes a row
	rows := map[float64]bool{}
	for i, u := range o.Units {
		if u.Name != "top" {
			rows[l.Boxes[i].Y] = true
		}
		b := l.Boxes[i]
		if b.X < 0 || b.X+b.W > 600 {
			t.Errorf("%s is outside the width: %+v", u.Name, b)
		}
	}
	if len(rows) < 2 {
		t.Errorf("the stratum did not wrap: rows %v", rows)
	}
}

func TestCacheGivesTheSameGraph(t *testing.T) {
	dir := repo(t, map[string]string{
		"src/a.ts": "import { b } from './b'\nexport function a() { b() }\n",
		"src/b.ts": "export function b() { return fetch('/x') }\n",
	})
	first, err := Analyze(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cacheFile(first.Root)); err != nil {
		t.Fatalf("no cache: %v", err)
	}
	second, _ := Analyze(dir)
	if len(second.Nodes) != len(first.Nodes) || len(second.Edges) != len(first.Edges) {
		t.Fatalf("nodes %d/%d edges %d/%d", len(second.Nodes), len(first.Nodes), len(second.Edges), len(first.Edges))
	}
	if edge(second, "f:src/a.ts", "f:src/b.ts", Imports) == nil {
		t.Error("the import is lost")
	}
	// A change to a file makes a new reading.
	os.WriteFile(filepath.Join(dir, "src/b.ts"), []byte("export function b() {}\n"), 0o644)
	third, _ := Analyze(dir)
	if _, ok := third.Nodes["fn:src/b.ts:b"].Roles[Network]; ok {
		t.Error("the cache hid a change")
	}
}

func TestFindPrefersModulesAndRefusesScatteredLetters(t *testing.T) {
	g := NewGraph("/x")
	g.Add(&Node{ID: "m:internal/rex", Kind: Module, Name: "rex", Path: "internal/rex"})
	g.Add(&Node{ID: "m:cmd/rexstack", Kind: Module, Name: "rexstack", Path: "cmd/rexstack"})
	g.Add(&Node{ID: "f:internal/rex/rex.go", Kind: File, Name: "rex.go", Parent: "m:internal/rex", Path: "internal/rex/rex.go"})
	g.Add(&Node{ID: "fn:where", Kind: Func, Name: "HunkNote.where", Parent: "f:internal/rex/rex.go", Path: "internal/rex/rex.go"})
	v := &view{g: g}
	cases := map[string]string{"rex": "m:internal/rex", "internal/rex": "m:internal/rex", "rex.go": "f:internal/rex/rex.go", "where": "fn:where"}
	for q, want := range cases {
		if n := v.find(q); n == nil || n.ID != want {
			t.Errorf("find(%q) = %v, want %s", q, n, want)
		}
	}
	if n := v.find("nothere"); n != nil {
		t.Errorf("find(nothere) = %s", n.ID)
	}
}

func TestHistoryReplaysModulesAndImports(t *testing.T) {
	dir := repo(t, map[string]string{
		"go.mod":  "module example.com/app\n\ngo 1.22\n",
		"main.go": "package main\n\nfunc main() {}\n",
	})
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "start")
	os.MkdirAll(filepath.Join(dir, "store"), 0o755)
	os.WriteFile(filepath.Join(dir, "store", "store.go"), []byte("package store\n\nfunc Save() {}\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nimport \"example.com/app/store\"\n\nfunc main() { store.Save() }\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "add the store")
	h, err := History(dir, 16)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 {
		t.Fatalf("%d snapshots", len(h))
	}
	if len(h[0].Lines) != 1 || len(h[0].Links) != 0 {
		t.Errorf("first: lines %v links %v", h[0].Lines, h[0].Links)
	}
	if !h[1].Links[[2]string{"m:.", "m:store"}] || h[1].Subject != "add the store" {
		t.Errorf("second: links %v subject %q", h[1].Links, h[1].Subject)
	}
}

func TestSwiftImportsResolveToTargets(t *testing.T) {
	dir := repo(t, map[string]string{
		"Package.swift":                         "// swift-tools-version: 5.9\n",
		"Sources/DesignSystem/Button.swift":     "public struct PrimaryButton {}\n",
		"Sources/DesignSystem/Theme/Tint.swift": "public enum Tint {}\n",
		"App/Root.swift":                        "import SwiftUI\nimport DesignSystem\n\nstruct Root {}\n",
	})
	g, err := Analyze(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := edge(g, "f:App/Root.swift", "f:Sources/DesignSystem/Button.swift", Imports)
	if e == nil || e.Proof != Resolved {
		t.Fatalf("import DesignSystem: %+v", e)
	}
	for k := range g.Edges {
		if k.from == "f:App/Root.swift" && strings.Contains(k.to, "SwiftUI") {
			t.Errorf("a system module resolved: %v", k)
		}
	}
}

func TestNoCodeSaysWhatIsThere(t *testing.T) {
	got := noCode("tools", []string{"a.sh", "b/c.sh", "x.lua", "README.md", "LICENSE"})
	for _, want := range []string{"tools", "Go", "Swift", "2 .sh", "1 .lua", "1 .md"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q has no %q", got, want)
		}
	}
	if got := noCode("empty", nil); !strings.Contains(got, "no files") {
		t.Errorf("empty folder: %q", got)
	}
}
