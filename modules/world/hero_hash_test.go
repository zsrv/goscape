package world

import (
	"testing"

	util "github.com/goscape/goscape-services/pkg/util/jstring"
)

// TestHeroPoints_KeyedByAccountNotSession pins the key of the hero-point
// ledgers: TS `heroPoints.addHero(player.hash64, points)` and
// `World.getPlayerByHash64(heroPoints.findHero())` (NpcOps.ts:130-136, 494;
// PlayerOps.ts:1204-1210, 1232 @1d25566c). hash64 is the base-37 username,
// so a contributor who logs out and back in — into whatever slot is free —
// is still the hero. goscape keyed the ledger by the session UID, which
// contains the slot.
func TestHeroPoints_KeyedByAccountNotSession(t *testing.T) {
	s := newTestServer(t)
	n := &Npc{heroPoints: NewHeroPoints(16)}

	// First session: slot 5.
	first, _ := newTestPlayer(t)
	first.username = "bob"
	first.username37 = util.ToBase37("bob")
	first.slot = 5
	first.uid = composeUID(first.username37, first.slot)
	s.players.set(5, first)
	n.AddHeroPoints(first.Hash64(), 30)

	// They log out and back in, into slot 9.
	s.players.remove(first)
	second, _ := newTestPlayer(t)
	second.username = "bob"
	second.username37 = util.ToBase37("bob")
	second.slot = 9
	second.uid = composeUID(second.username37, second.slot)
	s.players.set(9, second)

	if first.uid == second.uid {
		t.Fatal("precondition: the two sessions must have different UIDs")
	}
	if first.Hash64() != second.Hash64() {
		t.Fatal("Hash64 must not depend on the slot")
	}
	got := s.LookupPlayerByHash64(n.TopContributor())
	if got != second {
		t.Errorf("hero after relog: got %v, want the same account's new session", got)
	}
}
