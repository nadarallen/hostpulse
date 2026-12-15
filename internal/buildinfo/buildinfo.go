// Package buildinfo exposes build-time version metadata and the Go runtime version.
package buildinfo

import (
	"fmt"
	"runtime"
)

var (
	// Version is the semantic version or git describe string, set via -ldflags "-X github.com/nadarallen/hostpulse/internal/buildinfo.Version=...".
	Version = "dev"

	// Commit is the short git commit SHA, set via -ldflags "-X github.com/nadarallen/hostpulse/internal/buildinfo.Commit=...".
	Commit = "none"
)

// Info describes the hostpulse build version, commit hash, and Go toolchain version.
type Info struct {
	Version   string
	Commit    string
	GoVersion string
}

// Get returns the current build metadata using runtime.Version for GoVersion.
func Get() Info {
	return Info{
		Version:   Version,
		Commit:    Commit,
		GoVersion: runtime.Version(),
	}
}

// String formats Info as "hostpulse <version> (commit <commit>, <go version>)".
func (i Info) String() string {
	return fmt.Sprintf("hostpulse %s (commit %s, %s)", i.Version, i.Commit, i.GoVersion)
}
