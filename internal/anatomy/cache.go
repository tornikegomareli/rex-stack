package anatomy

import (
	"compress/gzip"
	"crypto/sha1"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
)

// A reading of a repository is kept on disk, so the view opens at once when
// nothing changed since: the key covers the commit and every file's size and
// time.

// stored is a graph as it is kept.
type stored struct {
	Key      string
	Root     string
	Levels   map[string]Level
	Nodes    []*Node
	Edges    []*Edge
	Partial  []string
	CoChange []coPair
	Commits  int
}

type coPair struct {
	A, B string
	N    int
}

func cacheFile(root string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "state")
	}
	sum := sha1.Sum([]byte(root))
	return filepath.Join(base, "rex-stack", "anatomy", hex.EncodeToString(sum[:8])+".gob.gz")
}

// analyzerVersion changes whenever the analysis would read the same files
// differently, so a reading from before is not used.
const analyzerVersion = "anatomy 10"

// cacheKey sums up the state of the files the analysis reads.
func cacheKey(root string, files []string) string {
	h := sha1.New()
	h.Write([]byte(analyzerVersion))
	if head, err := exec.Command("git", "-C", root, "rev-parse", "HEAD").Output(); err == nil {
		h.Write(head)
	}
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)
	for _, f := range sorted {
		if info, err := os.Stat(filepath.Join(root, f)); err == nil {
			fmt.Fprintf(h, "%s %d %d\n", f, info.Size(), info.ModTime().UnixNano())
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func loadCache(root, key string) *Graph {
	f, err := os.Open(cacheFile(root))
	if err != nil {
		return nil
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil
	}
	var s stored
	if gob.NewDecoder(z).Decode(&s) != nil || s.Key != key || s.Root != root {
		return nil
	}
	g := NewGraph(root)
	g.Levels, g.Partial, g.Commits = s.Levels, s.Partial, s.Commits
	for _, n := range s.Nodes {
		g.Nodes[n.ID] = n
	}
	for _, e := range s.Edges {
		g.Edges[edgeKey{e.From, e.To, e.Kind}] = e
	}
	g.CoChange = map[[2]string]int{}
	for _, p := range s.CoChange {
		g.CoChange[[2]string{p.A, p.B}] = p.N
	}
	return g
}

func saveCache(g *Graph, key string) {
	s := stored{Key: key, Root: g.Root, Levels: g.Levels, Partial: g.Partial, Commits: g.Commits}
	for _, n := range g.Nodes {
		s.Nodes = append(s.Nodes, n)
	}
	for _, e := range g.Edges {
		s.Edges = append(s.Edges, e)
	}
	for k, n := range g.CoChange {
		s.CoChange = append(s.CoChange, coPair{k[0], k[1], n})
	}
	path := cacheFile(g.Root)
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	z := gzip.NewWriter(f)
	err = gob.NewEncoder(z).Encode(&s)
	z.Close()
	f.Close()
	if err != nil {
		os.Remove(tmp)
		return
	}
	os.Rename(tmp, path)
}
