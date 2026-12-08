// rexstack is the helper program of the rex-stack plugin.
package main

import (
	"fmt"
	"os"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
	"github.com/tornikegomareli/rex-stack/internal/ide"
)

const usage = `usage:
  rexstack claude [--review-all] [args...]   start Claude Code with Rex as its IDE
  rexstack diff DIR                          show the diff that DIR/manifest.json describes`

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
	default:
		exit(2, usage)
	}
}

func exit(code int, msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(code)
}
