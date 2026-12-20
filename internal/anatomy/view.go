package anatomy

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/rex"
	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// imageBase is the first ID of the kitty images the view draws in. Each pane
// has its own images, so fixed IDs are enough.
const imageBase = 0x0A7A00

// fps is how often the view draws while something moves. When nothing
// does, it draws a few times a second, to keep up with the live view.
const fps = 24

// view is Anatomy in a pane.
type view struct {
	p     screen.Palette
	theme Theme
	fonts *Fonts
	root  string
	place rex.Place
	self  string // this pane's block, to know when it has the focus

	g       *Graph
	o       *Overview // the level shown
	top     *Overview // the modules, which the live view compares
	ready   chan *Graph
	started time.Time

	term       *screen.Term
	cols, rows int
	pxW, pxH   int
	cw, ch     float64
	unit       float64     // the drawing's unit in pixels
	zoom       int         // steps of + and - from the scale that fits
	area       screen.Rect // the cells the picture shows in
	lay        *Layout
	scene      *Scene
	world      *Raster // the whole overview
	frame      *Raster // what is on screen
	k          *kitty
	full       bool              // the next frame sends the whole picture
	worldDirty bool              // the overview must be drawn again
	marks      []image.Rectangle // where moving things were drawn last frame
	camY       float64
	camTo      float64

	born      time.Time // when the overview appeared
	focus     int
	hover     int // the unit under the pointer, or -1
	focusAt   time.Time
	flowUntil time.Time // when the dots along the focused unit's links stop
	lit       []float64 // how lit each unit is now, eased toward its target
	litE      []float64
	mode      int
	focused   atomic.Bool // the pane has the focus; things move only then
	checkedAt time.Time
	status    string
	statusAt  time.Time
	stage     atomic.Value // what the first reading does now
	blocked   string       // why the view shows nothing; any key closes it

	// Modes.
	findings  []Finding
	fsel      int
	steps     []Step
	stepAt    float64
	playing   bool
	speed     float64
	flowFrom  string
	stepClock time.Time

	// Requests from rexstack anatomy show, and the answer they left.
	requests chan pending
	answer   *answer

	// Levels gone into, and the search.
	crumbs    []crumb
	searching bool
	query     string
	hits      []hit
	hsel      int

	// The history the Evolution mode plays.
	history     []Snapshot
	histReady   chan []Snapshot
	histLoading bool
	histAt      float64
	histPlaying bool
	histClock   time.Time

	// The live view.
	watch    *watcher
	changed  map[int]time.Time // units with files that changed, and when
	newLinks map[int]bool      // links that are new since the baseline
	fresh    map[int]bool      // links new since the last reading
	freshAt  time.Time
	ghosts   []ghost
	events   []event
	worldAt  time.Time
}

func rectAround(p Pt, rad float64) image.Rectangle {
	return image.Rect(int(p.X-rad)-1, int(p.Y-rad)-1, int(p.X+rad)+2, int(p.Y+rad)+2)
}

// Show opens Anatomy for the repository of the pane block.
func Show(block string) error {
	dir, _ := os.Getwd()
	v := &view{p: screen.LoadPalette(), ready: make(chan *Graph, 1), focus: -1, hover: -1, self: os.Getenv("REX_BLOCK"), speed: 1, watch: newWatcher(), changed: map[int]time.Time{}, requests: make(chan pending), histReady: make(chan []Snapshot, 1)}
	v.focused.Store(true)
	if block != "" {
		if place, err := rex.Locate(block); err == nil {
			v.place = place
			if cwd := paneCwd(place.Session, block); cwd != "" {
				dir = cwd
			}
		}
	}
	v.root = RepoRoot(dir)
	v.theme = NewTheme(v.p)
	v.fonts = NewFonts()
	v.k = newKitty(imageBase)
	v.started = time.Now()
	v.stage.Store("")
	// The home folder or the root is no project: reading it would take
	// minutes and show nothing useful.
	if home, _ := os.UserHomeDir(); v.root == home || v.root == "/" {
		v.blocked = "Open Anatomy from a pane in a project folder. This one is " + v.root + "."
		return v.run()
	}
	go func() {
		g, err := AnalyzeWith(v.root, func(s string) { v.stage.Store(s) })
		if err != nil {
			g = NewGraph(v.root)
			g.Partial = append(g.Partial, err.Error())
		}
		v.ready <- g
	}()
	return v.run()
}

// paneCwd is the folder of the program in a pane.
func paneCwd(session, block string) string {
	var proc struct {
		Foreground struct {
			Cwd string `json:"cwd"`
		} `json:"foreground"`
		Shell struct {
			Cwd string `json:"cwd"`
		} `json:"shell"`
	}
	if rex.Call(session, rex.Terminal+".process", map[string]any{"block_id": block}, &proc) != nil {
		return ""
	}
	if proc.Foreground.Cwd != "" {
		return proc.Foreground.Cwd
	}
	return proc.Shell.Cwd
}

