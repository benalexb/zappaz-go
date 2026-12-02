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
	case "serve":
		os.Exit(runServe())
	case "create-admin":
		os.Exit(runCreateAdmin())
	case "healthcheck":
		os.Exit(runHealthcheck())
	case "version":
		fmt.Printf("zappaz %s (%s)\n", buildinfo.Version, buildinfo.Commit)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}
