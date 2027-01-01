// Package build says what a binary was built from.
package build

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Version is the release (rev291-v1.0.0), or the branch and the commit, and
// Revision the commit. The Makefile sets them (-ldflags -X).
var (
	Version  = "unknown"
	Revision string
)

func init() {
	if Revision != "" {
		return
	}
	// A plain `go build` knows the commit too, `go run` does not.
	Revision = "unknown"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" && len(setting.Value) >= 7 {
				Revision = setting.Value[:7]
			}
		}
	}
}

// String is what --version prints after the name of the program.
func String() string {
	return fmt.Sprintf("%s (commit %s, %s)", Version, Revision, runtime.Version())
}
