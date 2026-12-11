// rexstack is the helper program of the rex-stack plugin.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/tornikegomareli/rex-stack/internal/checkpoint"
	"github.com/tornikegomareli/rex-stack/internal/diffview"
	"github.com/tornikegomareli/rex-stack/internal/ide"
	"github.com/tornikegomareli/rex-stack/internal/monitor"
	"github.com/tornikegomareli/rex-stack/internal/prs"
	"github.com/tornikegomareli/rex-stack/internal/resume"
	"github.com/tornikegomareli/rex-stack/internal/rex"
	"github.com/tornikegomareli/rex-stack/internal/snapshot"
	"github.com/tornikegomareli/rex-stack/internal/tree"
	"github.com/tornikegomareli/rex-stack/internal/tui"
)

const usage = `usage:
  rexstack claude [--review-all] [args...]   start Claude Code with Rex as its IDE
  rexstack diff DIR                          show the diff that DIR/manifest.json describes
  rexstack checkpoint save --dir D [--agent A] [--pane P] [--note N]
  rexstack checkpoint list --dir D
  rexstack checkpoint show --dir D [--now] COMMIT
  rexstack checkpoint restore --dir D COMMIT
  rexstack snapshot --block B [--title T] [--mask REGEX]... [--out DIR] [--no-copy]
  rexstack tree [--dir DIR]                  show a file tree that opens files in nvim
  rexstack monitor [--pane BLOCK]            show what each agent in Rex uses of the machine
  rexstack github                            show a repository's pull requests and issues, and the panes whose agents work on them
  rexstack github scope BLOCK                make the GitHub pane show the repository of BLOCK's folder
  rexstack github diff [--dir D] [--remote R] REPO NUMBER
  rexstack pause                             keep the Rex app from moving the next pane for a second
  rexstack sessions setup                    add the hooks that let Claude Code sessions resume after Rex restarts
  rexstack sessions hook                     record a pane's session (Claude Code runs this)
  rexstack sessions restore                  resume the sessions that ran when Rex stopped
  rexstack tui setup                         add the MCP server and skill that let Claude Code open TUIs
  rexstack tui open SPEC                     open a json-render spec beside this pane, and print the outcome
  rexstack tui prompt                        print how to write a spec
  rexstack tui mcp                           the MCP server for this pane's TUI (Claude Code runs this)`

func main() {
	if len(os.Args) < 2 {
		exit(2, usage)
	}
	switch os.Args[1] {
	case "claude":
		os.Exit(ide.Run(os.Args[2:]))
	case "diff":
		if len(os.Args) != 3 {
			exit(2, usage)
		}
		if _, err := diffview.Run(os.Args[2]); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "checkpoint":
		if err := checkpointCmd(os.Args[2:]); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "snapshot":
		if err := snapshotCmd(os.Args[2:]); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "tree":
		fs := flag.NewFlagSet("tree", flag.ExitOnError)
		dir := fs.String("dir", ".", "the folder to show")
		fs.Parse(os.Args[2:])
		if err := tree.Run(tree.Options{Dir: *dir, Self: os.Getenv("REX_BLOCK")}); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "monitor":
		fs := flag.NewFlagSet("monitor", flag.ExitOnError)
		pane := fs.String("pane", "", "the pane whose agent starts open")
		fs.Parse(os.Args[2:])
		if err := monitor.Run(monitor.Options{Pane: *pane, Self: os.Getenv("REX_BLOCK")}); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "github":
		if err := githubCmd(os.Args[2:]); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "pause":
		rex.PauseMotion()()
	case "sessions":
		if err := sessionsCmd(os.Args[2:]); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "tui":
		if err := tuiCmd(os.Args[2:]); err != nil {
			exit(1, "rexstack: "+err.Error())
		}
	case "resume":
		// PauseMotion starts this to restore the settings it turned off.
		rex.Resume(os.Args[2:], time.Second)
	default:
		exit(2, usage)
	}
}

type list []string

func (l *list) String() string     { return fmt.Sprint(*l) }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

