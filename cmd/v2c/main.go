package main

import (
	"os"

	"github.com/al2m/v2-cli/internal/cli"
	"github.com/al2m/v2-cli/internal/tui"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, tui.Run))
}
