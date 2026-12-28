package main

import (
	"os"

	"github.com/menkar-dev/doska/internal/runner"
)

func main() { os.Exit(runner.Main(os.Args[1:])) }
