package main

import (
	"os"

	"github.com/menkar-dev/doska/internal/app"
	"github.com/menkar-dev/doska/internal/extdev"
)

func main() {
	// the tools of an extension author need no database and read no settings of the board
	if len(os.Args) > 1 && os.Args[1] == "ext" {
		os.Exit(extdev.Main(os.Args[2:], os.Stdout, os.Stderr))
	}
	app.Main()
}
