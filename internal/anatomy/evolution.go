package anatomy

import (
	"bufio"
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// Snapshot is the architecture at one commit: which modules held source
// files, about how many lines, and which modules imported which. Only
// imports count, so a language whose links are known by name (Swift,
// Kotlin) shows its modules grow but no links.
type Snapshot struct {
	Commit  string
	Date    time.Time
	Subject string
	Lines   map[string]int     // module ID to lines
	Links   map[[2]string]bool // module IDs
}

// History reads up to n snapshots, evenly spread over the commits of the
// current branch, oldest first.
func History(root string, n int) ([]Snapshot, error) {
	out, err := exec.Command("git", "-C", root, "log", "--first-parent", "--format=%H %ct %s").Output()
	if err != nil {
		return nil, err
	}
	var commits []Snapshot
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.SplitN(line, " ", 3)
		if len(f) < 2 {
			continue
		}
		sec, _ := strconv.ParseInt(f[1], 10, 64)
		s := Snapshot{Commit: f[0], Date: time.Unix(sec, 0)}
		if len(f) == 3 {
			s.Subject = f[2]
		}
		commits = append(commits, s)
	}
	if len(commits) == 0 {
		return nil, fmt.Errorf("no commits")
	}
	// Oldest first, n of them, always with the first and the last.
	for i, j := 0, len(commits)-1; i < j; i, j = i+1, j-1 {
		commits[i], commits[j] = commits[j], commits[i]
	}
	var picked []Snapshot
	for k := range n {
		i := k * (len(commits) - 1) / max(1, n-1)
		if len(picked) > 0 && picked[len(picked)-1].Commit == commits[i].Commit {
			continue
		}
		picked = append(picked, commits[i])
	}
	r := &replay{root: root, specs: map[string][]string{}}
	for i := range picked {
		if err := r.read(&picked[i]); err != nil {
			return nil, err
		}
	}
	return picked, nil
}

// replay reads snapshots in order. It keeps what each file imports, so a
// commit costs reading only the files that changed since the last one.
type replay struct {
	root  string
	last  string              // the commit read last
	specs map[string][]string // what each file imports, as written
}

var goModule = regexp.MustCompile(`(?m)^module\s+(\S+)`)

// read lists the files of a commit with their sizes, reads the imports of
// the files that changed, and resolves every import against the files of
// that commit.
func (r *replay) read(s *Snapshot) error {
	out, err := exec.Command("git", "-C", r.root, "ls-tree", "-r", "-l", s.Commit).Output()
	if err != nil {
		return err
	}
	s.Lines, s.Links = map[string]int{}, map[[2]string]bool{}
	has := map[string]bool{}
	var files []string
	for _, line := range strings.Split(string(out), "\n") {
		tab := strings.IndexByte(line, '\t')
		if tab < 0 {
			continue
		}
		path := line[tab+1:]
		f := strings.Fields(line[:tab])
		if skipped(path) || testFile(path) {
			continue
		}
		has[path] = true
		if filepath.Base(path) == "go.mod" {
			files = append(files, path)
			continue
		}
		if filepath.Ext(path) != ".go" && langOf(path) == nil {
			continue
		}
		size, _ := strconv.Atoi(f[len(f)-1])
		s.Lines["m:"+filepath.Dir(path)] += max(1, size/40)
		files = append(files, path)
	}
	// Only the files that changed since the last commit read are read.
	want := files
	if r.last != "" {
		if diff, err := exec.Command("git", "-C", r.root, "diff", "--name-only", "--no-renames", r.last, s.Commit).Output(); err == nil {
			changed := map[string]bool{}
			for _, f := range strings.Split(strings.TrimSpace(string(diff)), "\n") {
				changed[f] = true
			}
			want = nil
			for _, f := range files {
				if changed[f] {
					want = append(want, f)
				}
			}
		}
	}
	for f := range r.specs {
		if !has[f] {
			delete(r.specs, f)
		}
	}
	for path, data := range catFiles(r.root, s.Commit, want) {
		switch {
		case filepath.Base(path) == "go.mod":
			r.specs[path] = nil
			if m := goModule.FindSubmatch(data); m != nil {
				r.specs[path] = []string{string(m[1])}
			}
		case filepath.Ext(path) == ".go":
			f, err := parser.ParseFile(token.NewFileSet(), path, data, parser.ImportsOnly)
			if err != nil {
				continue
			}
			var specs []string
			for _, imp := range f.Imports {
				specs = append(specs, strings.Trim(imp.Path.Value, `"`))
			}
			r.specs[path] = specs
		default:
			l := langOf(path)
			if l == nil || l.imports == nil {
				continue
			}
			var specs []string
			for _, line := range strings.Split(string(data), "\n") {
				for _, m := range l.imports.FindAllStringSubmatch(line, -1) {
					specs = append(specs, firstGroup(m))
				}
			}
			r.specs[path] = specs
		}
	}
	goMods := map[string]string{} // Go module path to its folder
	for path, specs := range r.specs {
		if filepath.Base(path) == "go.mod" && len(specs) == 1 {
			goMods[specs[0]] = filepath.Dir(path)
		}
	}
	var manifests []string
	for f := range has {
		if b := filepath.Base(f); b == "Cargo.toml" || b == "package.json" {
			manifests = append(manifests, f)
		}
	}
	pkgs := workspace(r.root, manifests, has)
	for path, specs := range r.specs {
		from := "m:" + filepath.Dir(path)
		if filepath.Ext(path) == ".go" {
			for _, ip := range specs {
				for mod, dir := range goMods {
					if ip == mod || strings.HasPrefix(ip, mod+"/") {
						if to := "m:" + filepath.Clean(filepath.Join(dir, strings.TrimPrefix(ip, mod))); to != from {
							s.Links[[2]string{from, to}] = true
						}
					}
				}
			}
			continue
		}
		l := langOf(path)
		if l == nil || l.resolve == nil {
			continue
		}
		for _, spec := range specs {
			target := l.resolve(path, spec, func(f string) bool { return has[f] }, pkgs)
			if to := "m:" + filepath.Dir(target); target != "" && to != from {
				s.Links[[2]string{from, to}] = true
			}
		}
	}
	r.last = s.Commit
	return nil
}

