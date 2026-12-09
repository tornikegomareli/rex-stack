package monitor

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/tornikegomareli/rex-stack/internal/rex"
)

// One Lua script reads every terminal pane of every session, with what its
// agent reported to Rex and the ports its programs listen on.
const panesLua = `
local function list(t) return t and #t > 0 and t or nil end
local out = {}
for _, s in ipairs(rex.call("session.list", {}).sessions or {}) do
  rex.call("session.attach", { session_id = s.session_id })
  local view = rex.call("session.view", { session_id = s.session_id })
  local function call(block, method)
    return rex.call("block.method", { session_id = s.session_id, block_id = block, method = method })
  end
  for _, w in ipairs(view and view.windows or {}) do
    for _, l in ipairs(w.layers or {}) do
      for _, b in ipairs(l.blocks or {}) do
        if b.flavor == "com.superlogical.terminal.shell" and b.label ~= "monitor" then
          local p = call(b.block_id, "process")
          if p and p.child then
            local st = call(b.block_id, "program_status")
            local ports = call(b.block_id, "ports")
            out[#out + 1] = { session = s.label or "", block = b.block_id, child = p.child.pid,
              cwd = p.foreground and p.foreground.cwd or "",
              status = list(st and st.records), ports = list(ports and ports.ports) }
          end
        end
      end
    end
  end
end
return { panes = list(out) }
`

type pane struct {
	Session string `json:"session"`
	Block   string `json:"block"`
	Child   int    `json:"child"`
	Cwd     string `json:"cwd"`
	Status  []struct {
		App       string `json:"effective_app"`
		State     string `json:"state"`
		UpdatedAt string `json:"updated_at"`
		Owner     *struct {
			Pid int `json:"pid"`
		} `json:"owner"`
	} `json:"status"`
	Ports []struct {
		Port int `json:"port"`
		Pid  int `json:"pid"`
	} `json:"ports"`
}

func listPanes() ([]pane, error) {
	bin, err := rex.Bin()
	if err != nil {
		return nil, err
	}
	out, err := exec.Command(bin, "do", "-e", panesLua).Output()
	if err != nil {
		return nil, err
	}
	var res struct {
		Panes []pane `json:"panes"`
	}
	return res.Panes, json.Unmarshal(out, &res)
}

// Agents that don't report to Rex are found by their process name.
var agentNames = map[string]bool{
	"claude": true, "codex": true, "opencode": true, "gemini": true, "aider": true,
	"amp": true, "goose": true, "cursor-agent": true, "droid": true, "crush": true,
}

// agentRef is an agent that a pane runs.
type agentRef struct {
	key, app, folder, session, state string
	pid                              int
	ports                            map[int][]int // pid: ports
}

// findAgents picks the agent process of each pane. alive says whether a pid
// runs, kids lists a process's children, and name names a process.
func findAgents(panes []pane, alive func(int) bool, kids func(int) []int, name func(int) string) []agentRef {
	var out []agentRef
	for _, p := range panes {
		a := agentRef{key: p.Block, session: p.Session, folder: filepath.Base(p.Cwd), ports: map[int][]int{}}
		// The newest report names the agent and its process.
		sort.SliceStable(p.Status, func(i, j int) bool { return p.Status[i].UpdatedAt > p.Status[j].UpdatedAt })
		for _, s := range p.Status {
			if s.App == "" {
				continue
			}
			// Claude Code reports itself as claude-code.
			a.app, a.state = strings.TrimSuffix(s.App, "-code"), s.State
			if s.Owner != nil && alive(s.Owner.Pid) {
				a.pid = s.Owner.Pid
			}
			break
		}
		if a.pid == 0 {
			a.pid = search(p.Child, kids, func(pid int) bool { return agentNames[name(pid)] })
			if a.pid != 0 && a.app == "" {
				a.app = name(a.pid)
			}
		}
		if a.pid == 0 {
			continue
		}
		for _, port := range p.Ports {
			a.ports[port.Pid] = append(a.ports[port.Pid], port.Port)
		}
		out = append(out, a)
	}
	return out
}

// search finds the first process under root, root included, that match takes.
func search(root int, kids func(int) []int, match func(int) bool) int {
	queue := []int{root}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if match(pid) {
			return pid
		}
		queue = append(queue, kids(pid)...)
	}
	return 0
}
