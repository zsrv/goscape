package script

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed testdata/ts225_throw_sites.txt
var throwSites string

// The throw statements of the reference no vector reaches, and why each
// cannot be reached from a script (READ at e1dea19f).
var (
	unreachedInvValidated = "every command that gets here validated the inv with InvTypeValid first, and Player.getInventory returns an inventory for every valid type (it creates one); INV_TOTALPARAM and INV_TOTALPARAM_STACK, which do not validate, are recorded at Player.ts:1671"
	unreachedHuntIterator = "HuntIterator serves the npc hunt of Npc.ts (:924, :976-984), which consumes it in the tick that made it; no command holds one"
)

var unreachedThrowSites = map[string]string{
	"Inventory.ts:54":  "Inventory.fromType(-1): both callers, Player.getInventory and World.getInventory, return null for -1 before they call it",
	"EntityList.ts:60": "EntityList.set with no free slot: next() has just handed out a free id, and ids and the free set change together",

	"Player.ts:1477": unreachedInvValidated,
	"Player.ts:1490": unreachedInvValidated,
	"Player.ts:1499": unreachedInvValidated,
	"Player.ts:1509": unreachedInvValidated,
	"Player.ts:1522": unreachedInvValidated,
	"Player.ts:1537": unreachedInvValidated,
	"Player.ts:1550": unreachedInvValidated,
	"Player.ts:1559": unreachedInvValidated,
	"Player.ts:1568": unreachedInvValidated,
	"Player.ts:1577": unreachedInvValidated,
	"Player.ts:1600": unreachedInvValidated,
	"Player.ts:1609": unreachedInvValidated,
	"Player.ts:1634": unreachedInvValidated,
	"Player.ts:1639": unreachedInvValidated,
	"Player.ts:1662": unreachedInvValidated,
	"InvOps.ts:100":  unreachedInvValidated,
	"InvOps.ts:405":  unreachedInvValidated,

	"Player.ts:1527": "invDel with a begin slot: only INV_DROPSLOT and BOTH_DROPSLOT pass one (InvOps.ts:240, :711), and both read the slot with invGetSlot first, which throws for a slot outside the inventory",
	"Player.ts:1541": "invDelSlot: INV_DELSLOT reads the slot with invGetSlot first (InvOps.ts:153), and invMoveToSlot / invMoveFromSlot test validSlot themselves before they call it",

	"ScriptFile.ts:61": "ScriptFile.decode: thrown while the pack is loaded, not while a script runs (pkg/script's decode tests replay it)",
	"ScriptFile.ts:70": "ScriptFile.decode: as :61",

	"ScriptIterators.ts:81":  unreachedHuntIterator,
	"ScriptIterators.ts:101": unreachedHuntIterator,
	"ScriptIterators.ts:125": unreachedHuntIterator,
	"ScriptIterators.ts:148": unreachedHuntIterator,

	"PlayerOps.ts:1233": "HUNTNEXT's `instanceof Player` test: PlayerHuntAllCommandIterator yields players only",
}

// TestThrowSites_Coverage reads testdata/ts225_throw_sites.txt — written by
// the vector generators from the run that wrote the vectors: every `throw`
// of the reference's script runtime and of the entity code its handlers call
// into, with the number of recorded calls that threw there. Every site is
// either reached by a vector — whose message the replays then hold goscape
// to — or listed above with the reason no script can reach it; and every
// validator of ScriptValidators.ts has rejected an input.
func TestThrowSites_Coverage(t *testing.T) {
	var throws, reached, engine, validators int
	seen := map[string]bool{}
	for line := range strings.SplitSeq(throwSites, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 {
			t.Fatalf("bad line %q", line)
		}
		kind, at, calls := f[0], f[1], f[2]
		switch kind {
		case "throw":
			throws++
			seen[at] = true
			reason, listed := unreachedThrowSites[at]
			switch {
			case calls == "0" && !listed:
				t.Errorf("%s: no vector reaches it and no reason says why: %s", at, f[3])
			case calls != "0" && listed:
				t.Errorf("%s: listed as unreachable (%s) and reached by %s calls", at, reason, calls)
			case calls != "0":
				reached++
			}
		case "engine":
			engine++
		case "validator":
			validators++
			if calls == "0" {
				t.Errorf("validator %s: no vector has it reject an input", at)
			}
		default:
			t.Fatalf("bad line %q", line)
		}
	}
	for at := range unreachedThrowSites {
		if !seen[at] {
			t.Errorf("%s: listed as unreachable, and the reference has no throw there", at)
		}
	}
	if throws != 133 || reached != 105 || engine != 17 || validators != 33 {
		t.Errorf("%d throw statements, %d reached, %d engine-raised sites, %d validators; want 133, 105, 17, 33", throws, reached, engine, validators)
	}
}
