package script

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed testdata/ts244_throw_sites.txt
var throwSites string

// The throw statements of the reference no vector reaches, and why each
// cannot be reached from a script (READ at 9aadcec4).
var (
	unreachedInvValidated = "every command that gets here validated the inv with InvTypeValid first, and Player.getInventory returns an inventory for every valid type (it creates one); INV_TOTALPARAM and INV_TOTALPARAM_STACK, which do not validate, are recorded at Player.ts:1682"
	unreachedHuntIterator = "HuntIterator's npc, obj and scenery forms serve the npc hunt of Npc.ts:983-991, which consumes them in the tick that made them; no command holds one"
)

var unreachedThrowSites = map[string]string{
	"Inventory.ts:54":  "Inventory.fromType(-1): both callers, Player.getInventory and World.getInventory, return null for -1 before they call it",
	"EntityList.ts:61": "EntityList.set with no free slot: next() has just handed out a free id, and ids and the free set change together",

	"Player.ts:1488": unreachedInvValidated,
	"Player.ts:1501": unreachedInvValidated,
	"Player.ts:1510": unreachedInvValidated,
	"Player.ts:1520": unreachedInvValidated,
	"Player.ts:1533": unreachedInvValidated,
	"Player.ts:1548": unreachedInvValidated,
	"Player.ts:1561": unreachedInvValidated,
	"Player.ts:1570": unreachedInvValidated,
	"Player.ts:1579": unreachedInvValidated,
	"Player.ts:1588": unreachedInvValidated,
	"Player.ts:1611": unreachedInvValidated,
	"Player.ts:1620": unreachedInvValidated,
	"Player.ts:1645": unreachedInvValidated,
	"Player.ts:1650": unreachedInvValidated,
	"Player.ts:1673": unreachedInvValidated,
	"InvOps.ts:101":  unreachedInvValidated,
	"InvOps.ts:406":  unreachedInvValidated,

	"Player.ts:1538": "invDel with a begin slot: only INV_DROPSLOT and BOTH_DROPSLOT pass one, and both read the slot with invGetSlot first, which throws for a slot outside the inventory",
	"Player.ts:1552": "invDelSlot: INV_DELSLOT reads the slot with invGetSlot first (InvOps.ts:154), and invMoveToSlot / invMoveFromSlot test validSlot themselves before they call it",

	"ScriptFile.ts:62": "ScriptFile.decode: thrown while the pack is loaded, not while a script runs (pkg/script's decode tests replay it)",
	"ScriptFile.ts:71": "ScriptFile.decode: as :62",

	"ScriptIterators.ts:100": unreachedHuntIterator,
	"ScriptIterators.ts:124": unreachedHuntIterator,
	"ScriptIterators.ts:147": unreachedHuntIterator,
}

// TestThrowSites_Coverage reads testdata/ts244_throw_sites.txt — written by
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
	if throws != 131 || reached != 105 || engine != 18 || validators != 33 {
		t.Errorf("%d throw statements, %d reached, %d engine-raised sites, %d validators; want 131, 105, 18, 33", throws, reached, engine, validators)
	}
}
