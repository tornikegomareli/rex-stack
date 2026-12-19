package anatomy

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// repo writes files into a new folder and returns it.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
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
	if !(byName["a"].Rank > byName["b"].Rank && byName["b"].Rank == byName["c"].Rank && byName["b"].Rank > byName["d"].Rank) {
		t.Errorf("ranks a %d b %d c %d d %d", byName["a"].Rank, byName["b"].Rank, byName["c"].Rank, byName["d"].Rank)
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