func (v *view) run() error {
	t, err := screen.Open()
	if err != nil {
		return err
	}
	v.term = t
	// Report the pointer as it moves, for the box under it.
	os.Stdout.WriteString("\x1b[?1003h")
	var out bytes.Buffer
	defer func() {
		os.Stdout.WriteString("\x1b[?1003l")
		out.Reset()
		v.k.Delete(&out)
		os.Stdout.Write(out.Bytes())
		t.Close()
	}()
	defer v.listen()()
	events := make(chan any, 64)
	go t.Read(events)
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)
	v.measure()
	tick := time.NewTicker(time.Second / fps)
	defer tick.Stop()
	ticks := 0
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return nil
			}
			if done := v.handle(ev); done {
				return nil
			}
		case <-winch:
			v.measure()
		case g := <-v.ready:
			v.load(g)
		case g := <-v.watch.results:
			v.reread(g)
		case h := <-v.histReady:
			v.historyLoaded(h)
		case p := <-v.requests:
			p.reply <- v.apply(p.req)
			if v.answer != nil && v.answer.text != "" {
				v.say("the agent answered below")
			}
		case <-tick.C:
			ticks++
			if !v.busy() && ticks%8 != 0 {
				v.poll(time.Now())
				continue
			}
		}
		v.draw()
	}
}

// busy says whether something on screen moves: dots along the links while
// the pane has the focus, the flow, a transition, the camera, or a message.
func (v *view) busy() bool {
	if v.o == nil || v.cw == 0 || v.worldDirty || v.full {
		return true
	}
	now := time.Now()
	return v.focused.Load() && now.Before(v.flowUntil) || (v.mode == mFlow && v.playing) || (v.mode == mEvolve && (v.histPlaying || v.histLoading)) || now.Sub(v.born) < 3*time.Second ||
		now.Sub(v.freshAt) < 1500*time.Millisecond || math.Abs(v.camTo-v.camY) > 0.5 ||
		now.Sub(v.statusAt) < 5*time.Second || v.searching || len(v.changed) > 0 && v.mode == mLive
}

// measure asks the terminal for its size in pixels; the answer comes back as
// a key event. The size of a cell comes from it and the size in cells.
func (v *view) measure() {
	v.cols, v.rows = v.term.Size()
	os.Stdout.WriteString("\x1b[14t")
}

func (v *view) load(g *Graph) {
	// A folder with no code the analysis reads shows why, not an empty
	// picture.
	o := NewOverview(g)
	if len(o.Units) == 0 {
		v.blocked = noCode(filepath.Base(v.root), listFiles(v.root))
		return
	}
	v.g = g
	v.o = o
	v.top = v.o
	v.lit = make([]float64, len(v.o.Units))
	v.litE = make([]float64, len(v.o.Links))
	for i := range v.lit {
		v.lit[i] = 1
	}
	for i := range v.litE {
		v.litE[i] = 1
	}
	// Start on the entry, or the largest unit.
	best := -1
	for i, u := range v.o.Units {
		if _, ok := u.Roles[Entry]; ok && (best < 0 || u.Lines > v.o.Units[best].Lines) {
			best = i
		}
	}
	if best < 0 {
		for i, u := range v.o.Units {
			if best < 0 || u.Lines > v.o.Units[best].Lines {
				best = i
			}
		}
	}
	v.focus = best
	v.born = time.Now()
	v.focusAt = v.born
	v.flowUntil = v.born.Add(9 * time.Second)
	v.relayout()
	v.rebase()
	// A first hint: how the picture reads, and the one key that shows the
	// program run.
	layers := 0
	for _, u := range v.o.Units {
		layers = max(layers, u.Rank+1)
	}
	if v.focus >= 0 && layers > 1 {
		v.say(fmt.Sprintf("press 3 to follow what %s runs · / finds anything · %d modules in %d layers, the entry on top", v.o.Units[v.focus].Name, len(v.o.Units), layers))
		v.statusAt = time.Now().Add(5 * time.Second)
	}
	// A repository of one module opens inside it, on its files.
	if len(v.o.Units) == 1 && len(v.o.Units[0].Members) == 1 {
		if n := g.Nodes[v.o.Units[0].Members[0]]; n != nil && len(n.Children) > 1 {
			v.enter()
		}
	}
}

// noCode says that a folder has no code the analysis reads: which languages
// it reads, and the kinds of files the folder has.
func noCode(name string, files []string) string {
	names := []string{"Go"}
	for _, l := range langs {
		names = append(names, l.name)
	}
	reads := strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	msg := "Anatomy found no code it reads in " + name + ". It reads " + reads + "."
	if len(files) == 0 {
		return msg + " This folder has no files."
	}
	count := map[string]int{}
	for _, f := range files {
		if ext := strings.ToLower(filepath.Ext(f)); ext != "" {
			count[ext]++
		}
	}
	exts := make([]string, 0, len(count))
	for e := range count {
		exts = append(exts, e)
	}
	sort.Slice(exts, func(i, j int) bool {
		return count[exts[i]] > count[exts[j]] || count[exts[i]] == count[exts[j]] && exts[i] < exts[j]
	})
	var has []string
	for _, e := range exts[:min(len(exts), 4)] {
		has = append(has, fmt.Sprintf("%d %s", count[e], e))
	}
	return msg + fmt.Sprintf(" This folder has %d file%s: %s.", len(files), plural(len(files)), strings.Join(has, ", "))
}

