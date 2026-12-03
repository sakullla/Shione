// Package buildinfo carries the release version stamped into the binary.
package buildinfo

// Version is the release tag of this build. Release builds set it with
// -ldflags "-X github.com/tideecho/tideecho/internal/buildinfo.Version=<tag>";
// local builds report "dev".
var Version = "dev"
