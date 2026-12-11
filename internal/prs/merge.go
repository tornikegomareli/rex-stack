package prs

import (
	"fmt"
	"strings"
)

// MergeState is what decides how a pull request can merge.
type MergeState struct {
	Method      string // the person's default: MERGE, SQUASH or REBASE
	AutoAllowed bool   // the repository allows auto-merge
	CanAuto     bool   // the person can turn auto-merge on for it
	Draft       bool
	Status      string // GitHub's mergeStateStatus, such as CLEAN or BLOCKED
	AutoOn      bool   // auto-merge is on
}

// ReadMergeState asks GitHub how a pull request can merge.
func ReadMergeState(pr PR) (MergeState, error) {
	owner, name, _ := strings.Cut(pr.Repo, "/")
	var res struct {
		Repository struct {
			ViewerDefaultMergeMethod string
			AutoMergeAllowed         bool
			PullRequest              struct {
				IsDraft                  bool
				MergeStateStatus         string
				ViewerCanEnableAutoMerge bool
				AutoMergeRequest         *struct{ EnabledAt string }
			}
		}
	}
	err := graphql(`query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) {
  viewerDefaultMergeMethod autoMergeAllowed
  pullRequest(number: $number) { isDraft mergeStateStatus viewerCanEnableAutoMerge autoMergeRequest { enabledAt } } } }`,
		map[string]any{"owner": owner, "name": name, "number": pr.Number}, &res)
	r, p := res.Repository, res.Repository.PullRequest
	return MergeState{Method: r.ViewerDefaultMergeMethod, AutoAllowed: r.AutoMergeAllowed, CanAuto: p.ViewerCanEnableAutoMerge,
		Draft: p.IsDraft, Status: p.MergeStateStatus, AutoOn: p.AutoMergeRequest != nil}, err
}

// MergePlan is what m does to a pull request, after the person says yes.
type MergePlan struct {
	Ask  string   // the question
	Warn string   // what to know first, if anything
	Args []string // the gh command
	Done string   // what to say after
}

var methodWords = map[string]string{"MERGE": "Merge", "SQUASH": "Squash and merge", "REBASE": "Rebase and merge"}

// PlanMerge decides how a pull request merges: now when GitHub allows it,
// with auto-merge when only its checks or reviews hold it back, or not at
// all, with the reason. With auto-merge on, the plan turns it off.
func PlanMerge(pr PR, st MergeState) (MergePlan, error) {
	n := fmt.Sprintf("#%d", pr.Number)
	base := []string{"pr", "merge", fmt.Sprint(pr.Number), "-R", pr.Repo}
	method := "--" + strings.ToLower(st.Method)
	if st.Method == "" {
		method = "--merge"
	}
	words := methodWords[st.Method]
	if words == "" {
		words = "Merge"
	}
	switch {
	case st.AutoOn:
		return MergePlan{Ask: "Auto-merge is on for " + n + ". Turn it off?", Args: append(base, "--disable-auto"), Done: "auto-merge is off for " + n}, nil
	case st.Draft:
		return MergePlan{}, fmt.Errorf("%s is a draft. Mark it ready for review first", n)
	case st.Status == "DIRTY":
		return MergePlan{}, fmt.Errorf("%s conflicts with %s. s sends the rebase to its agent", n, pr.Base)
	case st.Status == "BEHIND":
		return MergePlan{}, fmt.Errorf("%s must be up to date with %s first. Its agent can rebase it", n, pr.Base)
	case st.Status == "UNKNOWN" || st.Status == "":
		return MergePlan{}, fmt.Errorf("GitHub is still checking whether %s can merge. Try again in a moment", n)
	case st.Status == "CLEAN" || st.Status == "HAS_HOOKS" || st.Status == "UNSTABLE":
		plan := MergePlan{Ask: fmt.Sprintf("%s %s into %s now?", words, n, pr.Base), Args: append(base, method), Done: "merged " + n}
		if st.Status == "UNSTABLE" {
			plan.Warn = "Some checks fail, but none of them are required."
		}
		return plan, nil
	case st.AutoAllowed && st.CanAuto: // BLOCKED: required checks or reviews
		return MergePlan{
			Ask:  fmt.Sprintf("Turn on auto-merge for %s? It merges into %s (%s) when its required checks and reviews pass.", n, pr.Base, strings.ToLower(words)),
			Args: append(base, method, "--auto"), Done: "auto-merge is on for " + n,
		}, nil
	}
	return MergePlan{}, fmt.Errorf("%s waits for required checks or reviews, and auto-merge is off in %s", n, pr.Repo)
}

// Run does the plan.
func (p MergePlan) Run() error {
	_, err := gh(p.Args...)
	return err
}
