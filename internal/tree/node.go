// Package tree is a file tree for a Rex pane, like neo-tree in Neovim. It
// opens files in an nvim beside it.
package tree

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Node is a file or a folder.
type Node struct {
	Name   string
	Path   string
	Dir    bool
	Open   bool
	Loaded bool
	Kids   []*Node
	Parent *Node
}

func newRoot(path string) *Node {
	return &Node{Name: filepath.Base(path), Path: path, Dir: true, Open: true}
}

// load reads a folder. Folders that were open stay open, with what they hold.
func (n *Node) load() error {
	entries, err := os.ReadDir(n.Path)
	if err != nil {
		return err
	}
	old := map[string]*Node{}
	for _, k := range n.Kids {
		old[k.Name] = k
	}
	kids := make([]*Node, 0, len(entries))
	for _, e := range entries {
		path := filepath.Join(n.Path, e.Name())
		dir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(path); err == nil {
				dir = info.IsDir()
			}
		}
		if k, ok := old[e.Name()]; ok && k.Dir == dir {
			kids = append(kids, k)
			continue
		}
		kids = append(kids, &Node{Name: e.Name(), Path: path, Dir: dir, Parent: n})
	}
	sort.SliceStable(kids, func(i, j int) bool {
		if kids[i].Dir != kids[j].Dir {
			return kids[i].Dir
		}
		return strings.ToLower(kids[i].Name) < strings.ToLower(kids[j].Name)
	})
	n.Kids, n.Loaded = kids, true
	return nil
}

// refresh reads the open folders again. Closed folders read again when they open.
func (n *Node) refresh() {
	if !n.Dir {
		return
	}
	if !n.Open {
		n.Loaded = false
		return
	}
	if n.load() != nil {
		return
	}
	for _, k := range n.Kids {
		k.refresh()
	}
}

// find returns the node for a path under n, opening the folders on the way.
func (n *Node) find(path string) *Node {
	rel, err := filepath.Rel(n.Path, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return nil
	}
	cur := n
	if rel == "." {
		return cur
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if !cur.Loaded && cur.load() != nil {
			return nil
		}
		cur.Open = true
		var next *Node
		for _, k := range cur.Kids {
			if k.Name == part {
				next = k
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

// openDirs lists the open folders under n, n too.
func (n *Node) openDirs(out []string) []string {
	if !n.Dir || !n.Open {
		return out
	}
	out = append(out, n.Path)
	for _, k := range n.Kids {
		out = k.openDirs(out)
	}
	return out
}

func (n *Node) closeAll() {
	for _, k := range n.Kids {
		if k.Dir {
			k.Open = false
			k.closeAll()
		}
	}
}

// within says whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}
