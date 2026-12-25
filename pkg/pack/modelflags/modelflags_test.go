package modelflags

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
	"github.com/zsrv/goscape/pkg/pack/maps"
)

// packed packs a world of eight npcs and eight locs, each with models of its
// own: npc n has model 2n and head 2n+1, loc n has model 16+n.
func packed(t *testing.T, files map[string]string) (outDir string) {
	t.Helper()
	src, out := t.TempDir(), t.TempDir()
	write := func(name, text string) {
		t.Helper()
		file := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{
		"seq", "category", "texture", "obj", "varp", "varbit", "varn", "vars", "inv", "spotanim", "idk", "flo", "mesanim",
		"dbtable", "dbrow", "interface", "animset", "anim", "base", "synth", "map", "midi", "param", "enum", "struct",
	} {
		write("pack/"+name+".pack", "")
	}
	write("pack/hunt.pack", "0=none\n")
	var models, npcs, locs, npcConfigs, locConfigs string
	for n := range 8 {
		id := string(rune('0' + n))
		models += pack2(2*n) + "=npc" + id + "\n" + pack2(2*n+1) + "=head" + id + "\n"
		npcs += id + "=n" + id + "\n"
		locs += id + "=l" + id + "\n"
		npcConfigs += "[n" + id + "]\nmodel1=npc" + id + "\nhead1=head" + id + "\n"
		locConfigs += "[l" + id + "]\nmodel=loc" + id + "\n"
	}
	for n := range 8 {
		models += pack2(16+n) + "=loc" + string(rune('0'+n)) + "\n"
	}
	write("pack/model.pack", models)
	write("pack/npc.pack", npcs)
	write("pack/loc.pack", locs)
	write("scripts/configs/all.npc", npcConfigs)
	write("scripts/configs/all.loc", locConfigs)
	for name, text := range files {
		write(name, text)
	}

	pack.ClearFsCache()
	if err := pack.PackConfigs(src, out, pack.NoVerify()); err != nil {
		t.Fatalf("PackConfigs: %v", err)
	}
	if err := maps.PackServerMaps(src, out); err != nil {
		t.Fatalf("PackServerMaps: %v", err)
	}
	return out
}

func pack2(n int) string { return string([]rune{rune('0' + n/10), rune('0' + n%10)}) }

// TestCollect holds every way a model comes to be flagged against
// tools/pack/media/ModelFlags.ts @fba2f4a3.
func TestCollect(t *testing.T) {
	npc := func(flags []int, n, bits int) { flags[2*n] |= bits; flags[2*n+1] |= bits }
	loc := func(flags []int, n, bits int) { flags[16+n] |= bits }

	for _, tt := range []struct {
		name       string
		files      map[string]string
		references []runescript.Reference
		want       func(flags []int)
	}{
		{"nothing uses them", nil, nil, func([]int) {}},
		{"on the map", map[string]string{
			"maps/m50_50.jm2":  "==== LOC ====\n0 5 7: 1 10\n0 6 7: 1 10\n1 5 7: 3 10 2\n==== NPC ====\n0 5 7: 2\n0 5 7: 4\n2 63 63: 6\n",
			"maps/m50_51.jm2":  "==== LOC ====\n0 5 7: 0 10\n",
			"maps/m48_148.jm2": "==== LOC ====\n0 0 0: 5 22\n==== NPC ====\n0 5 7: 2\n",
			"maps/m47_48.jm2":  "==== NPC ====\n0 5 7: 7\n",
		}, nil, func(flags []int) {
			loc(flags, 1, 0x4)
			loc(flags, 3, 0x4)
			loc(flags, 0, 0x4)
			loc(flags, 5, 0x5)
			npc(flags, 2, 0x5)
			npc(flags, 4, 0x4)
			npc(flags, 6, 0x4)
			npc(flags, 7, 0x5)
		}},
		{"in a script", nil, []runescript.Reference{{Type: "npc", ID: 1}, {Type: "loc", ID: 2}, {Type: "obj", ID: 3}, {Type: "npc", ID: 99}, {Type: "loc", ID: -1}, {Type: "no such type", ID: 4}},
			func(flags []int) { npc(flags, 1, 0x2); loc(flags, 2, 0x2) }},
		{"in an enum", map[string]string{
			"pack/enum.pack": "0=npcs\n1=locs\n2=ints\n",
			"scripts/configs/all.enum": "[npcs]\ninputtype=int\noutputtype=npc\nval=1,n3\nval=2,null\n" +
				"[locs]\ninputtype=npc\noutputtype=loc\nval=n5,l6\n[ints]\ninputtype=int\noutputtype=int\nval=1,4\n",
		}, nil, func(flags []int) { npc(flags, 3, 0x2); loc(flags, 6, 0x2) }},
		{"in a param", map[string]string{
			"pack/param.pack":            "0=turns_into\n1=becomes\n2=plain\n",
			"pack/struct.pack":           "0=s\n",
			"scripts/configs/all.param":  "[turns_into]\ntype=npc\ndefault=n0\n[becomes]\ntype=loc\n[plain]\ntype=int\ndefault=5\n",
			"scripts/configs/all.struct": "[s]\nparam=turns_into,n1\nparam=plain,2\n",
			"scripts/configs/more.npc":   "[extra]\nparam=becomes,l3\n",
			"scripts/configs/more.loc":   "[extraloc]\nmodel=loc7\nparam=turns_into,n4\n",
		}, nil, func(flags []int) {
			npc(flags, 0, 0x2)
			npc(flags, 1, 0x2)
			npc(flags, 4, 0x2)
			loc(flags, 3, 0x2)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, want := make([]int, 24), make([]int, 24)
			for i := range got {
				got[i], want[i] = 0x80, 0x80 // what is there already stays
			}
			if err := Collect(packed(t, tt.files), got, tt.references); err != nil {
				t.Fatal(err)
			}
			tt.want(want)
			if !slices.Equal(got, want) {
				t.Errorf("flags\n got %#x\nwant %#x", got, want)
			}
		})
	}
}
