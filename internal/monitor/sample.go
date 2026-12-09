package monitor

import (
	"sort"
	"time"
)

// The monitor reads each agent's processes 10 times a second, and each rate is
// the average over the last second. So every reading moves the numbers a
// little, and they flow instead of jumping at each sample. Work that costs more
// runs less often.
const (
	every      = 100 * time.Millisecond // how often to read the agents' processes
	window     = time.Second            // rates are averages over this time
	tableEvery = time.Second            // how often to read the process table
	netEvery   = time.Second            // how often to run nettop
	panesEvery = 3 * time.Second        // how often to ask Rex for the panes
)

// proc is one process and what it uses now. Rates are per second; cpu is a
// percentage of one core, as in Activity Monitor.
type proc struct {
	pid, ppid        int
	start            int64 // microseconds since 1970
	name             string
	cpu, read, write float64
	in, out, watts   float64
	mem              uint64
	threads          int
	ports            []int
	parent           *proc
	kids             []*proc
}

func (p *proc) id() ident { return ident{p.pid, p.start} }

// agent is a pane's agent, with every process under it added up.
type agent struct {
	key, app, folder, session, state string
	root                             *proc
	cpu, read, write, in, out, watts float64
	mem                              uint64
	threads, procs                   int
	ports                            []int
}

// snapshot is one reading of every agent and of the whole machine.
type snapshot struct {
	at     time.Time
	agents []*agent
	cpu    float64   // share of all cores, 0 to 1
	cores  []float64 // each core's share, 0 to 1
	mem    memory
	err    error
}

type reading struct {
	at time.Time
	u  usage
}

type ticks struct {
	at          time.Time
	busy, total []uint64
}

type sampler struct {
	panes    []pane
	panesAt  time.Time
	panesErr error

	// The process table, read once a second.
	byPid   map[int]ident
	kids    map[int][]int
	refs    []agentRef
	threads map[ident]int
	tableAt time.Time

	readings map[ident][]reading // each process's readings in the last window
	names    map[ident]string
	host     []ticks // each core's tick counts in the last window
	cpu      float64
	cores    []float64

	netTotals map[ident][2]float64 // byte totals at the last nettop run
	netRates  map[ident][2]float64 // bytes per second between the last two runs
	netAt     time.Time
}

func newSampler() *sampler {
	return &sampler{readings: map[ident][]reading{}, names: map[ident]string{}, threads: map[ident]int{},
		netTotals: map[ident][2]float64{}, netRates: map[ident][2]float64{}}
}

func (s *sampler) sample() *snapshot {
	now := time.Now()
	snap := &snapshot{at: now}
	if now.Sub(s.panesAt) >= panesEvery {
		s.panes, s.panesErr = listPanes()
		s.panesAt = now
	}
	snap.err = s.panesErr
	s.readHost(now)
	snap.cpu, snap.cores = s.cpu, append([]float64(nil), s.cores...)
	snap.mem = readMemory()

	if now.Sub(s.tableAt) >= tableEvery {
		if err := s.readTable(); err != nil {
			snap.err = err
			return snap
		}
		s.tableAt = now
	}
	if now.Sub(s.netAt) >= netEvery {
		s.readNet(now)
	}

	seen := map[ident]bool{}
	for _, r := range s.refs {
		a := &agent{key: r.key, app: r.app, folder: r.folder, session: r.session, state: r.state}
		a.root = s.build(r.pid, nil, r.ports, now, seen)
		var add func(p *proc)
		add = func(p *proc) {
			a.cpu += p.cpu
			a.mem += p.mem
			a.read += p.read
			a.write += p.write
			a.in += p.in
			a.out += p.out
			a.watts += p.watts
			a.threads += p.threads
			a.procs++
			a.ports = append(a.ports, p.ports...)
			for _, k := range p.kids {
				add(k)
			}
		}
		add(a.root)
		sort.Ints(a.ports)
		snap.agents = append(snap.agents, a)
	}
	for id := range s.readings {
		if !seen[id] {
			delete(s.readings, id)
		}
	}
	return snap
}

