package anatomy

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Analyze reads the repository at root into a graph: every language it has
// an analyzer for, and its Git history.
func Analyze(root string) (*Graph, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	g := NewGraph(root)
	files := listFiles(root)
	analyzeGo(g, files)
	analyzeSource(g, files)
	history(g)
	return g, nil
}

// RepoRoot is the top of the Git repository that holds dir, or dir when it is
// not in one.
func RepoRoot(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return dir
	}
	return strings.TrimSpace(string(out))
}

// listFiles lists the files of the repository that Git does not ignore, or
// for a folder outside Git, every file but dependencies and builds.
func listFiles(root string) []string {
	var files []string
	out, err := exec.Command("git", "-C", root, "ls-files", "-co", "--exclude-standard").Output()
	if err == nil {
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			if f := sc.Text(); !skipped(f) {
				files = append(files, f)
			}
		}
		return files
	}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if d.IsDir() {
			if rel != "." && (skipped(rel) || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := d.Info(); err == nil && info.Size() < 1<<20 {
			files = append(files, rel)
		}
		return nil
	})
	return files
}

// history counts the commits of the last year that changed each file, and how
// often two files changed in the same commit.
func history(g *Graph) {
	out, err := exec.Command("git", "-C", g.Root, "log", "--since=1.year", "--no-merges", "--name-only", "--format=@%H").Output()
	if err != nil {
		return
	}
	g.CoChange = map[[2]string]int{}
	var commit []string
	flush := func() {
		// A commit that changes many files says little about which belong
		// together.
		if len(commit) <= 30 {
			for i, a := range commit {
				for _, b := range commit[i+1:] {
					if a > b {
						a, b = b, a
					}
					g.CoChange[[2]string{a, b}]++
				}
			}
		}
		commit = commit[:0]
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "@"):
			flush()
			g.Commits++
		case line != "":
			if n := g.Nodes["f:"+line]; n != nil {
				n.Churn++
				commit = append(commit, n.ID)
			}
		}
	}
	flush()
}

// exists says whether a path exists.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
