package tree

import (
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxListed = 100000 // files read for the filter
	maxShown  = 500    // files the filter shows
)

// listFiles lists the files under root, relative to it. Without hidden, it
// leaves out dotfiles and what git ignores, as the tree does.
func listFiles(root string, hidden bool, g *gitState) []string {
	var files []string
	if g.Top != "" && !hidden {
		out, err := git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if err == nil {
			for _, f := range strings.Split(out, "\x00") {
				if f != "" && !dotted(f) {
					files = append(files, f)
				}
			}
			return files
		}
	}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == root {
			return nil
		}
		if d.Name() == ".git" || (!hidden && strings.HasPrefix(d.Name(), ".")) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, path)
			files = append(files, rel)
		}
		if len(files) >= maxListed {
			return filepath.SkipAll
		}
		return nil
	})
	return files
}

func dotted(rel string) bool {
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return true
		}
	}
	return false
}

// filtered builds a tree of the matching files, with their folders open. The
// last word of the query must be in the file's name, so "view" finds view.go
// and not every file in a folder named diffview. Other words, and words with
// a slash, can be anywhere in the path.
func filtered(root string, files []string, query string) (*Node, int) {
	words := strings.Fields(strings.ToLower(query))
	top := &Node{Name: filepath.Base(root), Path: root, Dir: true, Open: true, Loaded: true}
	count := 0
	for _, rel := range files {
		low := strings.ToLower(rel)
		name := low[strings.LastIndexByte(low, '/')+1:]
		match := true
		for i, w := range words {
			in := low
			if i == len(words)-1 && !strings.Contains(w, "/") {
				in = name
			}
			if !strings.Contains(in, w) {
				match = false
				break
			}
		}
		if !match || !exists(filepath.Join(root, rel)) {
			continue
		}
		if count++; count > maxShown {
			continue
		}
		cur := top
		parts := strings.Split(rel, "/")
		for i, part := range parts {
			var next *Node
			for _, k := range cur.Kids {
				if k.Name == part {
					next = k
					break
				}
			}
			if next == nil {
				dir := i < len(parts)-1
				next = &Node{Name: part, Path: filepath.Join(cur.Path, part), Dir: dir, Open: dir, Loaded: dir, Parent: cur}
				cur.Kids = append(cur.Kids, next)
			}
			cur = next
		}
	}
	sortTree(top)
	return top, count
}

func sortTree(n *Node) {
	sort.SliceStable(n.Kids, func(i, j int) bool {
		if n.Kids[i].Dir != n.Kids[j].Dir {
			return n.Kids[i].Dir
		}
		return strings.ToLower(n.Kids[i].Name) < strings.ToLower(n.Kids[j].Name)
	})
	for _, k := range n.Kids {
		sortTree(k)
	}
}
