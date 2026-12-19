// Package anatomy reads a codebase into a graph of its parts and how they
// connect, and draws it in a Rex pane: modules, files, types and functions,
// the imports and calls between them, the data they pass, and what an agent
// changes while it works.
package anatomy

import (
	"sort"
	"strings"
)

// Kind is what a node is. A module holds files, a file holds types and
// functions, and a type holds its methods.
type Kind uint8

const (
	Module Kind = iota
	File
	Type
	Func
)

func (k Kind) String() string {
	return [...]string{"module", "file", "type", "func"}[k]
}

// Proof says how the analysis knows an edge. Resolved edges come from a
// compiler's resolution of names. Matched edges come from a name that the
// source mentions, which can be wrong when two things share a name. Observed
// edges come from a running program.
type Proof uint8

const (
	Resolved Proof = iota
	Matched
	Observed
)

func (p Proof) String() string {
	return [...]string{"resolved", "name match", "observed"}[p]
}

// Level is how much a language analyzer knows.
type Level uint8

const (
	Structural Level = iota // folders, files and their sizes
	Syntactic               // imports and declarations, references by name
	Semantic                // resolved types and calls
)

func (l Level) String() string {
	return [...]string{"structure", "syntax", "semantics"}[l]
}

// EdgeKind is how one node depends on another.
type EdgeKind uint8

const (
	Imports EdgeKind = iota
	Calls
	Uses       // a reference to a type
	Implements // a type that satisfies an interface
)

func (k EdgeKind) String() string {
	return [...]string{"imports", "calls", "uses", "implements"}[k]
}

// Role is what a node does at the edge of the program: it talks to the
// network, keeps data, draws the interface, and so on. Most nodes have none.
// A role comes from the libraries a node calls, and the call is its evidence.
type Role uint8

const (
	NoRole  Role = iota
	Entry        // execution starts here
	UI           // draws the interface or reads input
	State        // holds state the interface shows
	Network      // talks to another machine
	Decode       // turns bytes into values, or values into bytes
	Storage      // reads or writes files or a database
	Process      // starts or signals other programs
)

func (r Role) String() string {
	return [...]string{"", "entry", "interface", "state", "network", "encoding", "storage", "processes"}[r]
}

// Ref is a place in the source.
type Ref struct {
	Path string
	Line int
}

// Node is one part of the program.
type Node struct {
	ID     string
	Kind   Kind
	Name   string
	Parent string // the ID of the node that holds it
	Path   string // the file, or for a module its folder, relative to the root
	Line   int
	Lines  int    // lines of code, without blank lines
	Doc    string // the first sentence of its doc comment
	Lang   string
	// Complexity is the number of branches in a function, plus one. For a
	// file, type or module it is the sum of its functions'.
	Complexity int
	Churn      int // commits that changed it in the last year
	Exported   bool
	External   bool // a library outside the repository
	Roles      map[Role]Ref
	Children   []string
}

// Edge is a dependency of From on To. Refs are some of the places in the
// source that make it, and Count is how many there are.
type Edge struct {
	From, To string
	Kind     EdgeKind
	Proof    Proof
	Count    int
	Refs     []Ref
	// Carries names the types of the values that pass along a call, its
	// arguments and its results, when the analyzer knows them.
	Carries []string
}

// maxRefs is how many places an edge keeps as evidence.
const maxRefs = 8

// Graph is the whole program.
type Graph struct {
	Root   string
	Levels map[string]Level // the language analyzers that ran, and what each knows
	Nodes  map[string]*Node
	Edges  map[edgeKey]*Edge
	// Partial lists what the analysis could not read, such as a package with
	// errors. The graph is still drawn, without those parts.
	Partial []string
	// CoChange counts the commits of the last year that changed both of two
	// files, and Commits all the commits of the year.
	CoChange map[[2]string]int
	Commits  int
}

type edgeKey struct {
	from, to string
	kind     EdgeKind
}

func NewGraph(root string) *Graph {
	return &Graph{Root: root, Levels: map[string]Level{}, Nodes: map[string]*Node{}, Edges: map[edgeKey]*Edge{}}
}