// catFiles reads files of a commit in one git process.
func catFiles(root, commit string, files []string) map[string][]byte {
	out := map[string][]byte{}
	if len(files) == 0 {
		return out
	}
	cmd := exec.Command("git", "-C", root, "cat-file", "--batch")
	var in bytes.Buffer
	for _, f := range files {
		in.WriteString(commit + ":" + f + "\n")
	}
	cmd.Stdin = &in
	data, err := cmd.Output()
	if err != nil {
		return out
	}
	r := bufio.NewReader(bytes.NewReader(data))
	for _, f := range files {
		header, err := r.ReadString('\n')
		if err != nil {
			break
		}
		fields := strings.Fields(header)
		if len(fields) < 3 {
			continue // missing
		}
		size, _ := strconv.Atoi(fields[2])
		body := make([]byte, size)
		if _, err := io.ReadFull(r, body); err != nil {
			break
		}
		r.ReadByte() // the newline after the contents
		out[f] = body
	}
	return out
}

// The Evolution mode plays the snapshots on the overview of modules: a
// module comes in when its first files do, a link when its first import
// does, and each box counts its lines at that commit.

func (v *view) startEvolution() {
	if len(v.crumbs) > 0 {
		v.crumbs = nil
		v.switchLevel("")
	}
	if v.history != nil || v.histLoading {
		v.histAt, v.histPlaying, v.histClock = 0, true, time.Now()
		return
	}
	v.histLoading = true
	go func(root string) {
		h, err := History(root, 16)
		if err != nil {
			h = []Snapshot{}
		}
		v.histReady <- h
	}(v.root)
}

func (v *view) historyLoaded(h []Snapshot) {
	v.history, v.histLoading = h, false
	v.histAt, v.histPlaying, v.histClock = 0, true, time.Now()
	v.worldDirty = true
}

// advanceHistory moves through the snapshots while they play, about one a
// second.
func (v *view) advanceHistory(now time.Time) {
	if v.mode != mEvolve || !v.histPlaying || len(v.history) == 0 {
		v.histClock = now
		return
	}
	before := int(v.histAt)
	v.histAt += now.Sub(v.histClock).Seconds() * v.speed / 0.9
	v.histClock = now
	if v.histAt >= float64(len(v.history)-1) {
		v.histAt = float64(len(v.history) - 1)
		v.histPlaying = false
	}
	if int(v.histAt) != before {
		v.worldDirty = true
	}
}

