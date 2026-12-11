package prs

import "fmt"

// Change is something that happened to a pull request between two reads.
type Change struct {
	PR   PR
	Kind string // failed, passed, approved, changes, comments, opened, asked, merged, closed
	Text string // as "#12 checks failed"
}

// Changes compares two reads of the inbox. The first read has nothing to
// compare with, so it has no changes.
func Changes(old, now Inbox) []Change {
	if old.At.IsZero() {
		return nil
	}
	before := map[string]PR{}
	for _, p := range old.Open {
		before[p.Key()] = p
	}
	var out []Change
	add := func(p PR, kind, text string) {
		out = append(out, Change{PR: p, Kind: kind, Text: fmt.Sprintf("#%d %s", p.Number, text)})
	}
	for _, p := range now.Open {
		was, ok := before[p.Key()]
		if !ok {
			if p.Asked {
				add(p, "asked", "asks for your review")
			} else {
				add(p, "opened", "opened")
			}
			continue
		}
		if s := p.Checks.State(); s != was.Checks.State() {
			switch s {
			case "failed":
				add(p, "failed", "checks failed: "+joinNames(p.Checks.Failed))
			case "passed":
				add(p, "passed", "checks passed")
			}
		}
		if p.Review != was.Review {
			switch p.Review {
			case "APPROVED":
				add(p, "approved", "approved")
			case "CHANGES_REQUESTED":
				add(p, "changes", "changes requested")
			}
		}
		if n := p.Comments + p.Threads - was.Comments - was.Threads; n > 0 {
			add(p, "comments", plural(n, "new comment", "new comments"))
		}
	}
	for _, p := range now.Closed {
		if _, ok := before[p.Key()]; !ok {
			continue
		}
		if p.State == "MERGED" {
			add(p, "merged", "merged")
		} else {
			add(p, "closed", "closed")
		}
	}
	return out
}

func joinNames(names []string) string {
	if len(names) > 2 {
		return fmt.Sprintf("%s, %s and %d more", names[0], names[1], len(names)-2)
	}
	if len(names) == 2 {
		return names[0] + " and " + names[1]
	}
	if len(names) == 1 {
		return names[0]
	}
	return ""
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