func snapshotCmd(args []string) error {
	fs := flag.NewFlagSet("snapshot", flag.ExitOnError)
	block := fs.String("block", "", "the pane to draw")
	title := fs.String("title", "", "the window title in the picture")
	out := fs.String("out", "", "the folder to save in")
	noCopy := fs.Bool("no-copy", false, "do not put the picture on the clipboard")
	var masks list
	fs.Var(&masks, "mask", "a regular expression to mask, besides emails and tokens")
	fs.Parse(args)
	if *block == "" {
		exit(2, usage)
	}
	return snapshot.Run(snapshot.Options{Block: *block, Title: *title, Masks: masks, Dir: *out, NoCopy: *noCopy})
}

func sessionsCmd(args []string) error {
	if len(args) != 1 {
		exit(2, usage)
	}
	var lines []string
	var err error
	switch args[0] {
	case "setup":
		bin, e := os.Executable()
		if e != nil {
			return e
		}
		lines, err = resume.Setup(bin)
	case "hook":
		// A failed hook must not stop Claude Code, so it only reports.
		if err := resume.Hook(os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "rexstack sessions hook:", err)
		}
		return nil
	case "restore":
		lines, err = resume.Restore()
	default:
		exit(2, usage)
	}
	for _, l := range lines {
		fmt.Println(l)
	}
	return err
}

func tuiCmd(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "setup":
		bin, err := os.Executable()
		if err != nil {
			return err
		}
		lines, err := tui.Setup(bin)
		for _, l := range lines {
			fmt.Println(l)
		}
		return err
	case len(args) == 2 && args[0] == "open":
		return tui.Open(args[1], os.Stdout)
	case len(args) == 1 && args[0] == "prompt":
		return tui.Prompt()
	case len(args) == 1 && args[0] == "mcp":
		return tui.MCP()
	}
	exit(2, usage)
	return nil
}

func githubCmd(args []string) error {
	switch {
	case len(args) == 0:
		return prs.Run(prs.Options{Self: os.Getenv("REX_BLOCK")})
	case len(args) == 2 && args[0] == "scope":
		return prs.SetScope(args[1])
	case args[0] == "diff":
		fs := flag.NewFlagSet("github diff", flag.ExitOnError)
		dir := fs.String("dir", "", "a clone of the repository; without one, Hunk reads the pull request from GitHub")
		remote := fs.String("remote", "origin", "the remote of the repository on GitHub")
		fs.Parse(args[1:])
		number, err := strconv.Atoi(fs.Arg(1))
		if fs.NArg() != 2 || err != nil {
			exit(2, usage)
		}
		return prs.Diff(*dir, *remote, fs.Arg(0), number)
	}
	exit(2, usage)
	return nil
}

func exit(code int, msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(code)
}

func checkpointCmd(args []string) error {
	if len(args) == 0 {
		exit(2, usage)
	}
	fs := flag.NewFlagSet("checkpoint", flag.ExitOnError)
	dir := fs.String("dir", ".", "a folder in the repository")
	agent := fs.String("agent", "", "the agent that made the changes")
	pane := fs.String("pane", "", "the Rex pane the agent runs in")
	note := fs.String("note", "", "what the agent was doing")
	now := fs.Bool("now", false, "compare the checkpoint with the files now")
	fs.Parse(args[1:])

	repo, err := checkpoint.Open(*dir)
	if err != nil {
		return err
	}
	switch args[0] {
	case "save":
		commit, err := repo.Save(*agent, *pane, *note)
		if err == nil && commit != "" {
			fmt.Println(commit)
		}
		return err
	case "list":
		list, err := repo.List(100)
		if err != nil {
			return err
		}
		if list == nil {
			list = []checkpoint.Entry{}
		}
		return json.NewEncoder(os.Stdout).Encode(list)
	case "show", "restore":
		if fs.NArg() != 1 {
			exit(2, usage)
		}
		if args[0] == "show" {
			return repo.Show(fs.Arg(0), *now)
		}
		return repo.Restore(fs.Arg(0))
	}
	exit(2, usage)
	return nil
}
