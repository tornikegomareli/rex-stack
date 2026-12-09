package monitor

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// procargs builds a kern.procargs2 reply: argc, the executable's path, NUL
// padding, then argv and the environment.
func procargs(exe string, args ...string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(args)))
	b = append(b, exe...)
	b = append(b, 0, 0, 0)
	for _, a := range args {
		b = append(b, a...)
		b = append(b, 0)
	}
	return append(b, "TOKEN=secret\x00"...)
}

func TestParseArgs(t *testing.T) {
	cases := map[string][]byte{
		"claude":            procargs("/Users/x/.local/share/claude/versions/2.1.333", "claude", "--continue"),
		"node server.js":    procargs("/opt/homebrew/bin/node", "node", "--inspect", "/srv/app/server.js", "--port", "3000"),
		"python3.12 mcp.py": procargs("/usr/bin/python3.12", "python3.12", "mcp.py"),
		"zsh":               procargs("/bin/zsh", "-zsh"),
		"node":              procargs("/opt/homebrew/bin/node", "node", "-e", "1"),
	}
	for want, raw := range cases {
		if got := parseArgs(raw); got != want {
			t.Errorf("parseArgs: got %q, want %q", got, want)
		}
	}
}

func TestParseNet(t *testing.T) {
	pid, in, out, ok := parseNet("2.1.333.66808,325662,1349964,")
	if !ok || pid != 66808 || in != 325662 || out != 1349964 {
		t.Errorf("got %d %v %v %v", pid, in, out, ok)
	}
	if _, _, _, ok := parseNet(",bytes_in,bytes_out,"); ok {
		t.Error("the header is not a process")
	}
}

func TestFindAgents(t *testing.T) {
	var panes []pane
	add := func(block string, child int, app string, owner int, updated string) {
		p := pane{Block: block, Child: child, Cwd: "/work/" + block}
		if app != "" {
			p.Status = append(p.Status, struct {
				App       string `json:"effective_app"`
				State     string `json:"state"`
				UpdatedAt string `json:"updated_at"`
				Owner     *struct {
					Pid int `json:"pid"`
				} `json:"owner"`
			}{App: app, State: "working", UpdatedAt: updated, Owner: &struct {
				Pid int `json:"pid"`
			}{owner}})
		}
		panes = append(panes, p)
	}
	add("a", 10, "claude-code", 11, "2026-01-01T00:00:02Z")
	panes[0].Status = append(panes[0].Status, panes[0].Status[0])
	panes[0].Status[1].Owner = &struct {
		Pid int `json:"pid"`
	}{99} // an older report from a process that has ended
	panes[0].Status[1].UpdatedAt = "2026-01-01T00:00:01Z"
	add("b", 20, "", 0, "") // codex, found by name
	add("c", 30, "", 0, "") // a plain shell
	tree := map[int][]int{10: {11}, 20: {21}, 21: {22}, 30: {31}}
	names := map[int]string{10: "zsh", 11: "claude", 20: "zsh", 21: "bash", 22: "codex", 30: "zsh", 31: "vim"}
	alive := func(pid int) bool { _, ok := names[pid]; return ok }
	got := findAgents(panes, alive, func(pid int) []int { return tree[pid] }, func(pid int) string { return names[pid] })
	var out []string
	for _, a := range got {
		out = append(out, a.key+":"+a.app+":"+a.folder+":"+string(rune('0'+a.pid%10)))
	}
	if want := "a:claude:a:1 b:codex:b:2"; strings.Join(out, " ") != want {
		t.Errorf("got %v, want %s", out, want)
	}
}

func TestBraille(t *testing.T) {
	// One column of two samples, one row high: nothing, then the top.
	if got := braille([]float64{0, 10}, 10, 1, 1)[0]; got != string(rune(0x2800|0x08|0x10|0x20|0x80)) {
		t.Errorf("got %U", []rune(got))
	}
	// Two rows: half the top fills the bottom row only.
	rows := braille([]float64{5, 5}, 10, 1, 2)
	if rows[0] != "⠀" || rows[1] != "⣿" {
		t.Errorf("got %q", rows)
	}
	// A small value still shows one dot, and missing samples show none.
	if got := braille([]float64{0.1}, 100, 2, 1)[0]; got != "⠀⢀" {
		t.Errorf("got %q", got)
	}
}

