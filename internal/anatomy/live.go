package anatomy

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/rex"
	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// The live view watches the repository's files. When they change, it reads
// the repository again, and shows what changed in its architecture: the
// modules touched, links that appeared or went, and new cycles. It compares
// with the moment the view opened, or the moment b was pressed.

// event is one change the live view saw.
type event struct {
	at   time.Time
	mark string // ~ a file, + a link, − a link, ! a cycle
	text string
	ref  Ref
}

// watcher is what the live view knows between readings.
type watcher struct {
	mtimes    map[string]time.Time // by file path
	lastScan  time.Time
	lastTouch time.Time // the last change seen, not yet read
	reading   bool
	results   chan *Graph
	baseLinks map[[2]string]Ref // links at the baseline, by unit IDs
	baseAt    time.Time
	touched   map[string]bool // files changed since the baseline
	agents    []string        // the agents working in the repository's panes
	agentsAt  time.Time
}

func newWatcher() *watcher {
	return &watcher{mtimes: map[string]time.Time{}, results: make(chan *Graph, 1), touched: map[string]bool{}}
}

// linkSet is the links of an overview by the IDs of their units, with the
// first place that shows each.
func linkSet(o *Overview) map[[2]string]Ref {
	out := map[[2]string]Ref{}
	for _, lk := range o.Links {
		var at Ref
		if len(lk.Refs) > 0 {
			at = lk.Refs[0]
		}
		out[[2]string{o.Units[lk.From].ID, o.Units[lk.To].ID}] = at
	}
	return out
}

// rebase makes now the moment the live view compares with.
func (v *view) rebase() {
	w := v.watch
	w.baseLinks = linkSet(v.top)
	w.baseAt = time.Now()
	w.touched = map[string]bool{}
	v.newLinks = map[int]bool{}
	v.ghosts = nil
}

// poll looks at the files' times about once a second, and starts a new
// reading a moment after the last change.
func (v *view) poll(now time.Time) {
	w := v.watch
	if w == nil || v.g == nil {
		return
	}
	if now.Sub(w.lastScan) >= time.Second {
		w.lastScan = now
		first := len(w.mtimes) == 0
		if first {
			// Files the analysis left out, such as cgo files, are not new.
			for _, f := range listFiles(v.root) {
				w.mtimes[f] = time.Time{}
			}
		}
		for id, n := range v.g.Nodes {
			if n.Kind != File {
				continue
			}
			info, err := os.Stat(filepath.Join(v.root, n.Path))
			if err != nil {
				continue
			}
			old, ok := w.mtimes[n.Path]
			w.mtimes[n.Path] = info.ModTime()
			if !first && (!ok || !old.Equal(info.ModTime())) {
				w.lastTouch = now
				w.touched[n.Path] = true
				if u := v.o.UnitOf(v.g, id); u >= 0 {
					v.changed[u] = now
					v.worldDirty = true
				}
				v.addEvent(event{at: now, mark: "~", text: n.Path, ref: Ref{n.Path, 1}})
			}
		}
		// New files show up through git.
		if !first && now.Sub(w.lastTouch) > 3*time.Second {
			if fresh := newFiles(v.root, w.mtimes); len(fresh) > 0 {
				w.lastTouch = now
				for _, f := range fresh {
					w.mtimes[f] = now
					w.touched[f] = true
					v.addEvent(event{at: now, mark: "+", text: "new file " + f, ref: Ref{f, 1}})
				}
			}
		}
	}
	if now.Sub(w.agentsAt) > 5*time.Second && v.place.Session != "" {
		w.agentsAt = now
		go func() { w.agents = agentsIn(v.place.Session, v.root) }()
	}
	if !w.reading && !w.lastTouch.IsZero() && now.Sub(w.lastTouch) > 1200*time.Millisecond {
		w.reading = true
		w.lastTouch = time.Time{}
		go func() {
			g, err := Analyze(v.root)
			if err != nil {
				g = nil
			}
			w.results <- g
		}()
	}
}

