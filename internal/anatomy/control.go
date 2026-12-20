package anatomy

import (
	_ "embed"

	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// An agent, or a person at a shell, can drive an open view: show a module or
// function, light a set of parts, follow a function's calls, change the mode,
// and write an answer under the picture. This is how a question in words
// becomes a picture: the agent beside the pane reads the code, then shows
// its answer here.

//go:embed SKILL.md
var skill string

// Setup installs the skill that teaches an agent to show its answers in the
// view, for Claude Code, Codex and pi. bin is the rexstack program, which
// the skill names. It returns the folders it wrote.
func Setup(bin string) ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	body := strings.ReplaceAll(skill, "REXSTACK", "'"+bin+"'")
	var wrote []string
	for _, dir := range []string{".claude/skills", ".codex/skills", ".pi/agent/skills"} {
		d := filepath.Join(home, dir, "rex-anatomy")
		if err := os.MkdirAll(d, 0o755); err != nil {
			return wrote, err
		}
		if err := os.WriteFile(filepath.Join(d, "SKILL.md"), []byte(body), 0o644); err != nil {
			return wrote, err
		}
		wrote = append(wrote, d)
	}
	return wrote, nil
}

// Request is what rexstack anatomy show sends to the view of a repository.
type Request struct {
	Focus string   `json:"focus,omitempty"` // a module, file, type or function to go to
	Flow  string   `json:"flow,omitempty"`  // a function to follow in Flow
	Mode  string   `json:"mode,omitempty"`  // a mode by name
	Light []string `json:"light,omitempty"` // parts to light, by name or path
	Say   string   `json:"say,omitempty"`   // an answer to show under the picture
	Clear bool     `json:"clear,omitempty"` // remove the answer and the lights
}

// Reply says what the view found of a request's names.
type Reply struct {
	OK      bool     `json:"ok"`
	Found   []string `json:"found,omitempty"`
	Missing []string `json:"missing,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// sockPath is where the view of root listens.
func sockPath(root string) string {
	sum := sha1.Sum([]byte(root))
	return filepath.Join(filepath.Dir(cacheFile(root)), hex.EncodeToString(sum[:8])+".sock")
}

type pending struct {
	req   Request
	reply chan Reply
}

// listen takes requests for the view until it closes.
func (v *view) listen() func() {
	path := sockPath(v.root)
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.Remove(path)
	l, err := net.Listen("unix", path)
	if err != nil {
		return func() {}
	}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(10 * time.Second))
				var req Request
				if json.NewDecoder(bufio.NewReader(conn)).Decode(&req) != nil {
					return
				}
				p := pending{req, make(chan Reply, 1)}
				v.requests <- p
				json.NewEncoder(conn).Encode(<-p.reply)
			}()
		}
	}()
	return func() {
		l.Close()
		os.Remove(path)
	}
}

// Send gives a request to the open view of the repository at dir.
func Send(dir string, req Request) (Reply, error) {
	root, _ := filepath.Abs(RepoRoot(dir))
	conn, err := net.DialTimeout("unix", sockPath(root), 2*time.Second)
	if err != nil {
		return Reply{}, errors.New("no Anatomy view is open for " + root + ": open it with ctrl+p x")
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Reply{}, err
	}
	var rep Reply
	if err := json.NewDecoder(conn).Decode(&rep); err != nil {
		return Reply{}, err
	}
	return rep, nil
}

// answer is what an agent showed: parts lit and words under the picture.
type answer struct {
	text  string
	nodes []string // the parts lit, as node IDs
	at    time.Time
}

// find resolves a name to the node it most likely means: an ID; a module by
// its name or folder; a file by its path or name; else the best match of a
// search, by a prefix or a part of the name, never by scattered letters.
func (v *view) find(name string) *Node {
	name = strings.TrimSpace(name)
	if n := v.g.Nodes[name]; n != nil {
		return n
	}
	q := strings.ToLower(strings.TrimSuffix(name, "/"))
	var best *Node
	better := func(n *Node) bool {
		return best == nil || n.Kind < best.Kind || n.Kind == best.Kind && len(n.Path) < len(best.Path) || n.Kind == best.Kind && len(n.Path) == len(best.Path) && n.ID < best.ID
	}
	for _, n := range v.g.Nodes {
		if n.External || n.Kind > File {
			continue
		}
		path := strings.ToLower(n.Path)
		if path == q || strings.HasSuffix(path, "/"+q) || strings.ToLower(n.Name) == q && n.Kind == Module {
			if better(n) {
				best = n
			}
		}
	}
	if best != nil {
		return best
	}
	for _, h := range search(v.g, name) {
		if h.score >= 200 {
			return h.n
		}
	}
	return nil
}

// apply does what a request asks, and says what it found.
func (v *view) apply(req Request) Reply {
	if v.blocked != "" {
		return Reply{Error: v.blocked}
	}
	if v.g == nil {
		return Reply{Error: "the view is still reading the repository"}
	}
	var rep Reply
	note := func(name string, n *Node) {
		if n == nil {
			rep.Missing = append(rep.Missing, name)
			return
		}
		where := n.Path
		if n.Line > 0 {
			where += ":" + itoa(n.Line)
		}
		rep.Found = append(rep.Found, n.Kind.String()+" "+n.Name+" "+where)
	}
	if req.Clear {
		v.answer = nil
		v.worldDirty = true
	}
	if req.Mode != "" {
		found := false
		for i, m := range modeNames {
			if strings.EqualFold(m, req.Mode) || strings.EqualFold(m[:min(len(m), len(req.Mode))], req.Mode) {
				v.setMode(i)
				found = true
				break
			}
		}
		if !found {
			rep.Missing = append(rep.Missing, "mode "+req.Mode)
		}
	}
	if req.Focus != "" {
		n := v.find(req.Focus)
		note(req.Focus, n)
		if n != nil {
			v.focusNode(n.ID)
		}
	}
	if len(req.Light) > 0 || req.Say != "" {
		a := &answer{text: req.Say, at: time.Now()}
		for _, name := range req.Light {
			n := v.find(name)
			note(name, n)
			if n != nil {
				a.nodes = append(a.nodes, n.ID)
			}
		}
		v.answer = a
		if v.mode != mArch && v.mode != mFlow {
			v.setMode(mArch)
		}
		v.worldDirty = true
	}
	if req.Flow != "" {
		n := v.find(req.Flow)
		note(req.Flow, n)
		if n != nil && n.Kind == Func {
			v.crumbs = nil
			v.switchLevel("")
			v.setMode(mFlow)
			v.startFlow(n.ID)
		} else if n != nil {
			rep.Missing = append(rep.Missing, req.Flow+" is a "+n.Kind.String()+", not a function")
		}
	}
	rep.OK = len(rep.Missing) == 0
	return rep
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// answerTarget lights the units that hold the parts of the answer.
func (v *view) answerTarget(units, links []float64) {
	set := map[int]bool{}
	for _, id := range v.answer.nodes {
		if u := v.o.UnitOf(v.g, id); u >= 0 {
			set[u] = true
		}
	}
	if len(set) == 0 {
		return
	}
	for i := range units {
		units[i] = 0
		if set[i] {
			units[i] = 1
		}
	}
	for li, lk := range v.o.Links {
		links[li] = 0
		if set[lk.From] && set[lk.To] {
			links[li] = 1
		}
	}
}
