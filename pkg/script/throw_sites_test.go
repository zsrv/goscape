package script

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed testdata/ts244_throw_sites.txt
var throwSites string

// unreachedThrowSites are the throw statements of the reference no recorded
// call reaches, by file and the start of the message, and why no script can
// reach them (READ at 1d25566c).
var unreachedThrowSites = []struct{ file, message, reason string }{
	{"engine/Inventory.ts", "Invalid inventory type", "Inventory.fromType(-1): Player.getInventory and World.getInventory return null for -1 before they call it"},
	{"engine/entity/EntityList.ts", "[EntityList] invalid or occupied id", "NPC_ADD's id comes from next(), which gives a free one"},
	{"engine/entity/EntityList.ts", "[EntityList] cannot find available entities slot.", "as above: next() has thrown before when there is none"},
	{"engine/entity/Player.ts", "inv", "the command validated the inv with InvTypeValid, and getInventory gives an inventory for every valid type; a slot past the end was caught by invGetSlot, which INV_DELSLOT, INV_DROPSLOT and BOTH_DROPSLOT call first"},
	{"engine/script/handlers/InvOps.ts", "inv is null", "InvTypeValid comes first, and getInventory gives an inventory for every valid type"},
	{"engine/entity/Npc.ts", "[Npc]", "the npc's own turn, not a script"},
	{"engine/script/ScriptFile.ts", "Invalid script file", "the loader, not a running script"},
	{"engine/script/ScriptIterators.ts", "[HuntIterator]", "HuntIterator serves the npc hunt of Npc.ts, which consumes it in the tick that made it; the commands' own hunt iterators throw at other lines, which are reached"},
	{"engine/script/handlers/PlayerOps.ts", "[ServerOps] huntnext command must result instance of Player.", "HUNTNEXT's iterator yields players only"},
}

// TestThrowSites_Coverage reads the list of every `throw` of the reference's
// script runtime and of the entity code its handlers call into, with the
// number of recorded calls that threw there — written by the run that wrote
// the vectors (testdata/ts244gen/sites.mts). A statement is either reached,
// and the replays hold goscape to its message, or no script can reach it, for
// a reason given above.
func TestThrowSites_Coverage(t *testing.T) {
	throws, reached := 0, 0
	used := make([]int, len(unreachedThrowSites))
	for line := range strings.SplitSeq(strings.TrimSpace(throwSites), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.SplitN(line, "\t", 3)
		if len(f) != 3 {
			t.Fatalf("bad line %q", line)
		}
		throws++
		if f[1] != "0" {
			reached++
			continue
		}
		file, _, _ := strings.Cut(f[0], ":")
		_, message, _ := strings.Cut(f[2], "Error(")
		message = strings.TrimLeft(message, "'`")
		found := false
		for i, u := range unreachedThrowSites {
			if u.file == file && strings.HasPrefix(message, u.message) {
				used[i]++
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s: no recorded call throws there and no reason says why: %s", f[0], f[2])
		}
	}
	for i, n := range used {
		if n == 0 {
			t.Errorf("%s %q: a reason for a throw that does not exist or is reached", unreachedThrowSites[i].file, unreachedThrowSites[i].message)
		}
	}
	if throws != 140 || reached != 105 {
		t.Errorf("%d throw statements, %d reached; want 140, 105", throws, reached)
	}
}