// readHost reads each core's ticks. The machine's share is over the last
// window. The counts sometimes don't move for a moment, and then the last
// reading holds.
func (s *sampler) readHost(now time.Time) {
	busy, total := coreTicks()
	if len(busy) == 0 {
		return
	}
	s.host = append(s.host, ticks{now, busy, total})
	for len(s.host) > 2 && now.Sub(s.host[1].at) >= window {
		s.host = s.host[1:]
	}
	first, last := s.host[0], s.host[len(s.host)-1]
	if len(first.busy) != len(last.busy) {
		s.host = s.host[len(s.host)-1:]
		return
	}
	var b, t uint64
	cores := make([]float64, len(last.busy))
	for i := range last.busy {
		db, dt := last.busy[i]-first.busy[i], last.total[i]-first.total[i]
		if dt > 0 {
			cores[i] = float64(db) / float64(dt)
		} else if i < len(s.cores) {
			cores[i] = s.cores[i]
		}
		b, t = b+db, t+dt
	}
	if t > 0 {
		s.cpu = float64(b) / float64(t)
	}
	s.cores = cores
}

// readTable reads the process table, finds each pane's agent, and counts the
// threads of the agents' processes.
func (s *sampler) readTable() error {
	entries, err := table()
	if err != nil {
		return err
	}
	s.byPid, s.kids = map[int]ident{}, map[int][]int{}
	for _, e := range entries {
		s.byPid[e.id.pid] = e.id
		s.kids[e.ppid] = append(s.kids[e.ppid], e.id.pid)
	}
	// Children in the order they started, so rows don't trade places.
	for _, k := range s.kids {
		sort.Ints(k)
	}
	for id := range s.names {
		if s.byPid[id.pid] != id {
			delete(s.names, id)
		}
	}
	alive := func(pid int) bool { _, ok := s.byPid[pid]; return ok }
	s.refs = findAgents(s.panes, alive, s.children, s.name)
	threads := map[ident]int{}
	var count func(pid int)
	count = func(pid int) {
		threads[s.byPid[pid]] = threadCount(pid)
		for _, k := range s.children(pid) {
			count(k)
		}
	}
	for _, r := range s.refs {
		count(r.pid)
	}
	s.threads = threads
	return nil
}

func (s *sampler) children(pid int) []int {
	if pid == 0 {
		return nil // launchd's parent is 0, and every process is under launchd
	}
	return s.kids[pid]
}

func (s *sampler) name(pid int) string {
	id := s.byPid[pid]
	n, ok := s.names[id]
	if !ok {
		n = procName(pid)
		s.names[id] = n
	}
	return n
}

// readNet runs nettop. Its rates hold until the next run.
func (s *sampler) readNet(now time.Time) {
	dt := now.Sub(s.netAt).Seconds()
	totals, rates := map[ident][2]float64{}, map[ident][2]float64{}
	for pid, t := range netTotals() {
		id, ok := s.byPid[pid]
		if !ok {
			continue
		}
		totals[id] = t
		if was, ok := s.netTotals[id]; ok && dt > 0 {
			rates[id] = [2]float64{max(0, t[0]-was[0]) / dt, max(0, t[1]-was[1]) / dt}
		}
	}
	s.netTotals, s.netRates, s.netAt = totals, rates, now
}

// build reads a process and the processes under it. Its rates are averages
// over the last window of readings.
func (s *sampler) build(pid int, parent *proc, ports map[int][]int, now time.Time, seen map[ident]bool) *proc {
	id := s.byPid[pid]
	seen[id] = true
	p := &proc{pid: pid, start: id.start, name: s.name(pid), ports: ports[pid], parent: parent, threads: s.threads[id]}
	if parent != nil {
		p.ppid = parent.pid
	}
	if u, ok := readUsage(pid); ok {
		rs := append(s.readings[id], reading{now, u})
		for len(rs) > 2 && now.Sub(rs[1].at) >= window {
			rs = rs[1:]
		}
		s.readings[id] = rs
		p.mem = u.mem
		if first := rs[0]; len(rs) > 1 {
			dt := now.Sub(first.at).Seconds()
			p.cpu = max(0, u.cpu-first.u.cpu) / (dt * 1e9) * 100
			p.read = float64(u.read-min(u.read, first.u.read)) / dt
			p.write = float64(u.write-min(u.write, first.u.write)) / dt
			p.watts = float64(u.energy-min(u.energy, first.u.energy)) / dt / 1e9
		}
	}
	r := s.netRates[id]
	p.in, p.out = r[0], r[1]
	for _, k := range s.children(pid) {
		p.kids = append(p.kids, s.build(k, p, ports, now, seen))
	}
	return p
}
