package main

import (
	"fmt"
	"os"

	"github.com/chrisbliss18/vmyard/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
