// Package buildinfo holds the version stamped at link time.
package buildinfo

// Version is the release version, overridden with -ldflags -X.
var Version = "dev"

// Commit is the short git revision, overridden with -ldflags -X.
var Commit string