// Add puts n in the graph and under its parent, and returns the node that has
// its ID, which is n unless one was there before.
func (g *Graph) Add(n *Node) *Node {
	if old, ok := g.Nodes[n.ID]; ok {
		return old
	}
	g.Nodes[n.ID] = n
	if p, ok := g.Nodes[n.Parent]; ok && n.Parent != "" {
		p.Children = append(p.Children, n.ID)
	}
	return n
}

// Link records one place where from depends on to. A dependency of a node on
// itself is not kept.
func (g *Graph) Link(from, to string, kind EdgeKind, proof Proof, at Ref) *Edge {
	if from == to || from == "" || to == "" {
		return nil
	}
	k := edgeKey{from, to, kind}
	e, ok := g.Edges[k]
	if !ok {
		e = &Edge{From: from, To: to, Kind: kind, Proof: proof}
		g.Edges[k] = e
	}
	// A resolved place is better evidence than a matched one.
	if proof < e.Proof {
		e.Proof = proof
	}
	e.Count++
	if len(e.Refs) < maxRefs && at.Path != "" {
		e.Refs = append(e.Refs, at)
	}
	return e
}

// Role marks a node with a role, and the place that shows it, unless it has
// the role already.
func (n *Node) Role(r Role, at Ref) {
	if n.Roles == nil {
		n.Roles = map[Role]Ref{}
	}
	if _, ok := n.Roles[r]; !ok {
		n.Roles[r] = at
	}
}

// ModuleOf is the module that holds the node.
func (g *Graph) ModuleOf(id string) *Node {
	for n := g.Nodes[id]; n != nil; n = g.Nodes[n.Parent] {
		if n.Kind == Module {
			return n
		}
	}
	return nil
}

// Ancestor is the node that holds id at depth kind, such as the file of a
// function. It is id's own node when id is of that kind.
func (g *Graph) Ancestor(id string, kind Kind) *Node {
	for n := g.Nodes[id]; n != nil; n = g.Nodes[n.Parent] {
		if n.Kind == kind {
			return n
		}
		if n.Kind < kind {
			return nil
		}
	}
	return nil
}

// Sorted lists the nodes of a kind, by ID.
func (g *Graph) Sorted(kind Kind) []*Node {
	var out []*Node
	for _, n := range g.Nodes {
		if n.Kind == kind {
			out = append(out, n)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Lift is the graph seen at one level: an edge between two functions becomes
// an edge between their modules, or files. Edges inside one node of that level
// drop out, and the rest add up. Only nodes in the repository count.
func (g *Graph) Lift(kind Kind) map[[2]string]*Edge {
	out := map[[2]string]*Edge{}
	for _, e := range g.Edges {
		a, b := g.Ancestor(e.From, kind), g.Ancestor(e.To, kind)
		if a == nil || b == nil || a == b || a.External || b.External {
			continue
		}
		k := [2]string{a.ID, b.ID}
		l, ok := out[k]
		if !ok {
			l = &Edge{From: a.ID, To: b.ID, Kind: e.Kind, Proof: e.Proof}
			out[k] = l
		}
		if e.Proof < l.Proof {
			l.Proof = e.Proof
		}
		// Imports say a module may depend on another; calls and uses say how
		// much it does.
		if e.Kind != Imports || l.Count == 0 {
			l.Count += e.Count
		}
		if e.Kind != Imports {
			l.Kind = e.Kind
		}
		for _, r := range e.Refs {
			if len(l.Refs) < maxRefs {
				l.Refs = append(l.Refs, r)
			}
		}
	}
	return out
}

// Total adds up a number over a node and all it holds.
func (g *Graph) Total(id string, of func(*Node) int) int {
	n := g.Nodes[id]
	if n == nil {
		return 0
	}
	sum := of(n)
	for _, c := range n.Children {
		sum += g.Total(c, of)
	}
	return sum
}

// firstSentence cuts a doc comment to its first sentence.
func firstSentence(doc string) string {
	doc = strings.Join(strings.Fields(doc), " ")
	if i := strings.Index(doc, ". "); i >= 0 {
		doc = doc[:i+1]
	}
	if len(doc) > 160 {
		doc = doc[:157] + "..."
	}
	return doc
}
