// rexstack is the helper program of the rex-stack plugin.
package main

import (
	"fmt"
	"os"

	"github.com/tornikegomareli/rex-stack/internal/diffview"
)

const usage = `usage:
  rexstack diff DIR                          show the diff that DIR/manifest.json describes`

func main() {
	if len(os.Args) < 2 {
		exit(2, usage)
	}
	switch os.Args[1] {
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
