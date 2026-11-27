package world

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
)

// TestStatCheatsMatchTS replays testdata/statcheat/expected.json: ::setstat
// and ::advancestat for three stats and eighteen spellings of the level —
// missing, empty, unreadable, negative, 0, 1, 2, 50, 99, 100, 101, 150, hex,
// trailing letters, an exponent, eleven digits, a leading tab, a plus sign.
//
// The file was produced by RUNNING Engine-TS @3c16994c under bun:
// testdata/statcheat/gen.ts cuts the two arms out of ClientCheatHandler.handle
// (ClientCheatHandler.ts:401-431) and setLevel, addXp, getCombatLevel,
// getExpByLevel and getLevelByExp out of Player.ts, as text, and runs them on
// a player with every stat at level 40 and the stat under test drained to 35.
// For each cheat it records what handle() returned, whether anything threw
// (nothing does), the stat's xp, base level and current level, the combat
// level, whether the appearance was rebuilt, and the session-log lines.
//
//	bun run testdata/statcheat/gen.ts <Engine-TS checkout> > testdata/statcheat/expected.json
func TestStatCheatsMatchTS(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "statcheat", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Cheat        string   `json:"cheat"`
		Handled      *bool    `json:"handled"`
		Thrown       *string  `json:"thrown"`
		XP           int32    `json:"xp"`
		Base         uint8    `json:"base"`
		Level        uint8    `json:"level"`
		CombatBefore int      `json:"combatBefore"`
		Combat       int      `json:"combat"`
		Events       []string `json:"events"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("expected.json has no cases")
	}

	for _, tc := range cases {
		if tc.Thrown != nil || tc.Handled == nil {
			t.Fatalf("%q: TS threw (%v); the test does not model that", tc.Cheat, tc.Thrown)
		}
		statName := strings.ToUpper(strings.Split(tc.Cheat, " ")[1])
		stat, ok := objtype.PlayerStatMap[statName]
		if !ok {
			t.Fatalf("%q: no stat %s", tc.Cheat, statName)
		}

		p, _ := newTestPlayer(t)
		s := newTestServer(t)
		p.client.server = s
		p.staffModLevel = 3
		for i := range objtype.PlayerStatCount {
			p.baseLevels[i] = 40
			p.levels[i] = 40
			p.stats[i] = 373440
		}
		p.levels[stat] = 35
		p.combatLevel = p.calcCombatLevel()
		if p.combatLevel != tc.CombatBefore {
			t.Fatalf("%q: fixture combat level %d, TS %d", tc.Cheat, p.combatLevel, tc.CombatBefore)
		}
		p.masks = 0
		s.sessionLogs = nil

		handled, err := handleClientCheat(p, cheatPayload(tc.Cheat))
		if err != nil {
			t.Fatalf("%q: %v", tc.Cheat, err)
		}

		var wantLogs, gotLogs []string
		for _, e := range tc.Events {
			if msg, ok := strings.CutPrefix(e, "log "); ok {
				wantLogs = append(wantLogs, msg)
			}
		}
		for _, l := range s.sessionLogs {
			if l.EventType == LoggerEventTypeAdventure {
				gotLogs = append(gotLogs, l.Event)
			}
		}
		rebuilt := p.masks&rsbuf.MaskAppearance != 0

		if handled != *tc.Handled ||
			p.stats[stat] != tc.XP || p.baseLevels[stat] != tc.Base || p.levels[stat] != tc.Level ||
			p.combatLevel != tc.Combat || rebuilt != slices.Contains(tc.Events, "buildAppearance") ||
			!slices.Equal(gotLogs, wantLogs) {
			t.Errorf("%q:\n  got  handled=%v xp=%d base=%d level=%d combat=%d appearance=%v logs=%q\n  TS   handled=%v xp=%d base=%d level=%d combat=%d events=%q",
				tc.Cheat, handled, p.stats[stat], p.baseLevels[stat], p.levels[stat], p.combatLevel, rebuilt, gotLogs,
				*tc.Handled, tc.XP, tc.Base, tc.Level, tc.Combat, tc.Events)
		}
	}
}

// TestExpByLevelJS: getExpByLevel as JavaScript evaluates it — the values are
// the xp column of testdata/statcheat/expected.json for ::advancestat.
func TestExpByLevelJS(t *testing.T) {
	for _, tc := range []struct {
		level float64
		xp    int
		ok    bool
	}{
		{2, 830, true}, {50, 1013330, true}, {99, 130344310, true}, {100, 143911600, true},
		{1, 0, false}, {0, 0, false}, {-5, 0, false}, {101, 0, false}, {99999999999, 0, false},
	} {
		if xp, ok := objtype.ExpByLevelJS(tc.level); xp != tc.xp || ok != tc.ok {
			t.Errorf("ExpByLevelJS(%v) = %d, %v; TS %d, defined=%v", tc.level, xp, ok, tc.xp, tc.ok)
		}
	}
}
