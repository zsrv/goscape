package revision

import "testing"

// TestExpectedRevisionIs289 pins the rev-289 branch's wire revision.
// TS WorldConfig.ts:92 (d27dc320) sets the engine revision to 289; World.ts
// rejects any other client revision with login reply 6. It does not fit one
// byte, so the wire carries it as the 0xff escape marker followed by a u2 —
// see login/req. The value belongs to the branch: every revision's predecessor
// of this test pinned its own.
func TestExpectedRevisionIs289(t *testing.T) {
	if Expected != 289 {
		t.Fatalf("revision.Expected = %d, want 289", Expected)
	}
}
