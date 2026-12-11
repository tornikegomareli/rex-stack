package prs

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
)

// Diff shows what a pull request changes, as GitHub shows it: from where its
// branch left the base branch to its last commit. It reads the commits from
// the clone in dir, and fetches them from remote first if they are missing.
// With Hunk installed, Hunk shows it; with no clone, Hunk reads the pull
// request from GitHub. It runs in a floating pane, so it shows an error until
// a key is pressed.
func Diff(dir, remote, repo string, number int) error {
	err := diff(dir, remote, repo, number)
	if err != nil {
		fmt.Printf("\n  %s\n\n  Press enter to close.", err)
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
	return err
}

func diff(dir, remote, repo string, number int) error {
	if dir == "" {
		return hunkPR(repo, number)
	}
	fmt.Printf("\n  Reading #%d…", number)
	out, err := gh("pr", "view", fmt.Sprint(number), "-R", repo, "--json", "baseRefOid,headRefOid,baseRefName,headRefName,title")
	if err != nil {
		return err
	}
	var pr struct {
		Base    string `json:"baseRefOid"`
		Head    string `json:"headRefOid"`
		BaseRef string `json:"baseRefName"`
		HeadRef string `json:"headRefName"`
		Title   string `json:"title"`
	}
	if err := json.Unmarshal(out, &pr); err != nil {
		return err
	}
	mb, err := mergeBase(dir, remote, number, pr.BaseRef, pr.Base, pr.Head)
	if err != nil {
		return err
	}
	if h := hunkPath(); h != "" {
		if err := os.Chdir(dir); err != nil {
			return err
		}
		return syscall.Exec(h, []string{"hunk", "diff", mb + ".." + pr.Head}, os.Environ())
	}
	title := fmt.Sprintf("#%d %s", number, pr.Title)
	return view(dir, mb, pr.Head, title, repo+" · "+pr.HeadRef+" into "+pr.BaseRef)
}

// hunkPR opens a pull request in Hunk straight from GitHub, with gh's token,
// which a private repository needs.
func hunkPR(repo string, number int) error {
	h := hunkPath()
	if h == "" {
		return errors.New("no clone of " + repo + " is open, and Hunk is not installed")
	}
	env := os.Environ()
	if token, err := gh("auth", "token"); err == nil {
		env = append(env, "GH_TOKEN="+strings.TrimSpace(string(token)))
	}
	return syscall.Exec(h, []string{"hunk", "gh", "pr", fmt.Sprintf("%s#%d", repo, number)}, env)
}

// view opens the diff view of what changed from base to target: it writes
// both sides of each file to a folder that the view reads.
func view(dir, base, target, title, subtitle string) error {
	out, err := git(dir, "diff", "--name-status", "--no-renames", base, target)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "rexstack-view-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	man := diffview.Manifest{Mode: "view", Title: title, Subtitle: subtitle}
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		status, path, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		spec := diffview.FileSpec{Path: path, Status: map[string]string{"A": "new file", "D": "deleted"}[status[:1]]}
		if spec.Status == "" {
			spec.Status = "edit"
		}
		for side, rev := range map[string]string{"old": base, "new": target} {
			body, _ := git(dir, "show", rev+":"+path) // a missing side is empty
			name := fmt.Sprintf("%s-%d", side, i)
			if err := os.WriteFile(filepath.Join(tmp, name), []byte(body), 0o600); err != nil {
				return err
			}
			if side == "old" {
				spec.Old = name
			} else {
				spec.New = name
			}
		}
		man.Files = append(man.Files, spec)
	}
	if len(man.Files) == 0 {
		fmt.Println("No changes.")
		return nil
	}
	body, _ := json.Marshal(man)
	if err := os.WriteFile(filepath.Join(tmp, "manifest.json"), body, 0o600); err != nil {
		return err
	}
	_, err = diffview.Run(tmp)
	return err
}
