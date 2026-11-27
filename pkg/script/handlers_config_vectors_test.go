package script

import (
	_ "embed"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

var (
	//go:embed testdata/ts244_locconfigops_vectors.txt
	locConfigOpsVectors string
	//go:embed testdata/ts244_npcconfigops_vectors.txt
	npcConfigOpsVectors string
	//go:embed testdata/ts244_objconfigops_vectors.txt
	objConfigOpsVectors string
)

func TestLocConfigOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, locConfigOpsVectors, &vecOptions{rows: 91})
}

func TestNpcConfigOps_ReferenceVectors(t *testing.T) {
	// prep npcname: the first npc type with the empty string for a name, or
	// with none — no npc of this pin's content has either.
	var orig *objtype.NpcType
	replayVectors(t, npcConfigOpsVectors, &vecOptions{rows: 163,
		setup: func(fx *vecFixture) {
			id := fx.file.toks["NPCP"]
			if orig == nil {
				orig = fx.file.cfg.npcs[id]
			}
			fx.file.cfg.npcs[id] = orig
		},
		preps: map[string]func(*vecFixture, string){
			"npcname": func(fx *vecFixture, arg string) {
				changed := *orig
				changed.Name, changed.NameSet = "", arg == "empty"
				fx.file.cfg.npcs[changed.ID] = &changed
			},
		}})
}

func TestObjConfigOps_ReferenceVectors(t *testing.T) {
	replayVectors(t, objConfigOpsVectors, &vecOptions{rows: 252})
}
