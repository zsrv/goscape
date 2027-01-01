package skill

import (
	"slices"
	"testing"
)

func TestOf(t *testing.T) {
	for _, revision := range []uint32{225, 244, 245, 254, 274, 289, 291} {
		got := Of(revision)
		want := 19
		if revision >= 291 {
			want = 20
		}
		if len(got) != want {
			t.Errorf("revision %d has %d skills, want %d", revision, len(got), want)
		}
		if has := slices.ContainsFunc(got, func(s Skill) bool { return s.Name == "slayer" }); has != (revision >= 291) {
			t.Errorf("revision %d: slayer: %v", revision, has)
		}
		for i, s := range got {
			if s.Stat >= Slots || i > 0 && s.Stat <= got[i-1].Stat {
				t.Errorf("revision %d: %v is out of place", revision, s)
			}
		}
	}
	// What one caller does with its list is nothing to the next.
	Of(291)[0].Name = "changed"
	if Of(291)[0].Name != "attack" {
		t.Error("the table can be changed through what Of returns")
	}
}

func TestLevelAndXP(t *testing.T) {
	for level, want := range map[int]int{-1: 0, 1: 0, 2: 830, 3: 1740, 10: 11540, 50: 1013330, 99: 130344310, 100: 130344310} {
		if got := XP(level); got != want {
			t.Errorf("XP(%d) = %d, want %d", level, got, want)
		}
	}
	for xp, want := range map[int]int{-5: 1, 0: 1, 829: 1, 830: 2, 831: 2, 1739: 2, 130344309: 98, 130344310: 99, MaxXP: 99} {
		if got := Level(xp); got != want {
			t.Errorf("Level(%d) = %d, want %d", xp, got, want)
		}
	}
	for level := 1; level <= 99; level++ {
		if got := Level(XP(level)); got != level {
			t.Errorf("Level(XP(%d)) = %d", level, got)
		}
	}
}
