package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// usesLine matches a workflow line that runs an action or a reusable
// workflow, and captures what it runs.
var usesLine = regexp.MustCompile(`^\s*-?\s*uses:\s*(\S+)`)

// pinnedAction is owner/repo[/path]@<full commit hash>.
var pinnedAction = regexp.MustCompile(`^[^@\s]+@[0-9a-f]{40}$`)

// TestWorkflowActionsArePinnedByCommit fails, naming file:line, when a
// workflow runs somebody else's action by tag or branch. A tag such as @v7
// is a name its owner can point at other code at any time, and that code runs
// with this repository's token and, in the release workflow, builds what we
// publish; a full commit hash cannot be moved. The version each hash stands
// for is kept in a comment beside it. Only this repository's own workflows
// and actions (./...) are exempt.
func TestWorkflowActionsArePinnedByCommit(t *testing.T) {
	root := moduleRoot(t)
	files, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no workflow files under .github/workflows; the scan is broken")
	}

	seen := 0
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, file)
		n := 0
		for line := range strings.SplitSeq(string(src), "\n") {
			n++
			m := usesLine.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			seen++
			ref := strings.Trim(m[1], `"'`)
			if strings.HasPrefix(ref, "./") {
				continue
			}
			if !pinnedAction.MatchString(ref) {
				t.Errorf("%s:%d: %s is not pinned by a full commit hash (write owner/repo@<40 hex digits> # vX.Y.Z)", rel, n, ref)
			}
		}
	}
	if seen == 0 {
		t.Fatal("found no `uses:` line in any workflow; the scan is broken")
	}
}
