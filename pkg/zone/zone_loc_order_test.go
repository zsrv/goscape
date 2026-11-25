package zone

import (
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/entity"
)

// TestZone_LocListOrder_TS walks z.Locs through the operations that reorder
// TS's zone loc list and compares the order after each one.
//
// The expected orders come from running Engine-TS's LinkList and Linkable
// (src/datastruct @3c16994c) under bun through the list operations of
// Zone.addStaticLoc, addLoc, changeLoc and removeLoc (Zone.ts:204-256),
// transcribed from the source; Zone.ts itself needs the whole engine to
// load. A, B, C are static (RESPAWN) locs, D and E dynamic (DESPAWN), F is
// FOREVER.
func TestZone_LocListOrder_TS(t *testing.T) {
	z := NewZoneMap().Get(0, 3200, 3200)
	locs := map[string]*entity.Loc{}
	names := map[*entity.Loc]string{}
	mk := func(name string, lc entity.Lifecycle, x int) *entity.Loc {
		loc := entity.NewLoc(0, x, 3200, 1, 1, lc, 100+x, 10, 0)
		locs[name] = loc
		names[loc] = name
		return loc
	}
	mk("A", entity.LifecycleRespawn, 3200)
	mk("B", entity.LifecycleRespawn, 3201)
	mk("C", entity.LifecycleRespawn, 3202)
	mk("D", entity.LifecycleDespawn, 3203)
	mk("E", entity.LifecycleDespawn, 3204)
	mk("F", entity.LifecycleForever, 3205)

	order := func() string {
		var out []string
		for _, loc := range z.Locs {
			out = append(out, names[loc])
		}
		return strings.Join(out, " ")
	}

	steps := []struct {
		what string
		do   func()
		want string
	}{
		{"statics A B C F", func() {
			z.AddStaticLoc(locs["A"])
			z.AddStaticLoc(locs["B"])
			z.AddStaticLoc(locs["C"])
			z.AddStaticLoc(locs["F"])
		}, "A B C F"},
		{"addLoc D, E (dynamic)", func() { z.AddLoc(locs["D"]); z.AddLoc(locs["E"]) }, "A B C F D E"},
		// A changed loc goes to the end, static or dynamic.
		{"changeLoc A (static)", func() { z.ChangeLoc(locs["A"]) }, "B C F D E A"},
		{"changeLoc D (dynamic)", func() { z.ChangeLoc(locs["D"]) }, "B C F E A D"},
		// A removed static loc stays in the list, at the end.
		{"removeLoc B (static)", func() { z.RemoveLoc(locs["B"]) }, "C F E A D B"},
		// Bringing a static loc back does not move it.
		{"addLoc B (static comes back)", func() { z.AddLoc(locs["B"]) }, "C F E A D B"},
		{"removeLoc E (dynamic)", func() { z.RemoveLoc(locs["E"]) }, "C F A D B"},
		{"removeLoc C (static)", func() { z.RemoveLoc(locs["C"]) }, "F A D B C"},
		{"changeLoc C (removed static)", func() { z.ChangeLoc(locs["C"]) }, "F A D B C"},
		// TS relinks a loc that is no longer in the list.
		{"changeLoc E (not in the list)", func() { z.ChangeLoc(locs["E"]) }, "F A D B C E"},
		// addTail moves a linked node; it does not link it twice.
		{"addLoc D (already in the list)", func() { z.AddLoc(locs["D"]) }, "F A B C E D"},
		// Only RESPAWN locs are re-appended on removal.
		{"removeLoc F (FOREVER)", func() { z.RemoveLoc(locs["F"]) }, "A B C E D"},
	}
	for _, step := range steps {
		step.do()
		if got := order(); got != step.want {
			t.Fatalf("after %s: order %q, TS has %q", step.what, got, step.want)
		}
	}

	// changeLoc marks the loc active (Zone.ts:231), removeLoc inactive.
	if !locs["C"].IsActive || locs["F"].IsActive {
		t.Errorf("C active=%v (want true, changed after removal), F active=%v (want false, removed)",
			locs["C"].IsActive, locs["F"].IsActive)
	}
}
