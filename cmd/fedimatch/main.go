package main

import (
	"os"

	"github.com/exiguus/fedimatch/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
