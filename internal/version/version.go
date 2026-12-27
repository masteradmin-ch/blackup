// Package version holds the build version of blackup.
package version

// Version is set at build time via -ldflags "-X .../internal/version.Version=...".
var Version = "dev"

// String returns the human readable version line.
func String() string { return "blackup " + Version }