// relayout lays the overview out for the size of the pane.
func (v *view) relayout() {
	if v.o == nil || v.cw == 0 {
		return
	}
	v.area = screen.Rect{X: 0, Y: 2, W: v.cols, H: max(4, v.rows-2-inspectorRows-1)}
	w := int(float64(v.area.W) * v.cw)
	h := int(float64(v.area.H) * v.ch)
	// The drawing's unit: the largest, up to a cell, at which the overview
	// fits the pane's height, so text is as large as it can be; or, when
	// nothing fits, a unit still easy to read, and the view scrolls.
	v.unit, v.lay = 0, nil
	for u := math.Floor(math.Min(v.cw, float64(w)/26)); u >= 15; u-- {
		l := NewLayout(v.o, float64(w), float64(h), u)
		if l.H <= float64(h) {
			v.unit, v.lay = u, l
			break
		}
	}
	if v.lay == nil {
		v.unit = math.Max(15, math.Min(v.cw, 18))
		v.lay = NewLayout(v.o, float64(w), float64(h), v.unit)
	}
	// + and - scale the drawing from there; a larger one scrolls.
	if v.zoom != 0 {
		v.unit = math.Max(10, math.Round(v.unit*math.Pow(1.2, float64(v.zoom))))
		v.lay = NewLayout(v.o, float64(w), float64(h), v.unit)
	}
	wh := max(h, int(v.lay.H))
	v.world = NewRaster(w, wh)
	v.frame = NewRaster(w, h)
	v.scene = &Scene{G: v.g, O: v.o, L: v.lay, T: v.theme, F: v.fonts, Unit: v.unit, Focus: v.focus}
	v.worldDirty, v.full = true, true
	v.follow(true)
}

// inspectorRows is how many rows the text about the focused unit takes.
const inspectorRows = 9

func (v *view) handle(ev any) bool {
	switch e := ev.(type) {
	case screen.Pixels:
		cols, rows := v.term.Size()
		v.cols, v.rows = cols, rows
		v.pxW, v.pxH = e.W, e.H
		v.cw, v.ch = float64(e.W)/float64(cols), float64(e.H)/float64(rows)
		v.relayout()
	case screen.Key:
		return v.key(string(e))
	case screen.Click:
		v.click(e)
	}
	return false
}

func (v *view) key(k string) bool {
	if v.blocked != "" {
		return true
	}
	if v.o == nil {
		return k == "q" || k == "esc" || k == "ctrl+c"
	}
	v.hover = -1
	if v.searching {
		v.searchKey(k)
		return false
	}
	switch k {
	case "ctrl+c", "q":
		return true
	case "esc":
		if v.answer != nil {
			v.answer = nil
			v.worldDirty = true
			return false
		}
		if len(v.crumbs) == 0 {
			return true
		}
		v.leave()
		return false
	case "/":
		v.searching, v.query, v.hits, v.hsel = true, "", nil, 0
		return false
	case "tab":
		v.setMode(v.mode + 1)
	case "shift+tab":
		v.setMode(v.mode - 1)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		v.setMode(int(k[0] - '1'))
	}
	switch v.mode {
	case mFlow:
		switch k {
		case " ":
			if !v.playing && int(v.stepAt) >= len(v.steps)-1 {
				v.stepAt = 0
			}
			v.playing = !v.playing
			v.stepClock = time.Now()
			return false
		case ".", "]":
			v.playing = false
			v.stepAt = math.Min(float64(len(v.steps))-0.001, math.Floor(v.stepAt)+1)
			v.worldDirty = true
			return false
		case ",", "[":
			v.playing = false
			v.stepAt = math.Max(0, math.Floor(v.stepAt)-1)
			v.worldDirty = true
			return false
		case "+", "=":
			v.speed = math.Min(4, v.speed*1.5)
			return false
		case "-":
			v.speed = math.Max(0.25, v.speed/1.5)
			return false
		case "enter":
			v.startFlow("")
			return false
		}
	case mHealth:
		switch k {
		case "up", "k":
			v.pickFinding(v.fsel - 1)
			return false
		case "down", "j":
			v.pickFinding(v.fsel + 1)
			return false
		case "enter", "o":
			if v.fsel < len(v.findings) && v.findings[v.fsel].At.Path != "" {
				v.openAt(v.findings[v.fsel].At)
			}
			return false
		}
	case mEvolve:
		switch k {
		case " ":
			if !v.histPlaying && int(v.histAt) >= len(v.history)-1 {
				v.histAt = 0
			}
			v.histPlaying = !v.histPlaying
			v.histClock = time.Now()
			return false
		case ".", "]":
			v.histPlaying = false
			v.histAt = math.Min(float64(len(v.history)-1), math.Floor(v.histAt)+1)
			v.worldDirty = true
			return false
		case ",", "[":
			v.histPlaying = false
			v.histAt = math.Max(0, math.Floor(v.histAt)-1)
			v.worldDirty = true
			return false
		case "+", "=":
			v.speed = math.Min(4, v.speed*1.5)
			return false
		case "-":
			v.speed = math.Max(0.25, v.speed/1.5)
			return false
		}
	case mLive:
		if k == "b" {
			v.rebase()
			v.say("compared with now")
			return false
		}
	}
	switch k {
	case "left", "h":
		v.step(0, -1)
	case "right", "l":
		v.step(0, 1)
	case "up", "k":
		v.step(-1, 0)
	case "down", "j":
		v.step(1, 0)
	case "enter":
		v.enter()
	case "o":
		v.openUnit()
	case "+", "=":
		v.zoom = min(v.zoom+1, 6)
		v.relayout()
	case "-":
		v.zoom = max(v.zoom-1, -4)
		v.relayout()
	case "0":
		v.zoom = 0
		v.relayout()
	}
	return false
}

