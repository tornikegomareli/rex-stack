package prs

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// Hunk (github.com/modem-dev/hunk) is a diff viewer that the GitHub pane uses
// when it is installed. A pull request's diff opens in it, an agent's review
// leaves its findings as notes beside the code in a Hunk window, and notes the
// person writes there go to an agent with the rest of the feedback.

// hunkPath finds the hunk command, or returns "" when it is not installed.
func hunkPath() string {
	if p, err := exec.LookPath("hunk"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/hunk", "/usr/local/bin/hunk"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func runHunk(args ...string) ([]byte, error) {
	return exec.Command(hunkPath(), args...).Output()
}

// hunkSession is a live Hunk window.
type hunkSession struct {
	ID       string `json:"sessionId"`
	RepoRoot string `json:"repoRoot"`
	Review   struct {
		Head string `json:"head"` // the last commit of a range from a clone
		URL  string `json:"url"`  // the pull request that hunk gh pr opened
	} `json:"review"`
}

func hunkSessions() []hunkSession {
	if hunkPath() == "" {
		return nil
	}
	out, err := runHunk("session", "list", "--json")
	if err != nil {
		return nil
	}
	var res struct{ Sessions []hunkSession }
	json.Unmarshal(out, &res)
	return res.Sessions
}

// hunkSessionsFor lists the Hunk windows that show a pull request: its range
// from a clone, or the pull request itself from GitHub.
func hunkSessionsFor(pr PR, sessions []hunkSession) []hunkSession {
	var out []hunkSession
	for _, s := range sessions {
		if pr.Head != "" && s.Review.Head == pr.Head || s.Review.URL != "" && s.Review.URL == pr.URL {
			out = append(out, s)
		}
	}
	return out
}

// HunkNote is a note in a Hunk window, from an agent or from the person.
type HunkNote struct {
	ID     string
	Path   string
	Line   int  // in the new version of the file, or the old one when Old
	Old    bool // on a removed line
	Body   string
	Author string
	User   bool // the person wrote it in Hunk
}

// parseHunkNotes reads hunk session comment list --json. An agent's note has
// a line and a summary; the person's has a range of lines and a body.
func parseHunkNotes(out []byte) []HunkNote {
	var res struct {
		Comments []struct {
			CommentID string `json:"commentId"`
			NoteID    string `json:"noteId"`
			Source    string `json:"source"`
			FilePath  string `json:"filePath"`
			Side      string `json:"side"`
			Line      int    `json:"line"`
			NewRange  []int  `json:"newRange"`
			OldRange  []int  `json:"oldRange"`
			Summary   string `json:"summary"`
			Body      string `json:"body"`
			Author    string `json:"author"`
		}
	}
	if json.Unmarshal(out, &res) != nil {
		return nil // no window for the folder: hunk says so in words
	}
	var notes []HunkNote
	for _, c := range res.Comments {
		n := HunkNote{ID: c.CommentID, Path: c.FilePath, Line: c.Line, Old: c.Side == "old", Body: c.Summary, Author: c.Author}
		if c.NoteID != "" {
			n.ID, n.Body, n.User = c.NoteID, c.Body, c.Source == "user"
			// A note on a range belongs to its last line, as on GitHub.
			switch {
			case len(c.NewRange) == 2:
				n.Line = c.NewRange[1]
			case len(c.OldRange) == 2:
				n.Line, n.Old = c.OldRange[1], true
			}
		}
		if n.Body != "" {
			notes = append(notes, n)
		}
	}
	return notes
}

// hunkNotes reads the notes of a Hunk window, chosen by its session id or by
// its folder, as "--repo", dir.
func hunkNotes(which ...string) []HunkNote {
	if hunkPath() == "" {
		return nil
	}
	out, err := runHunk(append(append([]string{"session", "comment", "list"}, which...), "--type", "all", "--json")...)
	if err != nil {
		return nil
	}
	return parseHunkNotes(out)
}

// waitForHunk waits a few seconds for a Hunk window on a folder to register.
func waitForHunk(dir string) {
	want, _ := filepath.EvalSymlinks(dir)
	for range 30 {
		for _, s := range hunkSessions() {
			if root, _ := filepath.EvalSymlinks(s.RepoRoot); root != "" && root == want {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// userNotes are the notes the person wrote in the Hunk windows that show a
// pull request.
func userNotes(pr PR) []HunkNote {
	var out []HunkNote
	for _, s := range hunkSessionsFor(pr, hunkSessions()) {
		for _, n := range hunkNotes(s.ID) {
			if n.User {
				out = append(out, n)
			}
		}
	}
	return out
}

func (n HunkNote) where() string {
	if n.Line > 0 {
		side := ""
		if n.Old {
			side = " (a removed line)"
		}
		return n.Path + ":" + strconv.Itoa(n.Line) + side
	}
	return n.Path
}
