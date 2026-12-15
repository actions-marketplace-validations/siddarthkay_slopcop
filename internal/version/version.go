// Package version carries the build identity. Values are set by the linker in
// a release build and fall back to something honest in a `go build`.
package version

import "runtime/debug"

var (
	// Version is the release tag, set with
	// -ldflags "-X github.com/siddarthkay/slopcop/internal/version.Version=v1.2.3".
	Version = "dev"
	// Commit is the revision the binary was built from.
	Commit = ""
	// Date is the build timestamp.
	Date = ""
)

func init() {
	if Commit != "" {
		return
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			Commit = s.Value
		case "vcs.time":
			Date = s.Value
		}
	}
}

// String is the one-line identity printed by `slopcop version`.
func String() string {
	out := "slopcop " + Version
	if Commit != "" {
		short := Commit
		if len(short) > 12 {
			short = short[:12]
		}
		out += " (" + short + ")"
	}
	if Date != "" {
		out += " built " + Date
	}
	return out
}
