// Command evic listens on event buses and serves what it heard over HTTP.
package main

import (
	"os"

	"github.com/hungovercoders/evic/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
