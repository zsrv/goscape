package app

import (
	"testing"

	"github.com/goscape/goscape-services/pkg/skill"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/objtype"
)

// The services do not import the game, and have a table of the skills of every
// revision instead (pkg/skill). This holds what it says of this revision to
// the game's own.
func TestTheServicesKnowTheSkills(t *testing.T) {
	if skill.Slots != objtype.PlayerStatCount || skill.MaxXP != objtype.MaxXP {
		t.Errorf("slots %d, most experience %d; the game has %d, %d", skill.Slots, skill.MaxXP, objtype.PlayerStatCount, objtype.MaxXP)
	}
	got := map[int]string{}
	for _, s := range skill.Of(revision.Expected) {
		got[s.Stat] = s.Name
	}
	for stat, enabled := range objtype.PlayerStatEnabled {
		want := ""
		if enabled {
			want = objtype.PlayerStatNames[stat]
		}
		if got[stat] != want {
			t.Errorf("place %d: %q, the game has %q", stat, got[stat], want)
		}
	}
	for level := -1; level <= 101; level++ {
		xp := objtype.GetExpByLevel(level)
		if got := skill.XP(level); got != xp {
			t.Errorf("XP(%d) = %d, the game has %d", level, got, xp)
		}
		for _, xp := range []int{xp - 1, xp, xp + 1} {
			if got, want := skill.Level(xp), objtype.GetLevelByExp(xp); got != want {
				t.Errorf("Level(%d) = %d, the game has %d", xp, got, want)
			}
		}
	}
}
