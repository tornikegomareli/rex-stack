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
	// Back is a link that closes a cycle: it points up, against the order
	// of the strata, and is drawn as an arc.
	Back bool
}

// Overview is the graph at the level of modules, grouped so a screen can show
// it.
type Overview struct {
	Units []*Unit
	Links []*Link
	index map[string]int // module ID to unit
}

// maxMatched is how many links known only by names a unit keeps.
const maxMatched = 5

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
			u.Name = folderName(k)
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

// generic lists folder names that say where code is kept, not what it is.
var generic = map[string]bool{"sources": true, "source": true, "src": true, "lib": true, "libs": true,
	"classes": true, "main": true, "java": true, "kotlin": true, "swift": true, "code": true}

// folderName names a folder by its last part that is not generic:
// Packages/Features/Sources is Features.
func folderName(path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if !generic[strings.ToLower(parts[i])] {
			return parts[i]
		}
	}
	return parts[len(parts)-1]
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
	// Links known only by names are many and some are wrong: the overview
	// keeps a unit's strongest few, with at least two references each.
	matched := map[int][]*Link{}
	for _, l := range links {
		if l.Count == 0 {
			l.Count = 1 // an import with no call or type seen across it
		}
		if l.Proof == Matched {
			matched[l.From] = append(matched[l.From], l)
			continue
		}
		o.Links = append(o.Links, l)
	}
	for _, list := range matched {
		sort.Slice(list, func(i, j int) bool { return list[i].Count > list[j].Count })
		for i, l := range list {
			if i >= maxMatched || l.Count < 2 {
				break
			}
			o.Links = append(o.Links, l)
		}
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

// rank puts each unit in a stratum above everything it depends on. Links
// that close a cycle are set aside first: of each cycle, the links with the
// fewest uses, found by the greedy order of Eades, Lin and Smyth. A unit is
// marked as in a cycle only when links the compiler resolved make the cycle;
// references matched by name can be wrong, and code in one Swift module
// refers back and forth freely.
func (o *Overview) rank() {
	n := len(o.Units)
	for v, c := range components(n, o.Links, func(l *Link) bool { return l.Proof == Resolved }) {
		o.Units[v].Cycle = c
	}
	pos := greedyOrder(n, o.Links)
	out := make([][]int, n)
	for _, l := range o.Links {
		l.Back = pos[l.From] > pos[l.To]
		if !l.Back {
			out[l.From] = append(out[l.From], l.To)
		}
	}
	// Longest path to a unit that depends on nothing, in reverse order.
	order := make([]int, n)
	for v, p := range pos {
		order[p] = v
	}
	for i := n - 1; i >= 0; i-- {
		v := order[i]
		r := 0
		for _, w := range out[v] {
			r = max(r, o.Units[w].Rank+1)
		}
		o.Units[v].Rank = r
	}
}

// greedyOrder orders units so that few links, and those with the fewest
// uses, point backward: units that only depend come first, units only
// depended on last, and of the rest the one whose links out outweigh its
// links in. It returns each unit's place.
func greedyOrder(n int, links []*Link) []int {
	in, out := make([]map[int]int, n), make([]map[int]int, n)
	for i := range n {
		in[i], out[i] = map[int]int{}, map[int]int{}
	}
	for _, l := range links {
		out[l.From][l.To] += l.Count
		in[l.To][l.From] += l.Count
	}
	left := map[int]bool{}
	for i := range n {
		left[i] = true
	}
	var head, tail []int
	remove := func(v int) {
		delete(left, v)
		for w := range out[v] {
			delete(in[w], v)
		}
		for w := range in[v] {
			delete(out[w], v)
		}
	}
	sorted := func() []int {
		var vs []int
		for v := range left {
			vs = append(vs, v)
		}
		sort.Ints(vs)
		return vs
	}
	for len(left) > 0 {
		moved := true
		for moved {
			moved = false
			for _, v := range sorted() {
				if len(out[v]) == 0 {
					tail = append([]int{v}, tail...)
					remove(v)
					moved = true
				} else if len(in[v]) == 0 {
					head = append(head, v)
					remove(v)
					moved = true
				}
			}
		}
		if len(left) == 0 {
			break
		}
		best, bd := -1, 0
		for _, v := range sorted() {
			d := 0
			for _, c := range out[v] {
				d += c
			}
			for _, c := range in[v] {
				d -= c
			}
			if best < 0 || d > bd {
				best, bd = v, d
			}
		}
		head = append(head, best)
		remove(best)
	}
	pos := make([]int, n)
	for i, v := range append(head, tail...) {
		pos[v] = i
	}
	return pos
}

// components numbers the strongly connected groups of more than one unit,
// using the links keep accepts, from 1; units in no group get 0.
func components(n int, links []*Link, keep func(*Link) bool) []int {
	out := make([][]int, n)
	for _, l := range links {
		if keep(l) {
			out[l.From] = append(out[l.From], l.To)
		}
	}
	// Tarjan's algorithm.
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
	number := map[int]int{}
	result := make([]int, n)
	for v, c := range comp {
		if size[c] > 1 {
			if _, ok := number[c]; !ok {
				number[c] = len(number) + 1
			}
			result[v] = number[c]
		}
	}
	return result
}
