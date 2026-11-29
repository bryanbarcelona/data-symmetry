// Package build reports the version of the running binary.
//
// The git tag is the single source of truth for the version; nothing in
// the source tree holds a version number. Release builds (GoReleaser,
// packaging/build_wheels.py) inject the tag with
//
//	-ldflags "-X github.com/bryanbarcelona/data-symmetry/internal/build.Version=<version>"
//
// and `go install ...@vX.Y.Z` builds fall back to the module version Go
// embeds in the binary.
package build

import "runtime/debug"

// Version is set at link time for release builds, else from build info.
var Version = ""

func init() {
	if Version == "" {
		Version = fromBuildInfo()
	}
}

// fromBuildInfo returns the module version embedded by the Go toolchain
// (for `go install` and VCS-stamped local builds), or "dev".
func fromBuildInfo() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}
	v := info.Main.Version
	if len(v) > 1 && v[0] == 'v' {
		v = v[1:]
	}
	return v
}
