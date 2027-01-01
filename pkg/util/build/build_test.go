package build

import (
	"runtime"
	"testing"
)

func TestString(t *testing.T) {
	version, revision := Version, Revision
	t.Cleanup(func() { Version, Revision = version, revision })
	Version, Revision = "rev291-v1.0.0", "abc1234"
	if got, want := String(), "rev291-v1.0.0 (commit abc1234, "+runtime.Version()+")"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
}
