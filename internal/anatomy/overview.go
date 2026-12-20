package anatomy

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Unit is one box of the overview: a module, or for a large repository a
// region of the modules in one folder.
type Unit struct {
	ID      string
	Name    string
	Path    string
	Members []string // the modules in it
	Lines   int
	Files   int
	Churn   int
	Complex int
	Roles   map[Role]Ref
	RoleN   map[Role]int // how many of its parts have each role
	Doc     string
	Cycle   int // units in one dependency cycle share a number above zero
	Rank    int // its stratum: 0 for units that depend on nothing
}

// Link is a dependency between two units of the overview.
type Link struct {
	From, To int // indexes into Overview.Units
	Count    int
	Proof    Proof
	Refs     []Ref
	Kinds    map[EdgeKind]int
}

// Overview is the graph at the level of modules, grouped so a screen can show
// it.
type Overview struct {
	Units []*Unit
	Links []*Link
	index map[string]int // module ID to unit
}

// maxUnits is how many boxes the overview shows before it groups modules by
// folder.
const maxUnits = 36

// NewOverview groups the modules of g into units and adds up their
// dependencies.
func NewOverview(g *Graph) *Overview {
	var mods []*Node
	for _, n := range g.Sorted(Module) {
		if !n.External && len(n.Children) > 0 {
			mods = append(mods, n)
		}
	}
	// Group by folder, from the deepest level that still fits on a screen.
	group := func(depth int) map[string][]*Node {
		out := map[string][]*Node{}
		for _, m := range mods {
			parts := strings.Split(filepath.ToSlash(m.Path), "/")
			key := m.Path
			if len(parts) > depth {
				key = strings.Join(parts[:depth], "/")
			}
			out[key] = append(out[key], m)
		}
		return out
	}
	groups := map[string][]*Node{}
	for _, m := range mods {
		groups[m.Path] = []*Node{m}
	}
	if len(mods) > maxUnits {
		for depth := 6; depth >= 1; depth-- {
			if gr := group(depth); len(gr) <= maxUnits {
				groups = gr
				break
			}
			groups = group(depth)
		}
	}
	o := &Overview{index: map[string]int{}}
	var keys []string
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		members := groups[k]
		u := &Unit{ID: "u:" + k, Path: k, Roles: map[Role]Ref{}, RoleN: map[Role]int{}}
		if len(members) == 1 {
			m := members[0]
			u.ID, u.Name, u.Doc = m.ID, m.Name, m.Doc
		} else {
			u.Name = filepath.Base(k)
			if k == "." {
				u.Name = filepath.Base(g.Root)
			}
		}
		for _, m := range members {
			u.Members = append(u.Members, m.ID)
			o.index[m.ID] = len(o.Units)
			walk(g, m.ID, func(n *Node) {
				switch n.Kind {
				case File:
					u.Lines += n.Lines
					u.Files++
					u.Churn += n.Churn
				case Func:
					u.Complex += n.Complexity
				}
				for r, at := range n.Roles {
					if _, ok := u.Roles[r]; !ok {
						u.Roles[r] = at
					}
					u.RoleN[r]++
				}
			})
		}
		o.Units = append(o.Units, u)
	}
	// Two units with one name show their folders instead.
	names := map[string]int{}
	for _, u := range o.Units {
		names[u.Name]++
	}
	for _, u := range o.Units {
		if names[u.Name] > 1 {
			u.Name = u.Path
		}
	}
	o.linkUnits(g)
	o.rank()
	return o
}

// roleList lists the roles of a unit but entry, the role most of its parts
// have first.
func (u *Unit) roleList() []Role {
	var out []Role
	for _, r := range roleOrder {
		if r != Entry && u.RoleN[r] > 0 {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return u.RoleN[out[i]] > u.RoleN[out[j]] })
	return out
}

// UnitOf is the unit that holds a node, or -1.
func (o *Overview) UnitOf(g *Graph, id string) int {
	for n := g.Nodes[id]; n != nil; n = g.Nodes[n.Parent] {
		if i, ok := o.index[n.ID]; ok {
			return i
		}
		if n.Parent == "" {
			break
		}
	}
	return -1
}

// Inside is the overview of what one node holds: the files of a module, or
// the types and functions of a file, with the links between them.
func Inside(g *Graph, parent string) *Overview {
	p := g.Nodes[parent]
	if p == nil {
		return &Overview{index: map[string]int{}}
	}
	return Group(g, p.Children)
}

