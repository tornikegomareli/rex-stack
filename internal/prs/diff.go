package prs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/tornikegomareli/rex-stack/internal/checkpoint"
)

// Diff shows what a pull request changes, as GitHub shows it: from where its
// branch left the base branch to its last commit. It reads the commits from
// the clone in dir, and fetches them from remote first if they are missing.
// It runs in a floating pane, so it shows an error until a key is pressed.
func Diff(dir, remote, repo string, number int) error {
	err := diff(dir, remote, repo, number)
	if err != nil {
		fmt.Printf("\n  %s\n\n  Press enter to close.", err)
		bufio.NewReader(os.Stdin).ReadString('\n')
	}
	return err
}

func diff(dir, remote, repo string, number int) error {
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
	r, err := checkpoint.Open(dir)
	if err != nil {
		return err
	}
	has := func(oid string) bool {
		return exec.Command("git", "-C", r.Top, "cat-file", "-e", oid+"^{commit}").Run() == nil
	}
	if !has(pr.Base) || !has(pr.Head) {
		// The objects land in the clone, but no branch or ref changes.
		fetch := exec.Command("git", "-C", r.Top, "fetch", "--quiet", "--no-tags", "--no-write-fetch-head",
			remote, fmt.Sprintf("refs/pull/%d/head", number), "refs/heads/"+pr.BaseRef)
		if b, err := fetch.CombinedOutput(); err != nil {
			return fmt.Errorf("git fetch: %s", strings.TrimSpace(string(b)))
		}
	}
	b, err := exec.Command("git", "-C", r.Top, "merge-base", pr.Base, pr.Head).Output()
	if err != nil {
		return fmt.Errorf("%s and %s share no commit", pr.BaseRef, pr.HeadRef)
	}
	title := fmt.Sprintf("#%d %s", number, pr.Title)
	return r.View(strings.TrimSpace(string(b)), pr.Head, title, repo+" · "+pr.HeadRef+" into "+pr.BaseRef)
}
