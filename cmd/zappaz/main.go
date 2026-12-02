// Command zappaz is the API, realtime, MCP and SPA server.
package main

import (
	"fmt"
	"os"

	"github.com/benalexb/zappaz-go/internal/buildinfo"
)

const usage = "usage: zappaz [serve|migrate|create-admin|healthcheck|version]\n"

func main() {
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "migrate":
		os.Exit(runMigrate())
	case "serve", "create-admin":
		os.Exit(notReady(cmd))
	case "healthcheck":
		os.Exit(runHealthcheck())
	case "version":
		fmt.Printf("zappaz %s (%s)\n", buildinfo.Version, buildinfo.Commit)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func notReady(cmd string) int {
	fmt.Fprintf(os.Stderr, "zappaz %s: not implemented\n", cmd)
	return 1
}
