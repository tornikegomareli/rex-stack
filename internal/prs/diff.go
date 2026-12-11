package prs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"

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
	mb, err := mergeBase(r.Top, remote, number, pr.BaseRef, pr.Base, pr.Head)
	if err != nil {
		return err
	}
	title := fmt.Sprintf("#%d %s", number, pr.Title)
	return r.View(mb, pr.Head, title, repo+" · "+pr.HeadRef+" into "+pr.BaseRef)
}
