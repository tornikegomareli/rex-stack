package anatomy

import (
	"fmt"
	"sort"
	"strings"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// hit is a node a search found.
type hit struct {
	n     *Node
	score int
}

// search finds modules, files, types and functions whose names match the
// query: a prefix first, then a part of the name, then its letters in order.
func search(g *Graph, q string) []hit {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	var out []hit
	for _, n := range g.Nodes {
		if n.External {
			continue
		}
		name := strings.ToLower(n.Name)
		if n.Kind == Module {
			name = strings.ToLower(n.Path)
		}
		base := name[strings.LastIndex(name, ".")+1:]
		score := 0
		switch {
		case base == q || name == q:
			score = 400
		case strings.HasPrefix(base, q):
			score = 300
		case strings.Contains(name, q):
			score = 200
		case subsequence(name, q):
			score = 100
		default:
			continue
		}
		// Bigger things first among equals: a module before a function.
		score += 30 - 10*int(n.Kind)
		out = append(out, hit{n, score})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].n.ID < out[j].n.ID
	})
	return out[:min(len(out), 40)]
}

func subsequence(s, q string) bool {
	i := 0
	for _, c := range s {
		if i < len(q) && byte(c) == q[i] {
			i++
		}
	}
	return i == len(q)
}

// searchKey handles a key while the search is open. It returns false when
// the key closes it.
func (v *view) searchKey(k string) {
	switch k {
	case "esc":
		v.searching = false
	case "enter":
		v.searching = false
		if v.hsel < len(v.hits) {
			n := v.hits[v.hsel].n
			if v.mode == mFlow && n.Kind == Func {
				v.crumbs = nil
				v.switchLevel("")
				v.startFlow(n.ID)
				return
			}
			v.focusNode(n.ID)
		}
	case "up", "ctrl+p":
		v.hsel = max(0, v.hsel-1)
	case "down", "ctrl+n", "tab":
		v.hsel = min(len(v.hits)-1, v.hsel+1)
	case "backspace":
		if r := []rune(v.query); len(r) > 0 {
			v.query = string(r[:len(r)-1])
			v.hits, v.hsel = search(v.g, v.query), 0
		}
	case "ctrl+u":
		v.query, v.hits, v.hsel = "", nil, 0
	default:
		if len([]rune(k)) == 1 && k >= " " {
			v.query += k
			v.hits, v.hsel = search(v.g, v.query), 0
		}
	}
}

// drawSearch writes the query and what it found, in the inspector's place.
func (v *view) drawSearch(c *screen.Canvas, r screen.Rect) {
	p, t := v.p, v.theme
	y := r.Y + 1
	x := c.Text(r.X, y, "/", screen.Fg(t.Role[Entry]).Strong())
	x += c.Text(r.X+x+1, y, v.query, screen.Fg(p.Fg)) + 1
	c.Set(r.X+x, y, '▏', screen.Fg(t.Role[Entry]))
	if v.query != "" {
		c.Right(r.X+r.W, y, fmt.Sprintf("%d found", len(v.hits)), screen.Fg(p.Faint))
	} else {
		hint := "a module, file, type or function"
		if v.mode == mFlow {
			hint = "a function, to follow what it calls"
		}
		c.Text(r.X+x+2, y, hint, screen.Fg(p.Faint), r.W-x-2)
	}
	y++
	first := max(0, v.hsel-(r.H-3))
	for i := first; i < len(v.hits) && y < r.Y+r.H; i++ {
		n := v.hits[i].n
		st, kst := screen.Fg(p.Dim), screen.Fg(p.Faint)
		if i == v.hsel {
			st, kst = screen.Fg(p.Fg).Strong(), screen.Fg(t.Role[Entry])
		}
		x := c.Text(r.X, y, fmt.Sprintf("%-6s", n.Kind), kst) + 1
		name := n.Name
		if n.Kind == Module {
			name = n.Path
		}
		x += c.Text(r.X+x, y, name, st, r.W-x)
		where := n.Path
		if n.Line > 0 {
			where = fmt.Sprintf("%s:%d", n.Path, n.Line)
		}
		if n.Kind != Module && x+len(where)+3 < r.W {
			c.Right(r.X+r.W, y, where, screen.Fg(p.Faint))
		}
		y++
	}
}
