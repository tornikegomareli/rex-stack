package monitor

import (
	"runtime"
	"sort"
	"time"
)

const (
	every      = 500 * time.Millisecond // how often to read the processes
	keep       = 600                    // samples of history: 5 minutes
	netEvery   = time.Second            // how often to run nettop
	panesEvery = 3 * time.Second        // how often to ask Rex for the panes
)

// proc is one process and what it uses now. Rates are per second; cpu is a
// percentage of one core, as in Activity Monitor.
type proc struct {
	pid              int
	name             string
	cpu, read, write float64
	in, out          float64
	mem              uint64
	ports            []int
	kids             []*proc
}

// agent is a pane's agent, with every process under it added up.
type agent struct {
	key, app, folder, session, state string
	root                             *proc
	cpu, read, write, in, out        float64
	mem                              uint64
	ports                            []int
	cpuHist, memHist                 []float64
}

// snapshot is one sample of every agent and of the whole machine.
type snapshot struct {
	agents            []*agent
	cpu               float64 // share of all cores, 0 to 1
	cpuHist           []float64
	memUsed, memTotal uint64
	cores             int
	err               error
}

type history struct{ cpu, mem []float64 }

type sampler struct {
	prev     map[ident]usage
	prevNet  map[ident][2]float64 // byte totals at the last nettop run
	netRates map[ident][2]float64 // bytes per second since the run before
	netAt    time.Time
	names    map[ident]string
	prevAt   time.Time
	host     [2]uint64
	cpu      float64 // the last machine reading
	hostHist []float64
	hist     map[string]*history
	panes    []pane
	panesAt  time.Time
	panesErr error
}

func newSampler() *sampler {
	return &sampler{prev: map[ident]usage{}, prevNet: map[ident][2]float64{}, netRates: map[ident][2]float64{},
		names: map[ident]string{}, hist: map[string]*history{}}
}

func push(h []float64, v float64) []float64 {
	h = append(h, v)
	if len(h) > keep {
		h = h[len(h)-keep:]
	}
	return h
}

func (s *sampler) sample() *snapshot {
	now := time.Now()
	if now.Sub(s.panesAt) >= panesEvery {
		s.panes, s.panesErr = listPanes()
		s.panesAt = now
	}
	dt := now.Sub(s.prevAt).Seconds()
	first := s.prevAt.IsZero()
	s.prevAt = now

	snap := &snapshot{cores: runtime.NumCPU(), err: s.panesErr}
	// The system's tick counts sometimes don't move in half a second. Then the
	// last reading holds, and the counts are kept for the next sample.
	busy, total := hostCPU()
	snap.cpu = s.cpu
	if !first && total > s.host[1] {
		snap.cpu = float64(busy-s.host[0]) / float64(total-s.host[1])
		s.cpu = snap.cpu
		s.hostHist = push(s.hostHist, snap.cpu)
		s.host = [2]uint64{busy, total}
	} else if first {
		s.host = [2]uint64{busy, total}
	}
	snap.cpuHist = append([]float64(nil), s.hostHist...)
	snap.memUsed, snap.memTotal = hostMemory()

	entries, err := table()
	if err != nil {
		snap.err = err
		return snap
	}
	byPid := map[int]ident{}
	kids := map[int][]int{}
	for _, e := range entries {
		byPid[e.id.pid] = e.id
		kids[e.ppid] = append(kids[e.ppid], e.id.pid)
	}
	alive := func(pid int) bool { _, ok := byPid[pid]; return ok }
	children := func(pid int) []int {
		if pid == 0 {
			return nil // launchd's parent is 0, and every process is under launchd
		}
		return kids[pid]
	}
	name := func(pid int) string {
		id := byPid[pid]
		n, ok := s.names[id]
		if !ok {
			n = procName(pid)
			s.names[id] = n
		}
		return n
	}

	refs := findAgents(s.panes, alive, children, name)
	// nettop costs more than the rest, so it runs once a second, and the rates
	// it gives hold until the next run.
	var net map[int][2]float64
	prevNet, netDt := s.prevNet, now.Sub(s.netAt).Seconds()
	if now.Sub(s.netAt) >= netEvery {
		net = netTotals()
		s.netAt = now
		prevNet = map[ident][2]float64{}
		s.netRates = map[ident][2]float64{}
	}
	prev := map[ident]usage{}
	var build func(pid int, ports map[int][]int) *proc
	build = func(pid int, ports map[int][]int) *proc {
		id := byPid[pid]
		p := &proc{pid: pid, name: name(pid), ports: ports[pid]}
		if u, ok := readUsage(pid); ok {
			prev[id] = u
			p.mem = u.mem
			if was, ok := s.prev[id]; ok && dt > 0 {
				p.cpu = max(0, u.cpu-was.cpu) / (dt * 1e9) * 100
				p.read = float64(u.read-min(u.read, was.read)) / dt
				p.write = float64(u.write-min(u.write, was.write)) / dt
			}
		}
		if t, ok := net[pid]; ok {
			prevNet[id] = t
			if was, ok := s.prevNet[id]; ok && netDt > 0 {
				s.netRates[id] = [2]float64{max(0, t[0]-was[0]) / netDt, max(0, t[1]-was[1]) / netDt}
			}
		}
		r := s.netRates[id]
		p.in, p.out = r[0], r[1]
		// Children in the order they started, so rows don't trade places.
		kids := append([]int(nil), children(pid)...)
		sort.Ints(kids)
		for _, k := range kids {
			p.kids = append(p.kids, build(k, ports))
		}
		return p
	}

	seen := map[string]bool{}
	for _, r := range refs {
		a := &agent{key: r.key, app: r.app, folder: r.folder, session: r.session, state: r.state}
		a.root = build(r.pid, r.ports)
		var add func(p *proc)
		add = func(p *proc) {
			a.cpu += p.cpu
			a.mem += p.mem
			a.read += p.read
			a.write += p.write
			a.in += p.in
			a.out += p.out
			a.ports = append(a.ports, p.ports...)
			for _, k := range p.kids {
				add(k)
			}
		}
		add(a.root)
		sort.Ints(a.ports)
		h := s.hist[r.key]
		if h == nil {
			h = &history{}
			s.hist[r.key] = h
		}
		if !first {
			h.cpu = push(h.cpu, a.cpu)
			h.mem = push(h.mem, float64(a.mem))
		}
		a.cpuHist = append([]float64(nil), h.cpu...)
		a.memHist = append([]float64(nil), h.mem...)
		seen[r.key] = true
		snap.agents = append(snap.agents, a)
	}
	for k := range s.hist {
		if !seen[k] {
			delete(s.hist, k)
		}
	}
	s.prev, s.prevNet = prev, prevNet
	for id := range s.names {
		if _, ok := prev[id]; !ok && byPid[id.pid] != id {
			delete(s.names, id)
		}
	}
	return snap
}