// newFiles lists source files git knows of that the watcher has not seen.
func newFiles(root string, seen map[string]time.Time) []string {
	var out []string
	for _, f := range listFiles(root) {
		if _, ok := seen[f]; ok || testFile(f) {
			continue
		}
		if langOf(f) != nil || filepath.Ext(f) == ".go" {
			out = append(out, f)
		}
	}
	return out
}

// reread puts a new reading of the repository in place, and records how its
// architecture differs from the last one and from the baseline.
func (v *view) reread(g *Graph) {
	v.watch.reading = false
	if g == nil {
		return
	}
	// Changes are told at the level of modules, whatever level is shown.
	oldLinks, oldLevel := linkSet(v.top), linkSet(v.o)
	oldCycles := map[string]bool{}
	for _, u := range v.top.Units {
		if u.Cycle > 0 {
			oldCycles[u.ID] = true
		}
	}
	focusID := ""
	if v.focus >= 0 {
		focusID = v.o.Units[v.focus].ID
	}
	changedIDs := map[string]time.Time{}
	for u, at := range v.changed {
		changedIDs[v.o.Units[u].ID] = at
	}
	v.g = g
	v.top = NewOverview(g)
	v.o = v.top
	if len(v.crumbs) > 0 {
		v.o = v.build()
	}
	v.findings = nil
	newLinks := linkSet(v.top)
	now := time.Now()
	for k, at := range newLinks {
		if _, ok := oldLinks[k]; !ok {
			v.addEvent(event{at: now, mark: "+", text: "link " + v.unitName(k[0]) + " → " + v.unitName(k[1]), ref: at})
		}
	}
	for k, at := range oldLinks {
		if _, ok := newLinks[k]; !ok {
			v.addEvent(event{at: now, mark: "−", text: "link " + v.unitName(k[0]) + " → " + v.unitName(k[1]), ref: at})
			v.ghosts = append(v.ghosts, ghost{from: k[0], to: k[1], at: now})
		}
	}
	for _, u := range v.top.Units {
		if u.Cycle > 0 && !oldCycles[u.ID] {
			v.addEvent(event{at: now, mark: "!", text: u.Name + " is now in a cycle"})
		}
	}
	// Keep the focus and the marks on the same units.
	v.focus = -1
	v.changed = map[int]time.Time{}
	for i, u := range v.o.Units {
		if u.ID == focusID {
			v.focus = i
		}
		if at, ok := changedIDs[u.ID]; ok {
			v.changed[i] = at
		}
	}
	if v.focus < 0 && len(v.o.Units) > 0 {
		v.focus = 0
	}
	v.lit = make([]float64, len(v.o.Units))
	v.litE = make([]float64, len(v.o.Links))
	v.relayout()
	// Links that are new since the last reading draw themselves in, and in
	// the overview of modules, links new since the baseline keep a color.
	v.fresh, v.newLinks = map[int]bool{}, map[int]bool{}
	for li, lk := range v.o.Links {
		k := [2]string{v.o.Units[lk.From].ID, v.o.Units[lk.To].ID}
		if _, ok := oldLevel[k]; !ok {
			v.fresh[li] = true
		}
		if _, ok := v.watch.baseLinks[k]; !ok && len(v.crumbs) == 0 {
			v.newLinks[li] = true
		}
	}
	v.freshAt = now
	if v.mode == mFlow {
		v.startFlow(v.flowFrom)
	}
}

// ghost is a link that went away, shown for a while where it was.
type ghost struct {
	from, to string
	at       time.Time
}

func (v *view) unitName(id string) string {
	for _, u := range v.top.Units {
		if u.ID == id {
			return u.Name
		}
	}
	if n := v.g.Nodes[id]; n != nil {
		return n.Name
	}
	return strings.TrimPrefix(id, "m:")
}

