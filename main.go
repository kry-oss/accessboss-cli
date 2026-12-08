package main

import "github.com/kry-oss/accessboss-cli/cmd"

var version = "dev" // overridden by GoReleaser: -X main.version={{.Version}}

func main() {
	cmd.Execute(version)
}
