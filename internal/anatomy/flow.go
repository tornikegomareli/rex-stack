package anatomy

import (
	"sort"
)

// Step is one call on a path through the program.
type Step struct {
	From, To string // functions
	At       Ref    // the call
	Depth    int
	Carries  []string
	Proof    Proof
}

// Trace follows the calls from the function start, depth first, each
// function's calls in the order its source makes them, to a depth and a
// number of steps a person can follow. It is a static path: what the source
// says can happen, not a record of a run.
func Trace(g *Graph, start string, maxDepth, maxSteps int) []Step {
	calls := map[string][]*Edge{}
	for _, e := range g.Edges {
		if e.Kind != Calls {
			continue
		}
		if to := g.Nodes[e.To]; to == nil || to.Kind != Func || to.External {
			continue
		}
		calls[e.From] = append(calls[e.From], e)
	}
	for _, list := range calls {
		sort.Slice(list, func(i, j int) bool { return firstLine(list[i]) < firstLine(list[j]) })
	}
	var out []Step
	seen := map[string]bool{start: true}
	var visit func(fn string, depth int)
	visit = func(fn string, depth int) {
		if depth >= maxDepth {
			return
		}
		for _, e := range calls[fn] {
			if len(out) >= maxSteps {
				return
			}
			if seen[e.To] {
				continue
			}
			seen[e.To] = true
			var at Ref
			if len(e.Refs) > 0 {
				at = e.Refs[0]
			}
			out = append(out, Step{From: fn, To: e.To, At: at, Depth: depth, Carries: e.Carries, Proof: e.Proof})
			visit(e.To, depth+1)
		}
	}
	visit(start, 0)
	return out
}

func firstLine(e *Edge) int {
	if len(e.Refs) == 0 {
		return 1 << 30
	}
	return e.Refs[0].Line
}

// StoryStart picks the function of a unit to trace: its entry if it has
// one, or else the function whose path reaches the most other units.
func StoryStart(g *Graph, o *Overview, unit int) string {
	var cands []*Node
	for _, m := range o.Units[unit].Members {
		walk(g, m, func(n *Node) {
			if n.Kind == Func {
				cands = append(cands, n)
			}
		})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].ID < cands[j].ID })
	for _, n := range cands {
		if _, ok := n.Roles[Entry]; ok {
			return n.ID
		}
	}
	best, reach := "", -1
	for i, n := range cands {
		if i > 80 {
			break
		}
		units := map[int]bool{}
		for _, s := range Trace(g, n.ID, 6, 60) {
			units[o.UnitOf(g, s.To)] = true
		}
		// Exported functions are where callers come in.
		score := len(units) * 2
		if n.Exported {
			score++
		}
		if score > reach {
			best, reach = n.ID, score
		}
	}
	return best
}
