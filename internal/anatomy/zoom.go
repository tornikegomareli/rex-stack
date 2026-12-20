package anatomy

import (
	"path/filepath"
	"time"
)

// crumb is one level the view went into: a unit of the level above, and the
// overview of what it holds.
type crumb struct {
	name    string
	members []string // the nodes whose insides this level shows
	focusID string   // the unit focused above, to come back to
	camY    float64
}

// build makes the overview of the current level.
func (v *view) build() *Overview {
	if len(v.crumbs) == 0 {
		return NewOverview(v.g)
	}
	c := v.crumbs[len(v.crumbs)-1]
	if len(c.members) == 1 {
		return Inside(v.g, c.members[0])
	}
	return Group(v.g, c.members)
}

// enter goes into the focused unit: a region shows its modules, a module its
// files, a file its types and functions, a type its methods. A function
// opens its source.
func (v *view) enter() {
	if v.focus < 0 {
		return
	}
	u := v.o.Units[v.focus]
	members := u.Members
	if len(members) == 1 {
		n := v.g.Nodes[members[0]]
		if n == nil || n.Kind == Func || len(n.Children) == 0 {
			v.openUnit()
			return
		}
	}
	v.crumbs = append(v.crumbs, crumb{name: u.Name, members: members, focusID: u.ID, camY: v.camY})
	if v.mode == mHealth || v.mode == mEvolve {
		v.mode = mArch // both are about modules
	}
	v.switchLevel("")
}

// leave goes back up one level, to the unit it came from.
func (v *view) leave() {
	if len(v.crumbs) == 0 {
		return
	}
	c := v.crumbs[len(v.crumbs)-1]
	v.crumbs = v.crumbs[:len(v.crumbs)-1]
	v.switchLevel(c.focusID)
}

// switchLevel shows the current level, focused on the unit with focusID, or
// on its largest unit; it builds itself in, as the first one did.
func (v *view) switchLevel(focusID string) {
	v.o = v.build()
	v.findings = nil
	v.changed = map[int]time.Time{}
	v.lit = make([]float64, len(v.o.Units))
	v.litE = make([]float64, len(v.o.Links))
	v.focus, v.hover = -1, -1
	for i, u := range v.o.Units {
		if u.ID == focusID {
			v.focus = i
		}
	}
	if v.focus < 0 {
		for i, u := range v.o.Units {
			if v.focus < 0 || u.Lines > v.o.Units[v.focus].Lines {
				v.focus = i
			}
		}
	}
	v.born = time.Now().Add(-300 * time.Millisecond)
	v.relayout()
	if v.mode == mFlow {
		v.startFlow("")
	}
	if v.mode == mHealth && len(v.crumbs) == 0 {
		v.findings = Findings(v.g, v.o)
		v.pickFinding(0)
	}
}

// focusNode shows the level that holds a node, focused on it: the top for
// a module, its module for a file, its file for a type or function.
func (v *view) focusNode(id string) {
	n := v.g.Nodes[id]
	if n == nil {
		return
	}
	var chain []*Node // the nodes to go into, outermost first
	for p := v.g.Nodes[n.Parent]; p != nil; p = v.g.Nodes[p.Parent] {
		chain = append([]*Node{p}, chain...)
		if p.Kind == Module {
			break
		}
	}
	v.crumbs = nil
	target := id
	if n.Kind == Func {
		if p := v.g.Nodes[n.Parent]; p != nil && p.Kind == Type {
			// A method shows inside its file, on its type.
			chain = chain[:len(chain)-1]
			target = p.ID
		}
	}
	for _, p := range chain {
		v.crumbs = append(v.crumbs, crumb{name: crumbName(p), members: []string{p.ID}, focusID: p.ID})
	}
	// A module in a region of the top level is reached through it.
	if len(v.crumbs) > 0 {
		top := NewOverview(v.g)
		if u := top.UnitOf(v.g, v.crumbs[0].members[0]); u >= 0 && len(top.Units[u].Members) > 1 {
			v.crumbs = append([]crumb{{name: top.Units[u].Name, members: top.Units[u].Members, focusID: top.Units[u].ID}}, v.crumbs...)
		}
	}
	v.switchLevel(target)
}

func crumbName(n *Node) string {
	if n.Kind == Module {
		return n.Path
	}
	return filepath.Base(n.Name)
}