// step moves the focus within its stratum, or to the nearest unit in the
// stratum above or below.
func (v *view) step(dy, dx int) {
	if v.lay == nil || v.focus < 0 {
		return
	}
	layer, pos := -1, -1
	for li, row := range v.lay.Order {
		for i, u := range row {
			if u == v.focus {
				layer, pos = li, i
			}
		}
	}
	if layer < 0 {
		// A unit with no links: move along their row.
		for i, u := range v.lay.Alone {
			if u == v.focus {
				if dx != 0 && i+dx >= 0 && i+dx < len(v.lay.Alone) {
					v.setFocus(v.lay.Alone[i+dx])
				} else if dy < 0 && len(v.lay.Order) > 0 {
					v.setFocus(v.nearest(v.lay.Order[len(v.lay.Order)-1]))
				}
			}
		}
		return
	}
	if dx != 0 {
		row := v.lay.Order[layer]
		if p := pos + dx; p >= 0 && p < len(row) {
			v.setFocus(row[p])
		}
		return
	}
	next := layer + dy
	for next >= 0 && next < len(v.lay.Order) && len(v.lay.Order[next]) == 0 {
		next += dy
	}
	switch {
	case next >= 0 && next < len(v.lay.Order):
		v.setFocus(v.nearest(v.lay.Order[next]))
	case next >= len(v.lay.Order) && len(v.lay.Alone) > 0:
		v.setFocus(v.nearest(v.lay.Alone))
	}
}

func (v *view) nearest(list []int) int {
	x := v.lay.Boxes[v.focus].Center().X
	best, bd := list[0], math.Inf(1)
	for _, u := range list {
		if d := math.Abs(v.lay.Boxes[u].Center().X - x); d < bd {
			best, bd = u, d
		}
	}
	return best
}

func (v *view) setFocus(u int) {
	if u == v.focus {
		return
	}
	v.focus = u
	v.focusAt = time.Now()
	v.flowUntil = v.focusAt.Add(6 * time.Second)
	v.follow(false)
}

// follow scrolls so the focused unit is on screen.
func (v *view) follow(now bool) {
	if v.lay == nil || v.focus < 0 {
		return
	}
	h := float64(v.area.H) * v.ch
	if v.lay.H <= h {
		v.camTo = -(h - v.lay.H) / 3
		if now {
			v.camY = v.camTo
		}
		return
	}
	b := v.lay.Boxes[v.focus]
	top, bottom := b.Y-v.unit*3, b.Y+b.H+v.unit*3
	switch {
	case top < v.camTo:
		v.camTo = max(0, top)
	case bottom > v.camTo+h:
		v.camTo = min(math.Max(0, v.lay.H-h), bottom-h)
	}
	if now {
		v.camY = v.camTo
	}
}

func (v *view) click(c screen.Click) {
	if v.lay == nil {
		return
	}
	h := float64(v.area.H) * v.ch
	p := Pt{(float64(c.X-v.area.X) + 0.5) * v.cw, (float64(c.Y-v.area.Y)+0.5)*v.ch + v.camY}
	switch c.Button {
	case 64, 65:
		// The wheel scrolls an overview taller than the pane.
		if v.lay.H > h {
			step := v.ch * 3
			if c.Button == 64 {
				step = -step
			}
			v.camTo = max(0, min(v.lay.H-h, v.camTo+step))
		}
	case 0:
		if i := v.boxAt(p, c); i >= 0 {
			if i == v.focus {
				v.enter()
				return
			}
			v.setFocus(i)
		}
	case 32, 35:
		// The pointer moved: the panel shows the box under it.
		v.hover = v.boxAt(p, c)
	}
}

// boxAt is the unit whose box is at p, or -1. Only the picture's cells count.
func (v *view) boxAt(p Pt, c screen.Click) int {
	if c.Y < v.area.Y || c.Y >= v.area.Y+v.area.H {
		return -1
	}
	for i, b := range v.lay.Boxes {
		if b.Has(p) {
			return i
		}
	}
	return -1
}

// openUnit shows the focused unit in an editor, over the pane: a function or
// type at its line, or else the largest file.
func (v *view) openUnit() {
	if v.focus < 0 || v.place.Session == "" {
		return
	}
	u := v.o.Units[v.focus]
	if n := v.g.Nodes[u.ID]; n != nil && (n.Kind == Func || n.Kind == Type) {
		v.openAt(Ref{n.Path, n.Line})
		return
	}
	var file *Node
	for _, m := range u.Members {
		walk(v.g, m, func(n *Node) {
			if n.Kind == File && (file == nil || n.Lines > file.Lines) {
				file = n
			}
		})
	}
	if file == nil {
		return
	}
	v.openAt(Ref{file.Path, 1})
}

func (v *view) openAt(at Ref) {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "nvim"
	}
	path := filepath.Join(v.root, at.Path)
	cmd := []string{"/bin/sh", "-c", fmt.Sprintf("cd %q && exec %s +%d %q", v.root, editor, max(1, at.Line), path)}
	if _, err := rex.Float(v.place, [4]float64{0.08, 0.06, 0.84, 0.88}, "anatomy-source", cmd, true); err != nil {
		v.say("could not open " + at.Path + ": " + err.Error())
	}
}

func (v *view) say(s string) {
	v.status, v.statusAt = s, time.Now()
}

