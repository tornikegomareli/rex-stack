package monitor

import (
	"encoding/binary"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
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

func TestSize(t *testing.T) {
	cases := map[float64]string{0: "0", 820: "820", 4096: "4.0K", 12 * 1024: "12K", 1.2 * 1024 * 1024: "1.2M", 3 << 30: "3.0G"}
	for in, want := range cases {
		if got := size(in); got != want {
			t.Errorf("size(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestMix(t *testing.T) {
	a, b := hex("#59ca98"), hex("#dd6866")
	if a.mix(b, 0) != a || a.mix(b, 1) != b {
		t.Error("the ends of a mix are its colors")
	}
	if hex("#102030") != (rgb{16, 32, 48}) {
		t.Error("hex")
	}
	// OKLab keeps the middle of green and red bright, where sRGB turns muddy.
	mid := a.mix(b, 0.5)
	if int(mid.r)+int(mid.g)+int(mid.b) < 300 {
		t.Errorf("the middle is dark: %v", mid)
	}
}

func TestCanvas(t *testing.T) {
	c := newCanvas(10, 2, rgb{})
	red := fg(rgb{255, 0, 0})
	if n := c.text(0, 0, "abcdefghijkl", red); n != 10 || c.at(9, 0).ch != '…' {
		t.Errorf("text is cut with an ellipsis: %d %q", n, c.at(9, 0).ch)
	}
	c.text(0, 1, "ab", red)
	out := c.render()
	if strings.Count(out, "38;2;255;0;0") != 2 {
		t.Errorf("one color code a run: %q", out)
	}
	c.fill(0, 1, 10, 1, rgb{1, 2, 3})
	c.text(0, 1, "x", red)
	if !c.at(0, 1).st.hasBg {
		t.Error("text on a filled area keeps the fill")
	}
}

// agentWith builds an agent whose process tree is claude › zsh › xcodebuild,
// with node beside zsh.
func agentWith(key string, cpu float64) *agent {
	root := &proc{pid: 10, start: 1, name: "claude"}
	zsh := &proc{pid: 11, start: 1, name: "zsh", parent: root}
	xc := &proc{pid: 12, start: 1, name: "xcodebuild", parent: zsh, cpu: cpu}
	node := &proc{pid: 13, start: 1, name: "node", parent: root}
	zsh.kids, root.kids = []*proc{xc}, []*proc{zsh, node}
	return &agent{key: key, app: "claude", folder: key, root: root, cpu: cpu}
}

func TestRows(t *testing.T) {
	m := newModel(palette{}, Options{})
	m.h = 50
	m.open["a"] = true
	m.take(&snapshot{agents: []*agent{agentWith("a", 50), agentWith("b", 1)}})
	var got []string
	for _, r := range m.rows {
		if r.p == nil {
			got = append(got, "agent "+r.a.key)
		} else {
			got = append(got, r.prefix+r.p.name)
		}
	}
	want := []string{"agent a", "claude", "├ zsh", "│ └ xcodebuild", "└ node", "agent b"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// A process unfolds from its agent's line.
	if y := m.shown[m.rowKey(m.rows[3])].y; y != 0 {
		t.Errorf("xcodebuild starts on its agent's line, got %v", y)
	}
	for range 40 {
		m.step(frame)
	}
	if y := m.shown[m.rowKey(m.rows[3])].y; y != 3 {
		t.Errorf("xcodebuild reaches its line, got %v", y)
	}
}

func TestOrderWaitsForAClearLead(t *testing.T) {
	m := newModel(palette{}, Options{})
	m.h = 50
	a, b, c := agentWith("a", 10), agentWith("b", 50), agentWith("c", 30)
	sample := func(x, y, z float64) {
		a.cpu, b.cpu, c.cpu = x, y, z
		for _, ag := range []*agent{a, b, c} {
			if s := m.shown["a"+ag.key]; s != nil {
				s.v = agentMetrics(ag) // as if the numbers had settled
			}
		}
		m.take(&snapshot{agents: []*agent{a, b, c}})
	}
	order := func() string { return strings.Join(m.orders[agentsView], " ") }
	sample(10, 50, 30)
	if order() != "b c a" {
		t.Fatalf("first: %s", order())
	}
	sample(10, 30, 32)
	if order() != "b c a" {
		t.Errorf("a small lead keeps the order: %s", order())
	}
	sample(60, 30, 32)
	if order() != "a b c" {
		t.Errorf("a clear lead moves to the top: %s", order())
	}
}

func TestViewsKeepTheSelection(t *testing.T) {
	m := newModel(palette{}, Options{})
	m.h = 50
	m.open["a"] = true
	m.take(&snapshot{agents: []*agent{agentWith("a", 50)}})
	m.moveTo(3) // xcodebuild
	m.switchTo(procsView)
	if r, _ := m.current(); r.p == nil || r.p.name != "xcodebuild" {
		t.Errorf("the processes view selects xcodebuild, got %+v", r.p)
	}
	m.switchTo(agentsView)
	if r, _ := m.current(); r.p == nil || r.p.name != "xcodebuild" {
		t.Errorf("back in agents, xcodebuild stays selected, got %+v", r.p)
	}
}

func TestKillOnAnAgentKeepsTheAgent(t *testing.T) {
	m := newModel(palette{}, Options{})
	m.h = 50
	m.take(&snapshot{agents: []*agent{agentWith("a", 50)}})
	m.moveTo(0)
	m.askKill(syscall.SIGTERM)
	if m.ask == nil || len(m.ask.targets) != 2 || m.ask.count != 3 {
		t.Fatalf("the agent's two children and xcodebuild: %+v", m.ask)
	}
	for _, p := range m.ask.targets {
		if p.name == "claude" {
			t.Error("the agent itself is not a target")
		}
	}
}

func TestSignalTree(t *testing.T) {
	// A shell with two children, as an agent's tool would start.
	cmd := exec.Command("/bin/sh", "-c", "sleep 30 & sleep 30 & wait")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	time.Sleep(200 * time.Millisecond)
	entries, err := table()
	if err != nil {
		t.Fatal(err)
	}
	byPid := map[int]entry{}
	for _, e := range entries {
		byPid[e.id.pid] = e
	}
	node := func(pid int) *proc { e := byPid[pid]; return &proc{pid: pid, start: e.id.start, ppid: e.ppid} }
	root := node(cmd.Process.Pid)
	for _, e := range entries {
		if e.ppid == root.pid {
			root.kids = append(root.kids, node(e.id.pid))
		}
	}
	if len(root.kids) != 2 {
		t.Fatalf("want two sleeps, got %d", len(root.kids))
	}
	// A pid whose start time does not match is another process: refused.
	if sent, refused := signalTree(&proc{pid: root.pid, start: 1}, syscall.SIGTERM); sent != 0 || refused != 1 {
		t.Errorf("a stale pid: sent %d refused %d", sent, refused)
	}
	if sent, refused := signalTree(&proc{pid: 1}, syscall.SIGTERM); sent != 0 || refused != 1 {
		t.Errorf("launchd: sent %d refused %d", sent, refused)
	}
	if sent, refused := signalTree(root, syscall.SIGTERM); sent != 3 || refused != 0 {
		t.Errorf("the tree: sent %d refused %d", sent, refused)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Error("the shell did not end")
	}
	time.Sleep(100 * time.Millisecond)
	for _, k := range root.kids {
		if syscall.Kill(k.pid, 0) == nil {
			if e, err := unix.SysctlKinfoProc("kern.proc.pid", k.pid); err == nil && e.Proc.P_stat != 5 { // 5: zombie
				t.Errorf("sleep %d still runs", k.pid)
			}
		}
	}
}

func TestNewRowsGoInAtTheirPlace(t *testing.T) {
	m := newModel(palette{}, Options{})
	a, b := agentWith("a", 50), agentWith("b", 10)
	m.take(&snapshot{agents: []*agent{a, b}})
	c := agentWith("c", 12) // too small a lead to pass b, but new rows skip that wait
	m.take(&snapshot{agents: []*agent{a, b, c}})
	if got := strings.Join(m.orders[agentsView], " "); got != "a c b" {
		t.Errorf("c goes between a and b: %s", got)
	}
}
