package anatomy

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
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
	touched   map[string]bool         // files changed since the baseline
	agents    atomic.Pointer[[]agent] // the agents in the repository's panes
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
	// Once a second, or less often in a large repository, where each look
	// costs a moment.
	if now.Sub(w.lastScan) >= time.Second+time.Duration(len(w.mtimes)/4000)*time.Second {
		w.lastScan = now
		first := len(w.mtimes) == 0
		if first {
			// Files the analysis left out, such as cgo files, are not new.
			for _, f := range listFiles(v.root) {
				if info, err := os.Stat(filepath.Join(v.root, f)); err == nil {
					w.mtimes[f] = info.ModTime()
				}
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
	if now.Sub(w.agentsAt) > 4*time.Second && v.mode == mLive {
		w.agentsAt = now
		go func() {
			a := agentsIn(v.root)
			w.agents.Store(&a)
		}()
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
	// What the compiler could not read is news: an import cycle an agent
	// made, or code that does not build. Links in such code can go missing
	// from the reading until it builds again.
	known := map[string]bool{}
	for _, p := range v.g.Partial {
		known[p] = true
	}
	broken := false
	for _, p := range g.Partial {
		if !known[p] {
			v.addEvent(event{at: time.Now(), mark: "!", text: p})
			broken = true
		}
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
		if _, ok := newLinks[k]; !ok && !broken {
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

// agentsLua reads, in one call, the terminal panes of every session with
// their program, folder and what an agent reported to Rex about its state.
const agentsLua = `
local function list(t) return t and #t > 0 and t or nil end
local out = {}
for _, s in ipairs(rex.call("session.list", {}).sessions or {}) do
  rex.call("session.attach", { session_id = s.session_id })
  local view = rex.call("session.view", { session_id = s.session_id })
  for _, w in ipairs(view and view.windows or {}) do
    for _, l in ipairs(w.layers or {}) do
      for _, b in ipairs(l.blocks or {}) do
        if b.flavor == "com.superlogical.terminal.shell" then
          local function call(m) return rex.call("block.method", { session_id = s.session_id, block_id = b.block_id, method = m }) end
          local p = call("process")
          local st = call("program_status")
          if p and p.foreground then
            out[#out + 1] = { session = s.label or "", argv0 = p.foreground.argv0 or "", name = p.foreground.name or "",
              cwd = p.foreground.cwd or "", status = list(st and st.records) }
          end
        end
      end
    end
  end
end
return { panes = list(out) }
`

// agent is a coding agent working in the repository, and what it last told
// Rex: working, idle, or waiting for the person.
type agent struct {
	name, state, session string
}

// agentsIn lists the agents whose panes are inside root, in any session.
func agentsIn(root string) []agent {
	bin, err := rex.Bin()
	if err != nil {
		return nil
	}
	out, err := exec.Command(bin, "do", "-e", agentsLua).Output()
	if err != nil {
		return nil
	}
	var res struct {
		Panes []struct {
			Session, Argv0, Name, Cwd string
			Status                    []struct {
				App       string `json:"effective_app"`
				State     string `json:"state"`
				UpdatedAt string `json:"updated_at"`
			}
		} `json:"panes"`
	}
	if json.Unmarshal(out, &res) != nil {
		return nil
	}
	var agents []agent
	for _, p := range res.Panes {
		if p.Cwd == "" || !strings.HasPrefix(p.Cwd+"/", root+"/") {
			continue
		}
		a := agent{session: p.Session}
		sort.SliceStable(p.Status, func(i, j int) bool { return p.Status[i].UpdatedAt > p.Status[j].UpdatedAt })
		for _, st := range p.Status {
			if st.App != "" {
				a.name, a.state = st.App, st.State
				break
			}
		}
		if a.name == "" {
			switch filepath.Base(p.Argv0) {
			case "claude", "codex", "pi":
				a.name = filepath.Base(p.Argv0)
			default:
				continue
			}
		}
		switch a.name {
		case "claude", "claude-code":
			a.name = "Claude Code"
		case "codex":
			a.name = "Codex"
		}
		agents = append(agents, a)
	}
	sort.Slice(agents, func(i, j int) bool { return agents[i].name+agents[i].session < agents[j].name+agents[j].session })
	return agents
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
	x += c.Text(x, y, "watching "+filepath.Base(v.root), screen.Fg(p.Fg), r.W-2)
	var agents []agent
	if p := w.agents.Load(); p != nil {
		agents = *p
	}
	for _, a := range agents {
		col := p.Dim
		switch a.state {
		case "working":
			col = t.Role[Decode]
		case "blocked", "waiting":
			col = t.Role[Entry]
		}
		s := "  ·  " + a.name
		if a.state != "" {
			s += " " + a.state
		}
		if x+len(s) >= r.X+r.W {
			break
		}
		x += c.Text(x, y, s, screen.Fg(col))
	}
	if w.reading && x+12 < r.X+r.W {
		c.Text(x, y, "  ·  reading", screen.Fg(p.Faint))
	}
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
	if reach := v.changeReach(); len(reach) > 0 {
		var names []string
		for u := range reach {
			names = append(names, v.o.Units[u].Name)
		}
		sort.Strings(names)
		x := c.Text(r.X, y, "could reach ", screen.Fg(t.Role[Entry]))
		c.Text(r.X+x, y, strings.Join(names, ", "), screen.Fg(p.Dim), r.W-x)
		y++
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