// draw makes one frame: the text around the picture, and the picture.
func (v *view) draw() {
	if v.cols == 0 {
		return
	}
	now := time.Now()
	c := screen.NewCanvas(v.cols, v.rows, v.p.Bg)
	var out bytes.Buffer
	if v.o == nil || v.cw == 0 {
		v.drawLoading(c, now)
		v.term.Draw(c)
		return
	}
	v.checkFocus(now)
	v.poll(now)
	v.advanceFlow(now)
	v.advanceHistory(now)
	if v.animate(now) || v.worldDirty {
		v.worldDirty = false
		v.worldAt = now
		v.scene.Focus = v.focus
		v.scene.Appear, v.scene.Grow = v.reveal(now)
		if v.scene.Grow == nil && now.Sub(v.freshAt) < time.Second && len(v.fresh) > 0 {
			v.scene.Grow = make([]float64, len(v.o.Links))
			for li := range v.scene.Grow {
				v.scene.Grow[li] = 1
				if v.fresh[li] {
					v.scene.Grow[li] = screen.Since(v.freshAt, now, 900*time.Millisecond)
				}
			}
		}
		v.scene.Changed = make([]bool, len(v.o.Units))
		for u := range v.changed {
			v.scene.Changed[u] = true
		}
		v.scene.Ghosts = v.ghostPaths(now)
		v.scene.Touched = map[string]bool{}
		for path := range v.watch.touched {
			v.scene.Touched["f:"+path] = true
		}
		v.dress()
		v.scene.Lit, v.scene.LitE, v.scene.Dim = v.lit, v.litE, 0.62
		v.scene.DrawBase(v.world)
		v.full = true
	}
	v.compose(&out, now)
	os.Stdout.Write(out.Bytes())
	v.drawText(c, now)
	v.k.Place(c, v.area)
	v.term.Draw(c)
}

// checkFocus asks Rex about once a second whether the pane has the focus.
// Without it, nothing moves, so the view costs nothing in the background.
func (v *view) checkFocus(now time.Time) {
	if v.self == "" || v.place.Session == "" || now.Sub(v.checkedAt) < time.Second {
		return
	}
	v.checkedAt = now
	go func(session, block string) {
		v.focused.Store(rex.IsFocused(session, block))
	}(v.place.Session, v.self)
}

// reveal is how far each unit and link has appeared, while the overview
// builds itself on the first frames: strata from the top, then the links
// draw from their boxes to the boxes they depend on.
func (v *view) reveal(now time.Time) ([]float64, []float64) {
	d := now.Sub(v.born)
	if d > 2500*time.Millisecond {
		return nil, nil
	}
	appear := make([]float64, len(v.o.Units))
	for li, row := range v.lay.Order {
		for i, u := range row {
			at := time.Duration(li)*180*time.Millisecond + time.Duration(i)*40*time.Millisecond
			appear[u] = screen.Since(v.born.Add(at), now, 420*time.Millisecond)
		}
	}
	for i, u := range v.lay.Alone {
		at := time.Duration(len(v.lay.Order))*180*time.Millisecond + time.Duration(i)*40*time.Millisecond
		appear[u] = screen.Since(v.born.Add(at), now, 420*time.Millisecond)
	}
	grow := make([]float64, len(v.o.Links))
	for li, lk := range v.o.Links {
		// A link starts once both its boxes are mostly in.
		start := 0.0
		for _, u := range []int{lk.From, lk.To} {
			for layer, row := range v.lay.Order {
				for i, x := range row {
					if x == u {
						start = math.Max(start, float64(layer)*0.18+float64(i)*0.04+0.3)
					}
				}
			}
		}
		grow[li] = screen.Since(v.born.Add(time.Duration(start*float64(time.Second))), now, 700*time.Millisecond)
	}
	return appear, grow
}

// litTarget is how lit each unit should be: everything when nothing is
// focused; else the focused unit and what it links to directly.
func (v *view) litTarget() ([]float64, []float64) {
	units := make([]float64, len(v.o.Units))
	links := make([]float64, len(v.o.Links))
	if v.focus < 0 {
		for i := range units {
			units[i] = 1
		}
		for i := range links {
			links[i] = 1
		}
		return units, links
	}
	units[v.focus] = 1
	for li, lk := range v.o.Links {
		if lk.From == v.focus || lk.To == v.focus {
			links[li] = 1
			units[lk.From], units[lk.To] = 1, 1
		}
	}
	return units, links
}

// animate eases the lighting toward its target, and the camera toward
// where it should be. Either moving means the overview draws again.
func (v *view) animate(now time.Time) bool {
	units, links := v.modeTarget()
	ease := func(cur []float64, to []float64) bool {
		moved := false
		for i := range cur {
			d := to[i] - cur[i]
			if math.Abs(d) > 0.01 {
				cur[i] += d * 0.28
				moved = true
			} else if cur[i] != to[i] {
				cur[i] = to[i]
				moved = true
			}
		}
		return moved
	}
	if d := v.camTo - v.camY; math.Abs(d) > 0.5 {
		v.camY += d * 0.3
		v.full = true
	} else if v.camY != v.camTo {
		v.camY = v.camTo
		v.full = true
	}
	a, b := ease(v.lit, units), ease(v.litE, links)
	// New links grow for a second, ghosts of gone links fade, and in the
	// live view the marks of changed modules cool down, once a second.
	growing := now.Sub(v.freshAt) < 1100*time.Millisecond
	cooling := v.mode == mLive && len(v.changed) > 0 && now.Sub(v.worldAt) > time.Second
	return a || b || growing || cooling || now.Sub(v.born) < 2600*time.Millisecond
}

