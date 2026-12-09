package monitor

import (
	"fmt"
	"testing"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
)

func BenchmarkView(b *testing.B) {
	var agents []*agent
	for i := range 22 {
		root := &proc{pid: i * 100, name: "claude"}
		for k := range 8 {
			root.kids = append(root.kids, &proc{pid: i*100 + k + 1, name: fmt.Sprintf("node mcp%d.js", k), cpu: 1.5, mem: 40 << 20})
		}
		agents = append(agents, &agent{key: fmt.Sprint(i), app: "claude", folder: "project", state: "working", root: root,
			cpu: float64(i), mem: 500 << 20, cpuHist: make([]float64, 600), memHist: make([]float64, 600)})
	}
	m := &model{th: diffview.Theme{}, open: map[string]bool{"0": true}, shown: map[string]*shown{}, w: 64, h: 46,
		snap: &snapshot{agents: agents, cpuHist: make([]float64, 600), memTotal: 36 << 30, cores: 14}}
	m.flatten()
	b.ResetTimer()
	for b.Loop() {
		m.step(frame)
		_ = m.View()
	}
}
