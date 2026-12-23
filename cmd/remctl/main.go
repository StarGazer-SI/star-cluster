package main

import (
	"os"

	"github.com/StarGazer-SI/star-cluster/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