func TestSize(t *testing.T) {
	cases := map[float64]string{0: "0", 820: "820", 4096: "4.0K", 12 * 1024: "12K", 1.2 * 1024 * 1024: "1.2M", 3 << 30: "3.0G"}
	for in, want := range cases {
		if got := size(in); got != want {
			t.Errorf("size(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestRows(t *testing.T) {
	c := &proc{pid: 4, name: "swift-frontend"}
	root := &proc{pid: 1, name: "claude", kids: []*proc{{pid: 2, name: "xcodebuild", kids: []*proc{c}}, {pid: 3, name: "node"}}}
	a := &agent{key: "a", root: root}
	m := &model{open: map[string]bool{"a": true}, shown: map[string]*shown{}, snap: &snapshot{agents: []*agent{a, {key: "b", root: &proc{pid: 9}}}}, h: 40}
	m.flatten()
	var got []string
	for _, r := range m.rows {
		if r.p == nil {
			got = append(got, "agent "+r.a.key)
		} else {
			got = append(got, r.prefix+r.p.name)
		}
	}
	want := []string{"agent a", "claude", "├ xcodebuild", "│ └ swift-frontend", "└ node", "agent b"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The cursor stays on swift-frontend when the rows change.
	m.moveTo(3)
	a.root.kids[0], a.root.kids[1] = a.root.kids[1], a.root.kids[0]
	m.flatten()
	m.restore()
	if r, _ := m.current(); r.p != c {
		t.Errorf("cursor moved to %+v", r.p)
	}
}

func keys(m *model) string {
	return strings.Join(m.order, " ")
}

func TestReorderWaitsForAClearLead(t *testing.T) {
	agents := map[string]*agent{}
	for _, k := range []string{"a", "b", "c"} {
		agents[k] = &agent{key: k, root: &proc{}}
	}
	m := &model{open: map[string]bool{}, shown: map[string]*shown{}}
	// The order follows the numbers on screen, so the numbers settle first,
	// as frames do between samples.
	sample := func(a, b, c float64) {
		agents["a"].cpu, agents["b"].cpu, agents["c"].cpu = a, b, c
		for _, ag := range agents {
			if s := m.shown[ag.key]; s != nil {
				s.v = row{a: ag}.target()
			}
		}
		m.snap = &snapshot{agents: []*agent{agents["a"], agents["b"], agents["c"]}}
		m.reorder(false)
		m.flatten()
	}
	sample(10, 50, 30)
	if keys(m) != "b c a" {
		t.Fatalf("first sample: %s", keys(m))
	}
	sample(10, 30, 32) // c is a little ahead of b: no swap
	if keys(m) != "b c a" {
		t.Errorf("small lead: %s", keys(m))
	}
	sample(60, 30, 32) // a is far ahead of both: it moves to the top
	if keys(m) != "a b c" {
		t.Errorf("clear lead: %s", keys(m))
	}
	m.sortBy = 1 // memory, all equal: a full sort keeps the given order
	m.reorder(true)
	if keys(m) != "a b c" {
		t.Errorf("full sort: %s", keys(m))
	}
}

func TestEase(t *testing.T) {
	v := 0.0
	if !ease(&v, 100, 100*time.Millisecond, 300*time.Millisecond, 0.02) || v < 20 || v > 35 {
		t.Errorf("after one step: %v", v)
	}
	for range 100 {
		ease(&v, 100, frame, 300*time.Millisecond, 0.02)
	}
	if v != 100 {
		t.Errorf("did not settle: %v", v)
	}
}

func TestProcessesUnfoldFromTheirAgent(t *testing.T) {
	a := &agent{key: "a", root: &proc{pid: 1, kids: []*proc{{pid: 2}}}}
	b := &agent{key: "b", root: &proc{pid: 3}}
	m := &model{open: map[string]bool{}, shown: map[string]*shown{}, snap: &snapshot{agents: []*agent{a, b}}}
	m.flatten()
	m.open["a"] = true
	m.flatten()
	if y := m.shown["a/2"].y; y != 0 {
		t.Errorf("a new process starts at its agent's line, got %v", y)
	}
	if y := m.shown["b"].y; y != 1 {
		t.Errorf("b starts where it was, got %v", y)
	}
	for range 60 {
		m.step(frame)
	}
	if m.shown["a/2"].y != 2 || m.shown["b"].y != 3 {
		t.Errorf("rows did not reach their lines: %v %v", m.shown["a/2"].y, m.shown["b"].y)
	}
}

func TestColor(t *testing.T) {
	cases := map[[2]string]string{
		{"3", "fg"}: "33", {"3", "bg"}: "43", {"8", "fg"}: "90", {"12", "bg"}: "104",
		{"208", "fg"}: "38;5;208", {"#102030", "bg"}: "48;2;16;32;48",
	}
	for in, want := range cases {
		if got := color(in[0], in[1] == "bg"); got != want {
			t.Errorf("color(%s, %s) = %q, want %q", in[0], in[1], got, want)
		}
	}
}
