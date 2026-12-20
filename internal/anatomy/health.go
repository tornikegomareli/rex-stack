package anatomy

import (
	"fmt"
	"sort"
	"strings"
)

// Finding is something about the architecture worth a look, with the parts
// it is about and a place in the source that shows it. Findings state facts
// the analysis can show; none is a score.
type Finding struct {
	Kind   string // cycle, hub, large, complex, hotspot, unused, together
	Title  string
	Detail string
	Units  []int
	Links  []int
	At     Ref
	Weight float64 // for the order of the list
}

// Findings looks for cycles, hubs, large modules, complex functions,
// hotspots, functions nothing calls, and files that change together with no
// link between them.
func Findings(g *Graph, o *Overview) []Finding {
	var out []Finding
	// Cycles.
	cycles := map[int][]int{}
	for i, u := range o.Units {
		if u.Cycle > 0 {
			cycles[u.Cycle] = append(cycles[u.Cycle], i)
		}
	}
	for _, units := range cycles {
		var names []string
		var links []int
		var at Ref
		for _, u := range units {
			names = append(names, o.Units[u].Name)
		}
		for li, lk := range o.Links {
			if o.Units[lk.From].Cycle == o.Units[units[0]].Cycle && o.Units[lk.To].Cycle == o.Units[units[0]].Cycle {
				links = append(links, li)
				if at.Path == "" && len(lk.Refs) > 0 {
					at = lk.Refs[0]
				}
			}
		}
		detail := "These modules depend on each other, so none of them can change, build or be tested alone."
		for _, u := range units {
			if len(o.Units[u].Members) > 1 {
				detail = "Modules in these folders depend on modules in the others, both ways, so the folders cannot be understood or moved apart."
			}
		}
		out = append(out, Finding{Kind: "cycle", Title: "Cycle: " + strings.Join(names, " ⇄ "),
			Detail: detail,
			Units:  units, Links: links, At: at, Weight: 100 + float64(len(units))})
	}
	// Links against the strata: a lower module that reaches up into one
	// that depends on it, outside a known cycle. Only resolved links count.
	for li, lk := range o.Links {
		if !lk.Back || lk.Proof != Resolved {
			continue
		}
		a, b := o.Units[lk.From], o.Units[lk.To]
		if a.Cycle > 0 && a.Cycle == b.Cycle {
			continue
		}
		var at Ref
		if len(lk.Refs) > 0 {
			at = lk.Refs[0]
		}
		out = append(out, Finding{Kind: "upward", Title: fmt.Sprintf("%s reaches up into %s", a.Name, b.Name),
			Detail: fmt.Sprintf("%s sits below %s in the layers, yet uses it %d times. Code low in the stack that knows about code above it ties the layers together.", a.Name, b.Name, lk.Count),
			Units:  []int{lk.From, lk.To}, Links: []int{li}, At: at, Weight: 70 + float64(lk.Count)/10})
	}
	// Hubs: a unit most others use.
	ins := make([]map[int]bool, len(o.Units))
	outs := make([]map[int]bool, len(o.Units))
	for i := range ins {
		ins[i], outs[i] = map[int]bool{}, map[int]bool{}
	}
	for _, lk := range o.Links {
		ins[lk.To][lk.From] = true
		outs[lk.From][lk.To] = true
	}
	for i, u := range o.Units {
		if n := len(ins[i]); n >= 4 && float64(n) >= 0.45*float64(len(o.Units)-1) {
			var links []int
			for li, lk := range o.Links {
				if lk.To == i {
					links = append(links, li)
				}
			}
			out = append(out, Finding{Kind: "hub", Title: fmt.Sprintf("%s is used by %d of %d modules", u.Name, n, len(o.Units)-1),
				Detail: "A change to it reaches all of them. Keep its interface small and stable.",
				Units:  []int{i}, Links: links, At: firstRef(o, links), Weight: 60 + float64(n)})
		}
	}
	// Large units.
	var sizes []int
	total := 0
	for _, u := range o.Units {
		sizes = append(sizes, u.Lines)
		total += u.Lines
	}
	sort.Ints(sizes)
	if len(sizes) > 2 {
		median := sizes[len(sizes)/2]
		for i, u := range o.Units {
			if u.Lines > 1500 && float64(u.Lines) > 3*float64(median) {
				out = append(out, Finding{Kind: "large", Title: fmt.Sprintf("%s holds %s lines, %d%% of the code", u.Name, short(u.Lines), u.Lines*100/max(1, total)),
					Detail: fmt.Sprintf("Three times the median module (%s lines), with %d dependencies and %d dependents.", short(median), len(outs[i]), len(ins[i])),
					Units:  []int{i}, At: largestFile(g, u), Weight: 40 + float64(u.Lines)/float64(max(1, median))})
			}
		}
	}
	// Complex functions, and hotspots: files that change often and have
	// many branches.
	var funcs, files []*Node
	for _, n := range g.Nodes {
		switch {
		case n.Kind == Func && n.Complexity >= 25:
			funcs = append(funcs, n)
		case n.Kind == File && n.Churn > 0:
			files = append(files, n)
		}
	}
	sort.Slice(funcs, func(i, j int) bool { return funcs[i].Complexity > funcs[j].Complexity })
	for _, f := range funcs[:min(6, len(funcs))] {
		out = append(out, Finding{Kind: "complex", Title: fmt.Sprintf("%s has %d branches", f.Name, f.Complexity),
			Detail: fmt.Sprintf("%d lines. Each branch is a path to read and to test.", f.Lines),
			Units:  unitList(o.UnitOf(g, f.ID)), At: Ref{f.Path, f.Line}, Weight: 20 + float64(f.Complexity)/5})
	}
	for _, f := range files {
		f.Complexity = g.Total(f.ID, func(n *Node) int {
			if n.Kind == Func {
				return n.Complexity
			}
			return 0
		})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].Churn*files[i].Complexity > files[j].Churn*files[j].Complexity
	})
	for _, f := range files[:min(4, len(files))] {
		if f.Churn < 4 || f.Complexity < 30 {
			continue
		}
		out = append(out, Finding{Kind: "hotspot", Title: fmt.Sprintf("%s changed in %d of %d commits", f.Name, f.Churn, g.Commits),
			Detail: fmt.Sprintf("It has %d branches in %d lines. Code that changes often and branches much is where bugs gather.", f.Complexity, f.Lines),
			Units:  unitList(o.UnitOf(g, f.ID)), At: Ref{f.Path, 1}, Weight: 30 + float64(f.Churn)})
	}
	// Functions that nothing calls or names. Only a type checker can say
	// so; for the other languages a name can hide a use.
	called := map[string]bool{}
	for _, e := range g.Edges {
		called[e.To] = true
	}
	unused := map[int][]*Node{}
	for _, n := range g.Nodes {
		if n.Kind != Func || n.Lang != "Go" || n.Exported || called[n.ID] || n.Roles[Entry] != (Ref{}) {
			continue
		}
		base := n.Name[strings.LastIndex(n.Name, ".")+1:]
		if base == "init" || base == "main" || strings.Contains(n.Name, ".") {
			// Methods can satisfy an interface no call names.
			continue
		}
		if u := o.UnitOf(g, n.ID); u >= 0 {
			unused[u] = append(unused[u], n)
		}
	}
	for u, list := range unused {
		sort.Slice(list, func(i, j int) bool {
			return list[i].Path+fmt.Sprint(list[i].Line) < list[j].Path+fmt.Sprint(list[j].Line)
		})
		var names []string
		for _, n := range list[:min(4, len(list))] {
			names = append(names, n.Name)
		}
		more := ""
		if len(list) > 4 {
			more = fmt.Sprintf(" and %d more", len(list)-4)
		}
		out = append(out, Finding{Kind: "unused", Title: fmt.Sprintf("%d functions in %s are never called", len(list), o.Units[u].Name),
			Detail: "The type checker finds no call or use, outside tests, of " + strings.Join(names, ", ") + more + ".",
			Units:  []int{u}, At: Ref{list[0].Path, list[0].Line}, Weight: 10 + float64(len(list))})
	}
	// Files in two modules that change together, though neither module
	// links to the other: a dependency the code does not show.
	linked := map[[2]int]bool{}
	for _, lk := range o.Links {
		linked[[2]int{lk.From, lk.To}], linked[[2]int{lk.To, lk.From}] = true, true
	}
	type pair struct {
		a, b *Node
		n    int
	}
	var pairs []pair
	for k, n := range g.CoChange {
		a, b := g.Nodes[k[0]], g.Nodes[k[1]]
		if a == nil || b == nil || n < 4 {
			continue
		}
		ua, ub := o.UnitOf(g, a.ID), o.UnitOf(g, b.ID)
		if ua < 0 || ub < 0 || ua == ub || linked[[2]int{ua, ub}] {
			continue
		}
		if float64(n) < 0.5*float64(min(a.Churn, b.Churn)) {
			continue
		}
		pairs = append(pairs, pair{a, b, n})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].n > pairs[j].n })
	for _, p := range pairs[:min(4, len(pairs))] {
		out = append(out, Finding{Kind: "together", Title: fmt.Sprintf("%s and %s change together", p.a.Name, p.b.Name),
			Detail: fmt.Sprintf("Both changed in %d commits, yet neither module links to the other: they share something the code does not name.", p.n),
			Units:  []int{o.UnitOf(g, p.a.ID), o.UnitOf(g, p.b.ID)}, At: Ref{p.a.Path, 1}, Weight: 25 + float64(p.n)})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Weight > out[j].Weight })
	return out
}

func unitList(u int) []int {
	if u < 0 {
		return nil
	}
	return []int{u}
}

func firstRef(o *Overview, links []int) Ref {
	for _, li := range links {
		if len(o.Links[li].Refs) > 0 {
			return o.Links[li].Refs[0]
		}
	}
	return Ref{}
}

func largestFile(g *Graph, u *Unit) Ref {
	var best *Node
	for _, m := range u.Members {
		walk(g, m, func(n *Node) {
			if n.Kind == File && (best == nil || n.Lines > best.Lines) {
				best = n
			}
		})
	}
	if best == nil {
		return Ref{}
	}
	return Ref{best.Path, 1}
}

// kindMark is the short word a finding is listed with.
func kindMark(kind string) string {
	switch kind {
	case "together":
		return "hidden"
	}
	return kind
}