// ghostPaths draws the links that went away in the last fifteen seconds,
// between their boxes, if both are still there.
func (v *view) ghostPaths(now time.Time) [][]Pt {
	var out [][]Pt
	keep := v.ghosts[:0]
	for _, g := range v.ghosts {
		if now.Sub(g.at) > 15*time.Second {
			v.worldDirty = true
			continue
		}
		keep = append(keep, g)
		a, b := -1, -1
		for i, u := range v.o.Units {
			if u.ID == g.from {
				a = i
			}
			if u.ID == g.to {
				b = i
			}
		}
		if a < 0 || b < 0 {
			continue
		}
		p, q := v.lay.Boxes[a], v.lay.Boxes[b]
		s, e := Pt{p.Center().X, p.Y + p.H}, Pt{q.Center().X, q.Y}
		dy := (e.Y - s.Y) / 2
		out = append(out, Bezier(s, Pt{s.X, s.Y + dy}, Pt{e.X, e.Y - dy}, e))
	}
	v.ghosts = keep
	return out
}

// compose puts the part of the overview the camera sees into the frame,
// draws what moves on it, and writes the picture's changes.
func (v *view) compose(out *bytes.Buffer, now time.Time) {
	cy := int(v.camY)
	h := v.frame.H()
	copyRows := func(r image.Rectangle) {
		for y := r.Min.Y; y < r.Max.Y; y++ {
			wy := y + cy
			if wy < 0 || wy >= v.world.H() {
				row := v.frame.Img.Pix[v.frame.Img.PixOffset(r.Min.X, y):v.frame.Img.PixOffset(r.Max.X, y)]
				for i := 0; i < len(row); i += 4 {
					row[i], row[i+1], row[i+2], row[i+3] = v.p.Bg.R, v.p.Bg.G, v.p.Bg.B, 255
				}
				continue
			}
			src := v.world.Img.Pix[v.world.Img.PixOffset(r.Min.X, wy):v.world.Img.PixOffset(r.Max.X, wy)]
			copy(v.frame.Img.Pix[v.frame.Img.PixOffset(r.Min.X, y):], src)
		}
	}
	if v.full {
		copyRows(v.frame.Img.Rect)
	} else {
		for _, m := range v.marks {
			copyRows(m.Intersect(v.frame.Img.Rect))
		}
	}
	prev := v.marks
	v.marks = v.marks[:0:0]
	if v.mode == mFlow {
		v.marks = v.packet(float64(cy))
	} else if v.mode != mEvolve && v.focused.Load() && v.born.Add(1500*time.Millisecond).Before(now) {
		v.marks = v.flow(now, float64(cy), h)
	}
	if v.full || v.k.w != v.frame.W() || v.k.h != v.frame.H() || v.k.cols != v.area.W || v.k.rows != v.area.H {
		v.k.Full(out, v.frame.Img, v.area.W, v.area.H)
		v.full = false
		return
	}
	v.k.Patch(out, v.frame.Img, append(prev, v.marks...))
}

// flow draws the calls moving along the links: dots that run from a box to
// what it depends on, more on links with more calls. It returns where it
// drew.
func (v *view) flow(now time.Time, camY float64, h int) []image.Rectangle {
	var marks []image.Rectangle
	// The dots run for a few seconds after the focus moves, then fade, so a
	// pane left open stays still and costs nothing.
	left := v.flowUntil.Sub(now).Seconds()
	if left <= 0 {
		return nil
	}
	fade := math.Min(1, left)
	t := now.Sub(v.focusAt).Seconds()
	speed := v.unit * 7 // pixels a second
	for li, lk := range v.o.Links {
		// Only the focused unit's calls move, one dot on each: a picture
		// where everything moves says nothing, and each dot costs the
		// terminal a redraw of the tiles it crosses.
		if lk.From != v.focus && lk.To != v.focus {
			continue
		}
		path := v.lay.Paths[li]
		if len(path) < 2 || v.litE[li] < 0.3 {
			continue
		}
		total := Length(path)
		f := math.Mod(t*speed/total+float64(li)*0.137, 1)
		p, _ := Along(path, f)
		p.Y -= camY
		if p.Y < -20 || p.Y > float64(h)+20 {
			continue
		}
		// Fade in at the start and out at the end of the run.
		a := math.Min(1, math.Min(f, 1-f)*8) * v.litE[li] * fade
		col := v.theme.Role[Entry]
		rad := v.unit * 0.42
		v.frame.Glow(p, rad, col, 0.4*a)
		v.frame.Dot(p, v.unit*0.12, col.Mix(v.theme.Fg, 0.4), a)
		marks = append(marks, rectAround(p, rad))
	}
	return marks
}

// drawLoading shows the name and what the reading does, over a bar that
// sweeps while it works.
func (v *view) drawLoading(c *screen.Canvas, now time.Time) {
	p, t := v.p, v.theme
	y := c.H/2 - 2
	c.Center(0, y, c.W, "ANATOMY", screen.Fg(t.Role[Entry]).Strong())
	if v.blocked != "" {
		for i, ln := range wrapText(v.blocked, c.W-4) {
			c.Center(0, y+2+i, c.W, ln, screen.Fg(p.Dim))
		}
		c.Center(0, c.H-2, c.W, "any key closes", screen.Fg(p.Faint))
		return
	}
	c.Center(0, y+1, c.W, filepath.Base(v.root), screen.Fg(p.Fg).Strong())
	w := min(c.W-4, 40)
	x0 := (c.W - w) / 2
	sweep := math.Mod(now.Sub(v.started).Seconds()*0.8, 1.4) - 0.2
	for i := range w {
		f := float64(i) / float64(w)
		d := math.Abs(f - sweep)
		col := p.Line.Mix(t.Role[Entry], math.Max(0, 1-d*6))
		c.Set(x0+i, y+3, '━', screen.Fg(col))
	}
	stage, _ := v.stage.Load().(string)
	c.Center(0, y+5, c.W, stage, screen.Fg(p.Dim))
	c.Center(0, y+6, c.W, fmt.Sprintf("%.1fs", now.Sub(v.started).Seconds()), screen.Fg(p.Faint))
}