// Group is the overview of the nodes ids, such as the modules of one folder.
func Group(g *Graph, ids []string) *Overview {
	o := &Overview{index: map[string]int{}}
	kids := append([]string(nil), ids...)
	sort.Strings(kids)
	for _, id := range kids {
		n := g.Nodes[id]
		u := &Unit{ID: n.ID, Name: n.Name, Path: n.Path, Doc: n.Doc, Members: []string{n.ID}, Roles: map[Role]Ref{}, RoleN: map[Role]int{}}
		if n.Kind != File {
			u.Path = fmt.Sprintf("%s:%d", n.Path, n.Line)
		}
		walk(g, n.ID, func(m *Node) {
			switch m.Kind {
			case File:
				u.Lines += m.Lines
				u.Files++
				u.Churn += m.Churn
			case Func:
				u.Complex += m.Complexity
			}
			for r, at := range m.Roles {
				if _, ok := u.Roles[r]; !ok {
					u.Roles[r] = at
				}
				u.RoleN[r]++
			}
		})
		if n.Kind != File {
			// A type's lines include its methods'.
			u.Lines = g.Total(n.ID, func(m *Node) int { return m.Lines })
		}
		o.index[n.ID] = len(o.Units)
		o.Units = append(o.Units, u)
	}
	o.linkUnits(g)
	o.rank()
	return o
}

// linkUnits adds up the edges of the graph between the units.
func (o *Overview) linkUnits(g *Graph) {
	links := map[[2]int]*Link{}
	for _, e := range g.Edges {
		a, b := o.UnitOf(g, e.From), o.UnitOf(g, e.To)
		if a < 0 || b < 0 || a == b {
			continue
		}
		l := links[[2]int{a, b}]
		if l == nil {
			l = &Link{From: a, To: b, Proof: e.Proof, Kinds: map[EdgeKind]int{}}
			links[[2]int{a, b}] = l
		}
		if e.Proof < l.Proof {
			l.Proof = e.Proof
		}
		l.Kinds[e.Kind] += e.Count
		if e.Kind != Imports {
			l.Count += e.Count
		}
		for _, r := range e.Refs {
			if len(l.Refs) < maxRefs {
				l.Refs = append(l.Refs, r)
			}
		}
	}
	for _, l := range links {
		if l.Count == 0 {
			l.Count = 1 // an import with no call or type seen across it
		}
		o.Links = append(o.Links, l)
	}
	sort.Slice(o.Links, func(i, j int) bool {
		if o.Links[i].From != o.Links[j].From {
			return o.Links[i].From < o.Links[j].From
		}
		return o.Links[i].To < o.Links[j].To
	})
}

func walk(g *Graph, id string, fn func(*Node)) {
	n := g.Nodes[id]
	if n == nil {
		return
	}
	fn(n)
	for _, c := range n.Children {
		walk(g, c, fn)
	}
}

// rank finds the dependency cycles, and puts each unit in a stratum above
// everything it depends on. The units of a cycle share a stratum.
func (o *Overview) rank() {
	n := len(o.Units)
	out := make([][]int, n)
	for _, l := range o.Links {
		out[l.From] = append(out[l.From], l.To)
	}
	// Tarjan's strongly connected components.
	index, low, comp := make([]int, n), make([]int, n), make([]int, n)
	for i := range index {
		index[i], comp[i] = -1, -1
	}
	var stack []int
	on := make([]bool, n)
	next, comps := 0, 0
	var visit func(v int)
	visit = func(v int) {
		index[v], low[v] = next, next
		next++
		stack = append(stack, v)
		on[v] = true
		for _, w := range out[v] {
			if index[w] < 0 {
				visit(w)
				low[v] = min(low[v], low[w])
			} else if on[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				comp[w] = comps
				if w == v {
					break
				}
			}
			comps++
		}
	}
	for v := range n {
		if index[v] < 0 {
			visit(v)
		}
	}
	size := make([]int, comps)
	for _, c := range comp {
		size[c]++
	}
	cycle := 0
	cycleOf := map[int]int{}
	for v, c := range comp {
		if size[c] > 1 {
			if _, ok := cycleOf[c]; !ok {
				cycle++
				cycleOf[c] = cycle
			}
			o.Units[v].Cycle = cycleOf[c]
		}
	}
	// Tarjan numbers components in reverse order of their dependencies, so
	// a component's dependencies come first.
	rank := make([]int, comps)
	for c := range comps {
		for v := range n {
			if comp[v] != c {
				continue
			}
			for _, w := range out[v] {
				if comp[w] != c {
					rank[c] = max(rank[c], rank[comp[w]]+1)
				}
			}
		}
	}
	for v := range n {
		o.Units[v].Rank = rank[comp[v]]
	}
}
