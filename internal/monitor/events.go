package monitor

import (
	"fmt"
	"sort"
	"strconv"
	"time"
)

const maxEvents = 40

// event is a line in the events panel: a change in an agent or the machine.
type event struct {
	at        time.Time
	mark      string
	col       rgb
	who, text string // who is written bright, the text after it dim
}

// watch is what the last reading showed, to compare the next one with.
type watch struct {
	started  bool
	agents   map[string]seen
	pressure int
	cpuHigh  bool
}

type seen struct {
	name, state string
	ports       map[int]string // port, and the process that listens on it
	hot, big    bool           // over one core, over 2 GB
}

func (m *model) log(mark string, col rgb, who, text string) {
	m.events = append(m.events, event{at: time.Now(), mark: mark, col: col, who: who, text: text})
	if len(m.events) > maxEvents {
		m.events = m.events[len(m.events)-maxEvents:]
	}
}

// notice compares a reading with the last one, and logs what changed. A high
// reading must fall well back before it can be logged again.
func (m *model) notice(s *snapshot) {
	w, p := &m.watch, m.p
	now := map[string]seen{}
	for _, a := range s.agents {
		was, known := w.agents[a.key]
		cur := seen{name: a.app + " · " + a.folder, state: a.state, ports: map[int]string{}}
		walk(a.root, func(q *proc) {
			for _, port := range q.ports {
				cur.ports[port] = q.name
			}
		})
		cur.hot = a.cpu >= 100 || (was.hot && a.cpu >= 60)
		cur.big = a.mem >= 2<<30 || (was.big && a.mem >= 1536<<20)
		now[a.key] = cur
		if !w.started {
			continue
		}
		if !known {
			m.log("●", p.green, cur.name, "started")
			continue
		}
		if a.state != was.state {
			switch a.state {
			case "blocked", "waiting":
				m.log("▲", p.yellow, cur.name, "waits for you")
			case "error":
				m.log("✕", p.red, cur.name, "stopped on an error")
			case "idle", "done":
				if was.state == "working" {
					m.log("◆", p.accent, cur.name, "finished")
				}
			}
		}
		if cur.hot && !was.hot {
			m.log("▲", p.yellow, cur.name, percent(a.cpu)+" CPU")
		}
		if cur.big && !was.big {
			m.log("▲", p.yellow, cur.name, "uses "+size(float64(a.mem)))
		}
		for _, port := range sortedPorts(cur.ports) {
			if _, ok := was.ports[port]; !ok {
				m.log("◆", p.cyan, cur.ports[port], ":"+strconv.Itoa(port)+" listens")
			}
		}
		for _, port := range sortedPorts(was.ports) {
			if _, ok := cur.ports[port]; !ok {
				m.log("◇", p.dim, was.ports[port], ":"+strconv.Itoa(port)+" closed")
			}
		}
	}
	cpuHigh := s.cpu >= 0.85 || (w.cpuHigh && s.cpu >= 0.7)
	if w.started {
		for key, was := range w.agents {
			if _, ok := now[key]; !ok {
				m.log("○", p.dim, was.name, "ended")
			}
		}
		if s.mem.pressure != w.pressure && s.mem.pressure > 0 && w.pressure > 0 {
			mark, col := "▲", p.yellow
			switch s.mem.pressure {
			case 1:
				mark, col = "●", p.green
			case 4:
				col = p.red
			}
			m.log(mark, col, "memory pressure", pressureName(w.pressure)+" → "+pressureName(s.mem.pressure))
		}
		if cpuHigh && !w.cpuHigh {
			m.log("▲", p.yellow, "machine", fmt.Sprintf("CPU at %.0f%%", s.cpu*100))
		}
	} else {
		m.log("●", p.green, "", fmt.Sprintf("watching %d %s", len(s.agents), plural(len(s.agents), "agent", "agents")))
	}
	w.agents, w.pressure, w.cpuHigh, w.started = now, s.mem.pressure, cpuHigh, true
}

func sortedPorts(ports map[int]string) []int {
	var list []int
	for p := range ports {
		list = append(list, p)
	}
	sort.Ints(list)
	return list
}

func pressureName(level int) string {
	switch level {
	case 2:
		return "warning"
	case 4:
		return "critical"
	}
	return "normal"
}

// prune forgets the shown numbers of agents that ended.
func (m *model) prune(s *snapshot) {
	live := map[string]bool{}
	for _, a := range s.agents {
		live[a.key] = true
	}
	for k := range m.agentV {
		if !live[k] {
			delete(m.agentV, k)
		}
	}
}

// colorOf is an agent's color: the ramp in the list's order, so the busiest
// agents stand out. The rest share a gray, a step lighter than the machine's
// other use.
func (m *model) colorOf(a *agent) rgb {
	if i, ok := m.rank[a.key]; ok && i < len(m.p.ramp) {
		return m.p.ramp[i]
	}
	return m.p.fg.mix(m.p.bg, 0.55)
}
