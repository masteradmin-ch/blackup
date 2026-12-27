package main

import (
	"os"

	"github.com/masteradmin-ch/blackup/internal/cli"
)

func main() { os.Exit(cli.Main(os.Args[1:])) }