// drawText draws the header, the inspector and the keys.
func (v *view) drawText(c *screen.Canvas, now time.Time) {
	p := v.p
	t := v.theme
	// Header: the name, then as room allows the size and what each
	// language analyzer knows.
	x := 1
	x += c.Text(x, 0, "ANATOMY", screen.Fg(t.Role[Entry]).Strong())
	x += 2
	x += c.Text(x, 0, filepath.Base(v.root), screen.Fg(p.Fg).Strong(), c.W-x-1)
	for _, cr := range v.crumbs {
		x += c.Text(x, 0, " › ", screen.Fg(p.Faint))
		x += c.Text(x, 0, cr.name, screen.Fg(p.Fg), c.W-x-1)
	}
	files, lines := 0, 0
	for _, u := range v.o.Units {
		files += u.Files
		lines += u.Lines
	}
	stats := fmt.Sprintf("%d modules  %s lines", len(v.o.Units), short(lines))
	if len(v.crumbs) > 0 {
		stats = fmt.Sprintf("%d parts  %s lines", len(v.o.Units), short(lines))
	}
	if x+2+len(stats) < c.W {
		c.Right(c.W-1, 0, stats, screen.Fg(p.Faint))
		var langs []string
		for l := range v.g.Levels {
			langs = append(langs, l)
		}
		sort.Strings(langs)
		end := c.W - 1 - len(stats) - 3
		for _, l := range langs {
			s := l + " " + v.g.Levels[l].String()
			if x+2+len(s) > end {
				break
			}
			x += 2
			x += c.Text(x, 0, l, screen.Fg(p.Dim))
			x += c.Text(x, 0, " "+v.g.Levels[l].String(), screen.Fg(p.Faint))
		}
	}
	v.drawTabs(c, 1)
	ir := screen.Rect{X: 1, Y: v.area.Y + v.area.H, W: c.W - 2, H: inspectorRows}
	for x := 0; x < c.W; x++ {
		c.Set(x, ir.Y, '─', screen.Fg(p.Line))
	}
	switch {
	case v.searching:
		v.drawSearch(c, ir)
	case !v.drawModeInspector(c, ir):
		v.drawInspector(c, ir)
	}
	// Keys.
	y := c.H - 1
	if v.status != "" && now.Sub(v.statusAt) < 4*time.Second {
		c.Text(1, y, v.status, screen.Fg(p.Yellow))
		return
	}
	x = 1
	keys := [][2]string{{"←→↑↓", "move"}, {"enter", "go in"}, {"o", "source"}, {"/", "find"}, {"- +", "size"}, {"tab", "mode"}, {"esc", "back"}}
	if v.searching {
		keys = [][2]string{{"↑↓", "pick"}, {"enter", "go"}, {"esc", "cancel"}}
	}
	switch v.mode {
	case mFlow:
		keys = [][2]string{{"space", "play"}, {", .", "step"}, {"- +", "speed"}, {"enter", "from here"}, {"tab", "mode"}}
	case mHealth:
		keys = [][2]string{{"↑↓", "finding"}, {"enter", "open"}, {"tab", "mode"}, {"esc", "close"}}
	case mLive:
		keys = [][2]string{{"←→↑↓", "move"}, {"b", "compare with now"}, {"tab", "mode"}, {"esc", "close"}}
	case mEvolve:
		keys = [][2]string{{"space", "play"}, {", .", "step"}, {"- +", "speed"}, {"tab", "mode"}}
	}
	for _, k := range keys {
		x += c.Text(x, y, k[0], screen.Fg(p.Dim).Strong()) + 1
		x += c.Text(x, y, k[1], screen.Fg(p.Faint)) + 3
	}
}

// drawAnswer writes what the agent said, and the parts it lit.
func (v *view) drawAnswer(c *screen.Canvas, r screen.Rect) {
	p, t := v.p, v.theme
	y := r.Y + 1
	c.Set(r.X, y, '●', screen.Fg(t.Role[Decode]))
	c.Text(r.X+2, y, "from the agent", screen.Fg(t.Role[Decode]))
	c.Right(r.X+r.W, y, "esc clears", screen.Fg(p.Faint))
	y++
	for _, ln := range wrapText(v.answer.text, r.W) {
		if y >= r.Y+r.H-1 {
			break
		}
		c.Text(r.X, y, ln, screen.Fg(p.Fg))
		y++
	}
	var names []string
	for _, id := range v.answer.nodes {
		if n := v.g.Nodes[id]; n != nil {
			names = append(names, n.Name)
		}
	}
	if len(names) > 0 && y < r.Y+r.H {
		c.Text(r.X, y, "lit: "+strings.Join(names, ", "), screen.Fg(p.Faint), r.W)
	}
}

