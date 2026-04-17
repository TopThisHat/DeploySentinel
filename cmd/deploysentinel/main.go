package main

import "github.com/deploysentinel/deploysentinel/internal/cli"

var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

func init() {
	cli.Version = version
	cli.Commit = commit
	cli.Date = date
}

func main() {
	cli.Execute()
}
