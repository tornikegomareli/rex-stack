package anatomy

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"
)

// Analyze reads the repository at root into a graph: every language it has
// an analyzer for, and its Git history.
func Analyze(root string) (*Graph, error) {
	return AnalyzeWith(root, func(string) {})
}

// AnalyzeWith is Analyze, and tells report what it does as it goes.
func AnalyzeWith(root string, report func(string)) (*Graph, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	report("listing files")
	files := listFiles(root)
	key := cacheKey(root, files)
	if g := loadCache(root, key); g != nil {
		return g, nil
	}
	g := NewGraph(root)
	if mods := goModules(files); len(mods) > 0 {
		report(fmt.Sprintf("type checking Go in %d module%s", len(mods), plural(len(mods))))
	}
	analyzeGo(g, files)
	n := 0
	for _, f := range files {
		if langOf(f) != nil {
			n++
		}
	}
	if n > 0 {
		report(fmt.Sprintf("reading %d source files", n))
	}
	analyzeSource(g, files)
	report("reading a year of Git history")
	history(g)
	saveCache(g, key)
	return g, nil
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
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
	// A folder outside Git is walked up to a limit, so a large one does not
	// stall the view.
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if len(files) >= 20000 {
			return filepath.SkipAll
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
