// Package buildinfo carries the values stamped into the binary by the release
// pipeline (see cli/README.md, "构建与发布"). The defaults make a plain
// `go build` usable without ldflags.
package buildinfo

// These variables are overridden with -ldflags "-X ...". Keep the fully
// qualified paths in sync with any release script.
var (
	// Version is the semantic version of the CLI (without a leading "v").
	Version = "0.1.0-dev"
	// Commit is the git commit the binary was built from.
	Commit = "unknown"
	// BuildDate is the RFC3339 build timestamp.
	BuildDate = "unknown"
)
