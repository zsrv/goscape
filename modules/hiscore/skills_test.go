package hiscore

import (
	"testing"

	"github.com/zsrv/goscape/pkg/skill"
)

// The boards are those of the skills that the revision has, whose names and
// places are pkg/skill's.
func TestSkillsOf(t *testing.T) {
	for _, revision := range skill.Revisions {
		skills := SkillsOf(revision)
		want := skill.Of(revision)
		got := skills.All()
		if len(got) != len(want) || len(got) < 19 {
			t.Fatalf("%d: %d boards, %d skills", revision, len(got), len(want))
		}
		for i, s := range got {
			if s != (Skill{Type: want[i].Stat + 1, Name: want[i].Name}) {
				t.Errorf("%d: board %+v of skill %+v", revision, s, want[i])
			}
			if by, ok := skills.ByName(s.Name); !ok || by != s {
				t.Errorf("%d: %s is %+v", revision, s.Name, by)
			}
		}
		if s, ok := skills.ByName(SkillOverall); !ok || s.Type != 0 {
			t.Errorf("%d: overall is %+v, %v", revision, s, ok)
		}
		if _, ok := skills.ByName("slayer"); ok != (revision >= 291) {
			t.Errorf("%d: a board for slayer: %v", revision, ok)
		}
		for _, name := range []string{"stat18", "stat19", "Attack", "nonsense", ""} { // callers normalize
			if _, ok := skills.ByName(name); ok {
				t.Errorf("%d: there is a board %q", revision, name)
			}
		}
	}
}

// The test environment has the skills of its revision, each with somebody
// first on its board.
func TestMadeUp_EveryRevision(t *testing.T) {
	for _, revision := range skill.Revisions {
		skills := SkillsOf(revision)
		made, err := newMadeUp(t.Context(), "main", skills, noopLogger())
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range append(skills.All(), Skill{Name: SkillOverall}) {
			rows, err := made.store.LeaderboardByOffset(t.Context(), "main", s.Type, 0, 1, testClock)
			if err != nil || len(rows) != 1 || rows[0].Username != "tester_001" {
				t.Errorf("%d: first in %s: %+v, %v", revision, s.Name, rows, err)
			}
		}
		made.close()
		if tester := Testers(revision)[0]; len(tester.Levels) != len(skills.all) || tester.Total != 99*len(skills.all) {
			t.Errorf("%d: %+v", revision, tester)
		}
	}
}

func TestTableForType(t *testing.T) {
	if got := TableForType(0); got != "hiscore_large" {
		t.Errorf("TableForType(0) = %q, want hiscore_large", got)
	}
	for _, typ := range []int{1, 5, 21} {
		if got := TableForType(typ); got != "hiscore" {
			t.Errorf("TableForType(%d) = %q, want hiscore", typ, got)
		}
	}
}
