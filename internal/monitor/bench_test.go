package monitor

import (
	"fmt"
	"io"
	"testing"
	"time"
)

func BenchmarkView(b *testing.B) {
	var agents []*agent
	for i := range 22 {
		a := agentWith(fmt.Sprint(i), float64(i))
		for k := range 8 {
			a.root.kids = append(a.root.kids, &proc{pid: 1000 + i*100 + k, start: 1, name: fmt.Sprintf("node mcp%d.js", k), parent: a.root, cpu: 1.5, mem: 40 << 20})
		}
		agents = append(agents, a)
	}
	m := newModel(palette{bg: rgb{16, 20, 30}, fg: rgb{220, 220, 220}}, Options{})
	m.open["0"] = true
	m.take(&snapshot{agents: agents, cores: make([]float64, 14), mem: memory{total: 36 << 30}})
	m.resize(72, 50)
	m.introAt = time.Now().Add(-time.Minute) // after the launch count-up
	tm := &term{out: io.Discard}
	b.ResetTimer()
	for b.Loop() {
		m.step(frame)
		tm.draw(m.draw())
	}
}
