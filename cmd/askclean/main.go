// Command askclean helps you free disk space. It never deletes anything
// without asking you first.
package main

import "os"

// Set at release time by GoReleaser: -X main.version=... -X main.commit=...
// -X main.date=...
var version = "dev"
var commit, date string

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