// snapshotSets is, for snapshot i, the units that exist and the links between
// units its imports make, on the top level.
func (v *view) snapshotSets(i int) (map[int]int, map[int]bool) {
	units, links := map[int]int{}, map[int]bool{}
	if i < 0 || i >= len(v.history) {
		return units, links
	}
	s := v.history[i]
	for id, n := range s.Lines {
		if u, ok := v.o.index[id]; ok {
			units[u] += n
		}
	}
	for k := range s.Links {
		a, okA := v.o.index[k[0]]
		b, okB := v.o.index[k[1]]
		if !okA || !okB || a == b {
			continue
		}
		if li := v.linkOf(a, b); li >= 0 {
			links[li] = true
		}
	}
	return units, links
}

func (v *view) evolveTarget(units, links []float64) {
	if len(v.history) == 0 {
		return
	}
	us, ls := v.snapshotSets(int(v.histAt))
	for u := range us {
		units[u] = 1
	}
	for li := range ls {
		links[li] = 1
	}
}

func (v *view) evolveDress() {
	s, t := v.scene, v.theme
	if len(v.history) == 0 {
		return
	}
	i := int(v.histAt)
	us, ls := v.snapshotSets(i)
	prevU, prevL := v.snapshotSets(i - 1)
	s.Badge, s.Tint, s.TintCol = make([]string, len(v.o.Units)), make([]float64, len(v.o.Units)), t.Role[Decode]
	for u, n := range us {
		s.Badge[u] = short(n)
		if _, ok := prevU[u]; !ok && i > 0 {
			s.Tint[u] = 1
		}
	}
	s.LinkCol = map[int]screen.RGB{}
	for li := range ls {
		if !prevL[li] && i > 0 {
			s.LinkCol[li] = t.Role[Decode]
		}
	}
}

// drawEvolution writes the commit shown, what came with it, and a line of
// the snapshots with the one shown lit.
func (v *view) drawEvolution(c *screen.Canvas, r screen.Rect) {
	p, t := v.p, v.theme
	y := r.Y + 1
	if v.histLoading || v.history == nil {
		c.Text(r.X, y, "Reading the history of the branch…", screen.Fg(p.Dim), r.W)
		return
	}
	if len(v.history) == 0 {
		c.Text(r.X, y, "No history to play: this folder has no commits.", screen.Fg(p.Dim), r.W)
		return
	}
	i := int(v.histAt)
	s := v.history[i]
	x := c.Text(r.X, y, s.Date.Format("2006-01-02"), screen.Fg(t.Role[Entry]).Strong()) + 2
	c.Text(r.X+x, y, s.Subject, screen.Fg(p.Fg), r.W-x)
	y++
	us, ls := v.snapshotSets(i)
	lines := 0
	for _, n := range us {
		lines += n
	}
	c.Text(r.X, y, fmt.Sprintf("%d modules  %d links  about %s lines  %s", len(us), len(ls), short(lines), s.Commit[:8]), screen.Fg(p.Dim), r.W)
	y++
	// What this commit brought, since the last snapshot.
	prevU, prevL := v.snapshotSets(i - 1)
	var news []string
	for u := range us {
		if _, ok := prevU[u]; !ok && i > 0 {
			news = append(news, "+ "+v.o.Units[u].Name)
		}
	}
	for li := range ls {
		if !prevL[li] && i > 0 {
			lk := v.o.Links[li]
			news = append(news, "+ "+v.o.Units[lk.From].Name+" → "+v.o.Units[lk.To].Name)
		}
	}
	for li := range prevL {
		if !ls[li] {
			lk := v.o.Links[li]
			news = append(news, "− "+v.o.Units[lk.From].Name+" → "+v.o.Units[lk.To].Name)
		}
	}
	if len(news) > 0 {
		c.Text(r.X, y, strings.Join(news, "   "), screen.Fg(t.Role[Decode]), r.W)
	}
	y += 2
	// The snapshots, as a line of marks.
	if y < r.Y+r.H {
		x := r.X
		for k := range v.history {
			ch, col := '·', p.Line
			if k < i {
				col = p.Dim
			}
			if k == i {
				ch, col = '●', t.Role[Entry]
			}
			c.Set(x, y, ch, screen.Fg(col))
			x += 2
		}
		c.Text(x+1, y, v.history[0].Date.Format("Jan 2")+" → "+v.history[len(v.history)-1].Date.Format("Jan 2, 2006"), screen.Fg(p.Faint), r.X+r.W-x-1)
	}
	c.Text(r.X, r.Y+r.H-1, "Modules and imports at each commit; links known only by name are not replayed.", screen.Fg(p.Faint), r.W)
}
