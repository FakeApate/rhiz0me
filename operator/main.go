// Command operator is the operatorctl CLI. With no arguments (or `monitor watch` on a
// terminal) it opens the terminal UI in internal/tui.
package main

import (
	"os"

	"github.com/fakeapate/rhiz0me/operator/internal/cli"
)

func main() {
	if err := cli.NewRootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}
