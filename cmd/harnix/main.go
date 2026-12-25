package main

import (
	"os"

	"github.com/Cole-Z/harnix/cmd/harnix/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		os.Exit(1)
	}
}
