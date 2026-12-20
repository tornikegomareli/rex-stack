package main

import (
	"errors"
	"fmt"
	"image/png"
	"os"
	"sort"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/anatomy"
	"github.com/tornikegomareli/rex-stack/internal/screen"
)

// anatomyCmd runs rexstack anatomy: with a pane's block, the view of that
// pane's repository; alone, of this folder's; dump DIR prints what the
// analysis found, and render DIR OUT.png draws the overview.
func anatomyCmd(args []string) error {
	if len(args) == 0 {
		// The repository of the current folder, in this terminal.
		return anatomy.Show("")
	}
	if len(args) == 2 && args[0] == "dump" {
		start := time.Now()
		g, err := anatomy.Analyze(anatomy.RepoRoot(args[1]))
		if err != nil {
			return err
		}
		dump(g, time.Since(start))
		return nil
	}
	if len(args) == 1 && args[0] != "dump" && args[0] != "render" {
		return anatomy.Show(args[0])
	}
	if len(args) >= 3 && args[0] == "render" {
		return render(args[1], args[2], args[3:])
	}
	return errors.New("usage: rexstack anatomy [BLOCK] | dump DIR | render DIR OUT.png [COLSxROWS]")
}

// render draws the overview of DIR as a pane of COLSxROWS cells would, in a
// PNG.
func render(dir, out string, rest []string) error {
	cols, rows := 100, 40
	if len(rest) > 0 {
		fmt.Sscanf(rest[0], "%dx%d", &cols, &rows)
	}
	g, err := anatomy.Analyze(anatomy.RepoRoot(dir))
	if err != nil {
		return err
	}
	cw, ch := 23.0, 44.8
	w, h := int(float64(cols)*cw), int(float64(rows)*ch)
	o := anatomy.NewOverview(g)
	start := time.Now()
	s := &anatomy.Scene{G: g, O: o, L: anatomy.NewLayout(o, float64(w), float64(h), cw), T: anatomy.NewTheme(screen.PaletteOf(screen.Hex("#1b1d24"), screen.Hex("#d8dee9"))), F: anatomy.NewFonts(), Unit: cw, Focus: -1}
	h = max(h, int(s.L.H))
	r := anatomy.NewRaster(w, h)
	s.DrawBase(r)
	fmt.Println("drawn in", time.Since(start).Round(time.Millisecond))
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, r.Img)
}

func dump(g *anatomy.Graph, took time.Duration) {
	count := map[anatomy.Kind]int{}
	for _, n := range g.Nodes {
		if !n.External {
			count[n.Kind]++
		}
	}
	fmt.Printf("%s in %v: %d modules, %d files, %d types, %d funcs, %d edges, %d commits\n",
		g.Root, took.Round(time.Millisecond), count[anatomy.Module], count[anatomy.File], count[anatomy.Type], count[anatomy.Func], len(g.Edges), g.Commits)
	for l, lv := range g.Levels {
		fmt.Printf("  %s: %s\n", l, lv)
	}
	for _, p := range g.Partial {
		fmt.Println("  partial:", p)
	}
	mods := g.Lift(anatomy.Module)
	var keys [][2]string
	for k := range mods {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return mods[keys[i]].Count > mods[keys[j]].Count })
	for _, m := range g.Sorted(anatomy.Module) {
		if m.External {
			continue
		}
		roles := ""
		for _, id := range all(g, m.ID) {
			for r := range g.Nodes[id].Roles {
				roles += " " + r.String()
			}
		}
		fmt.Printf("  %-34s %5d lines  doc=%q roles:%s\n", m.Path, g.Total(m.ID, func(n *anatomy.Node) int {
			if n.Kind == anatomy.File {
				return n.Lines
			}
			return 0
		}), trim(m.Doc, 50), trim(roles, 60))
	}
	for i, k := range keys {
		if i >= 25 {
			break
		}
		e := mods[k]
		fmt.Printf("  %s -> %s  %s x%d (%s) %v\n", k[0], k[1], e.Kind, e.Count, e.Proof, e.Refs[:min(1, len(e.Refs))])
	}
}

func all(g *anatomy.Graph, id string) []string {
	out := []string{id}
	for _, c := range g.Nodes[id].Children {
		out = append(out, all(g, c)...)
	}
	return out
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n-1] + "…"
	}
	return s
}
