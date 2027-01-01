package world

import (
	"testing"

	"github.com/goscape/goscape-services/pkg/playersave"
	"github.com/zsrv/goscape/pkg/objtype"
)

// The login service does not import the game, and reads the beginning of a save
// by itself (pkg/playersave). This holds it to what the game writes. A save
// that it does not take for one is refused, and the player's progress with it.
func TestTheServicesKnowASave(t *testing.T) {
	p, invTypes := newTestPlayerForLoadSave(t)
	p.playtime = 123456
	for i := range p.stats {
		p.stats[i] = int32(i+1) * 1000
	}
	save := p.Save(invTypes, &objtype.VarpTypeConfigs{})
	if playersave.MaxVersion != int(SavVersion) {
		t.Errorf("playersave.MaxVersion = %d, and the game writes version %d", playersave.MaxVersion, SavVersion)
	}
	if !playersave.Valid(save) {
		t.Error("playersave does not take a save of the game for one")
	}
	if ticks, ok := playersave.Playtime(save); !ok || int(ticks) != p.playtime {
		t.Errorf("Playtime = %d, %v, want %d", ticks, ok, p.playtime)
	}
	xp, ok := playersave.XP(save)
	if !ok {
		t.Fatal("playersave finds no experience in a save of the game")
	}
	for i := range xp {
		if int64(xp[i]) != int64(p.stats[i]) {
			t.Errorf("XP[%d] = %d, want %d", i, xp[i], p.stats[i])
		}
	}
	save[len(save)-1]++
	if playersave.Valid(save) {
		t.Error("playersave takes a broken save for one")
	}
}