// drawTabs writes the modes, the current one lit, on row y; in a narrow
// pane only the current one, with its number.
func (v *view) drawTabs(c *screen.Canvas, y int) {
	p, t := v.p, v.theme
	total := 1
	for _, n := range modeNames {
		total += len(n) + 4
	}
	x := 1
	if total > c.W {
		x += c.Text(x, y, fmt.Sprintf("%d/%d ", v.mode+1, nModes), screen.Fg(p.Faint))
		x += c.Text(x, y, modeNames[v.mode], screen.Fg(t.Role[Entry]).Strong())
		x += 2
		c.Text(x, y, modeQuestion[v.mode], screen.Fg(p.Faint), c.W-x-1)
		return
	}
	for i, n := range modeNames {
		st := screen.Fg(p.Faint)
		if i == v.mode {
			st = screen.Fg(t.Role[Entry]).Strong()
		}
		x += c.Text(x, y, fmt.Sprint(i+1), screen.Fg(p.Line)) + 1
		x += c.Text(x, y, n, st)
		if i == mLive && len(v.changed) > 0 {
			c.Set(x, y, '•', screen.Fg(t.Role[Decode]))
		}
		x += 3
	}
}

// drawInspector writes what the focused unit is, what it does, and what it
// links to, with the places in the source that show it.
func (v *view) drawInspector(c *screen.Canvas, r screen.Rect) {
	p, t := v.p, v.theme
	if v.answer != nil && v.answer.text != "" {
		v.drawAnswer(c, r)
		return
	}
	ui := v.focus
	if v.hover >= 0 && v.hover < len(v.o.Units) {
		ui = v.hover
	}
	if ui < 0 {
		return
	}
	u := v.o.Units[ui]
	y := r.Y + 1
	x := r.X
	x += c.Text(x, y, u.Name, screen.Fg(p.Fg).Strong(), r.W)
	if u.Path != u.Name && x+2+len(u.Path) < r.X+r.W {
		x += 2
		x += c.Text(x, y, u.Path, screen.Fg(p.Faint))
	}
	funcs := 0
	for _, m := range u.Members {
		walk(v.g, m, func(n *Node) {
			if n.Kind == Func {
				funcs++
			}
		})
	}
	stats := fmt.Sprintf("%s lines  %d files  %d funcs  %d commits", short(u.Lines), u.Files, funcs, u.Churn)
	if n := v.g.Nodes[u.ID]; n != nil && (n.Kind == Func || n.Kind == Type) {
		stats = fmt.Sprintf("%s lines  %d branches  %s:%d", short(u.Lines), u.Complex, n.Path, n.Line)
	} else if u.Files == 1 {
		stats = fmt.Sprintf("%s lines  %d funcs  %d commits", short(u.Lines), funcs, u.Churn)
	}
	if x+2+len(stats) > r.X+r.W {
		y++
		c.Text(r.X, y, stats, screen.Fg(p.Dim), r.W)
	} else {
		c.Right(r.X+r.W, y, stats, screen.Fg(p.Dim))
	}
	y++
	if u.Doc != "" {
		c.Text(r.X, y, u.Doc, screen.Fg(p.Dim), r.W)
		y++
	}
	// Roles, with the line that shows each.
	x = r.X
	for _, rl := range u.roleList() {
		at := u.Roles[rl]
		s := fmt.Sprintf("%s:%d", at.Path, at.Line)
		need := len(rl.String()) + len(s) + 5
		if x+need > r.X+r.W {
			break
		}
		c.Set(x, y, '●', screen.Fg(t.Role[rl]))
		x += 2
		x += c.Text(x, y, rl.String(), screen.Fg(t.Role[rl]))
		x++
		x += c.Text(x, y, s, screen.Fg(p.Faint)) + 2
	}
	y++
	// What it depends on, and what depends on it, most used first.
	type dep struct {
		unit  int
		count int
		at    Ref
	}
	var outs, ins []dep
	for _, lk := range v.o.Links {
		var at Ref
		if len(lk.Refs) > 0 {
			at = lk.Refs[0]
		}
		if lk.From == ui {
			outs = append(outs, dep{lk.To, lk.Count, at})
		}
		if lk.To == ui {
			ins = append(ins, dep{lk.From, lk.Count, at})
		}
	}
	list := func(label string, deps []dep, col screen.RGB) {
		if y >= r.Y+r.H {
			return
		}
		sort.Slice(deps, func(i, j int) bool { return deps[i].count > deps[j].count })
		x := r.X
		x += c.Text(x, y, label, screen.Fg(col))
		x = r.X + 13
		if len(deps) == 0 {
			c.Text(x, y, "nothing", screen.Fg(p.Faint))
		}
		for i, d := range deps {
			name := v.o.Units[d.unit].Name
			s := fmt.Sprintf("×%d", d.count)
			if x+len(name)+len(s)+3 > r.X+r.W {
				c.Text(x, y, fmt.Sprintf("+%d", len(deps)-i), screen.Fg(p.Faint))
				break
			}
			x += c.Text(x, y, name, screen.Fg(p.Fg))
			x += c.Text(x+1, y, s, screen.Fg(p.Faint)) + 3
		}
		y++
	}
	list("depends on", outs, t.Role[Network])
	list("used by", ins, t.Role[Entry])
	if u.Cycle > 0 && y < r.Y+r.H {
		var others []string
		for i, o := range v.o.Units {
			if o.Cycle == u.Cycle && i != ui {
				others = append(others, o.Name)
			}
		}
		c.Text(r.X, y, "in a cycle with "+strings.Join(others, ", "), screen.Fg(t.Cycle), r.W)
		y++
	}
	// Evidence for the strongest link out.
	if len(outs) > 0 && y < r.Y+r.H {
		d := outs[0]
		c.Text(r.X, y, fmt.Sprintf("first use of %s at %s:%d", v.o.Units[d.unit].Name, d.at.Path, d.at.Line), screen.Fg(p.Faint), r.W)
	}
}
