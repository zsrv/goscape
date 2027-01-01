package pack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNAI198_PresencePin_HuntOpObj2TsBugTagged asserts the
// NAI-198-D-HUNT-OPOBJ2-TS-BUG deviation tag appears in pkg/pack/hunt.go
// as a comment. The tag flags goscape's literal port of the TS typo
// at HuntConfig.ts:201-202 ('opobj2' string maps to NpcMode.OPOBJ1,
// not OPOBJ2). Per [[pin_test_self_trigger_production_doc]], the pin
// matches against the tag identifier ONLY — not the bare string
// 'opobj2', which appears in the production case statement.
func TestNAI198_PresencePin_HuntOpObj2TsBugTagged(t *testing.T) {
	huntPath := filepath.Join("hunt.go")
	bytes, err := os.ReadFile(huntPath)
	if err != nil {
		t.Fatalf("read hunt.go: %v", err)
	}
	src := string(bytes)
	if !strings.Contains(src, "NAI-198-D-HUNT-OPOBJ2-TS-BUG") {
		t.Fatal("expected NAI-198-D-HUNT-OPOBJ2-TS-BUG tag-comment in pkg/pack/hunt.go")
	}
}