func (v *view) addEvent(e event) {
	v.events = append([]event{e}, v.events...)
	if len(v.events) > 60 {
		v.events = v.events[:60]
	}
	if e.mark != "~" {
		v.say(e.mark + " " + e.text)
	}
}

// ago writes a duration as a person would: 40s, 12m, 3h.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%dh", int(d.Hours()))
}

// agentsIn lists the coding agents running in the session's panes inside
// root.
func agentsIn(session, root string) []string {
	var view struct {
		Windows []struct {
			Layers []struct {
				Blocks []struct {
					BlockID string `json:"block_id"`
				} `json:"blocks"`
			} `json:"layers"`
		} `json:"windows"`
	}
	if rex.Call(session, "session.view", map[string]any{"session_id": session}, &view) != nil {
		return nil
	}
	var out []string
	for _, w := range view.Windows {
		for _, l := range w.Layers {
			for _, b := range l.Blocks {
				var proc struct {
					Foreground struct {
						Name  string `json:"name"`
						Argv0 string `json:"argv0"`
						Cwd   string `json:"cwd"`
					} `json:"foreground"`
				}
				if rex.Call(session, rex.Terminal+".process", map[string]any{"block_id": b.BlockID}, &proc) != nil {
					continue
				}
				f := proc.Foreground
				if f.Cwd == "" || !strings.HasPrefix(f.Cwd+"/", root+"/") {
					continue
				}
				switch filepath.Base(f.Argv0) {
				case "claude":
					out = append(out, "Claude Code")
				case "codex":
					out = append(out, "Codex")
				case "pi":
					out = append(out, "pi")
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// drawLive writes who is working, what changed since the baseline, and the
// latest events.
func (v *view) drawLive(c *screen.Canvas, r screen.Rect) {
	p, t := v.p, v.theme
	w := v.watch
	y := r.Y + 1
	x := r.X
	c.Set(x, y, '●', screen.Fg(t.Role[Decode]))
	x += 2
	who := "watching " + filepath.Base(v.root)
	if len(w.agents) > 0 {
		who += "  ·  " + strings.Join(w.agents, ", ") + " in this session"
	}
	if w.reading {
		who += "  ·  reading"
	}
	c.Text(x, y, who, screen.Fg(p.Fg), r.W-2)
	y++
	added, removed := 0, 0
	base := w.baseLinks
	now := linkSet(v.top)
	for k := range now {
		if _, ok := base[k]; !ok {
			added++
		}
	}
	for k := range base {
		if _, ok := now[k]; !ok {
			removed++
		}
	}
	cycles := 0
	for _, u := range v.top.Units {
		if u.Cycle > 0 {
			cycles++
		}
	}
	summary := fmt.Sprintf("in %s: %d files changed  +%d links  −%d links", ago(time.Since(w.baseAt)), len(w.touched), added, removed)
	if cycles > 0 {
		summary += fmt.Sprintf("  %d modules in cycles", cycles)
	}
	c.Text(r.X, y, summary, screen.Fg(p.Dim), r.W)
	y++
	if len(v.events) == 0 {
		c.Text(r.X, y+1, "No changes yet. Ask an agent for one, and watch its modules light up here.", screen.Fg(p.Faint), r.W)
		return
	}
	for _, e := range v.events {
		if y >= r.Y+r.H {
			break
		}
		col := p.Dim
		switch e.mark {
		case "+":
			col = t.Role[Decode]
		case "−":
			col = t.Role[Process]
		case "!":
			col = t.Cycle
		}
		x := c.Text(r.X, y, e.at.Format("15:04:05"), screen.Fg(p.Faint)) + 1
		x += c.Text(r.X+x, y, e.mark, screen.Fg(col)) + 1
		x += c.Text(r.X+x, y, e.text, screen.Fg(p.Fg), r.W-x)
		if e.ref.Line > 1 && x+12 < r.W {
			c.Right(r.X+r.W, y, fmt.Sprintf("%s:%d", e.ref.Path, e.ref.Line), screen.Fg(p.Faint))
		}
		y++
	}
}
