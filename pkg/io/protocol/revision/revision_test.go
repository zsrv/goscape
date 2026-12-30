package revision

import "testing"

// TestExpectedRevisionIs291 pins the rev-291 branch's wire revision.
// TS WorldConfig.ts:93 (4da090de) sets the engine revision to 291; World.ts
// rejects any other client revision with login reply 6. It does not fit one
// byte, so the wire carries it as the 0xff escape marker followed by a u2 —
// see login/req. The value belongs to the branch: every revision's predecessor
// of this test pinned its own.
func TestExpectedRevisionIs291(t *testing.T) {
	if Expected != 291 {
		t.Fatalf("revision.Expected = %d, want 291", Expected)
	}
}
