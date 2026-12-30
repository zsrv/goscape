package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/pack"
)

// buildNpcCfgIdx builds a single-entry ConfigIdx from raw opcode bytes.
func buildNpcCfgIdx(body []byte) *ConfigIdx {
	idx := packet.NewPacket([]byte{
		0, 1,
		byte(len(body) >> 8), byte(len(body)),
	})
	dat := make([]byte, 2+len(body))
	copy(dat[2:], body)
	cfg, err := ReadConfigIdx(idx, packet.NewPacket(dat))
	if err != nil {
		panic(err)
	}
	return cfg
}

// TestUnpackNpc_Opcode2_Name checks name= emission.
func TestUnpackNpc_Opcode2_Name(t *testing.T) {
	body := append([]byte{2}, []byte("Hans\x0a")...)
	body = append(body, 0)
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "hans"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[hans]", "name=Hans"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode3_Desc checks desc= emission.
func TestUnpackNpc_Opcode3_Desc(t *testing.T) {
	body := append([]byte{3}, []byte("A goblin.\x0a")...)
	body = append(body, 0)
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "goblin"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[goblin]", "desc=A goblin."}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode12_Size checks size= with signed byte.
func TestUnpackNpc_Opcode12_Size(t *testing.T) {
	body := []byte{12, 0xFF, 0} // -1 as signed byte
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "size=-1"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode13_ReadyAnimFallback verifies the odd 'seq_ N' spacing (with space).
// TS NpcConfig.ts:83 uses 'seq_ ' + readyanimId (note the space before the number).
func TestUnpackNpc_Opcode13_ReadyAnimFallback_OddSpace(t *testing.T) {
	body := []byte{13, 0x00, 42, 0} // readyanimId=42, not in SeqPack
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "readyanim=seq_ 42"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode14_WalkAnimFallback verifies the odd 'seq_ N' spacing (with space).
// TS NpcConfig.ts:88 uses 'seq_ ' + walkanimId (note the space before the number).
func TestUnpackNpc_Opcode14_WalkAnimFallback_OddSpace(t *testing.T) {
	body := []byte{14, 0x00, 99, 0} // walkanimId=99, not in SeqPack
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "walkanim=seq_ 99"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode17_WalkAnimCommaJoined tests 4-id comma-joined walkanim.
// Fallback for opcode 17 uses 'seq_' + id (NO space — NpcConfig.ts:98).
func TestUnpackNpc_Opcode17_WalkAnim_FallbackNoSpace(t *testing.T) {
	body := []byte{
		17,
		0x00, 10, // walkanimId=10 (not in pack)
		0x00, 11, // walkanim_b=11
		0x00, 12, // walkanim_l=12
		0x00, 13, // walkanim_r=13
		0,
	}
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "walkanim=seq_10,seq_11,seq_12,seq_13"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode17_WalkAnim_RegistryHit tests 4-id comma-joined with pack lookup.
func TestUnpackNpc_Opcode17_WalkAnim_RegistryHit(t *testing.T) {
	seqPack := makeMultiPackFile(map[int]string{
		10: "walk_f", 11: "walk_b", 12: "walk_l", 13: "walk_r",
	})
	body := []byte{
		17,
		0x00, 10, 0x00, 11, 0x00, 12, 0x00, 13,
		0,
	}
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, seqPack, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "walkanim=walk_f,walk_b,walk_l,walk_r"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode95_Vislevel0_Hide checks vislevel=hide when value is 0.
func TestUnpackNpc_Opcode95_Vislevel0_Hide(t *testing.T) {
	body := []byte{95, 0x00, 0x00, 0} // vislevel=0
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "vislevel=hide"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode95_Vislevel_Nonzero checks vislevel=N when value != 0.
func TestUnpackNpc_Opcode95_Vislevel_Nonzero(t *testing.T) {
	body := []byte{95, 0x00, 0x05, 0} // vislevel=5
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "vislevel=5"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode1_ModelRename_CollisionSuffix_i2 tests npc collision format: namei2.
// NpcConfig uses 'npc_' + name + 'i' + i (NO underscore before i).
func TestUnpackNpc_RenameModel_CollisionSuffix_i2(t *testing.T) {
	srcDir := setupModelTree(t, "model_1")
	modelPack := makeMultiPackFile(map[int]string{
		1: "model_1",
		2: "npc_goblin", // collision
	})

	body := []byte{1, 1, 0x00, 0x01, 0} // count=1, modelId=1
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "goblin"), nil, nil, nil, nil, modelPack, nil, srcDir, nil, nil)
	want := []string{"[goblin]", "model1=npc_goblini2"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode60_HeadModels checks head model emission.
func TestUnpackNpc_Opcode60_HeadModels(t *testing.T) {
	srcDir := setupModelTree(t, "model_20")
	modelPack := makePackFile(20, "model_20")

	body := []byte{60, 1, 0x00, 0x14, 0} // count=1, modelId=20
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "hans"), nil, nil, nil, nil, modelPack, nil, srcDir, nil, nil)
	want := []string{"[hans]", "head1=npc_hans_head"}
	assertLines(t, want, got)

	dest := filepath.Join(srcDir, "models", "npc", "npc_hans_head.ob2")
	if _, err := os.Stat(dest); err != nil {
		t.Errorf("renamed file missing: %v", err)
	}
}

// TestUnpackNpc_Opcode93_Minimap checks minimap=no.
func TestUnpackNpc_Opcode93_Minimap(t *testing.T) {
	body := []byte{93, 0}
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "minimap=no"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode99_AlwaysOnTop checks alwaysontop=yes.
func TestUnpackNpc_Opcode99_AlwaysOnTop(t *testing.T) {
	body := []byte{99, 0}
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "alwaysontop=yes"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Opcode102_Headicon checks headicon=N.
func TestUnpackNpc_Opcode102_Headicon(t *testing.T) {
	body := []byte{102, 0x00, 0x07, 0} // headicon=7
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[npc]", "headicon=7"}
	assertLines(t, want, got)
}

// TestUnpackNpc_Recol_DenseThreshold100 checks that dense recol uses >= 100 threshold.
func TestUnpackNpc_Recol_DenseThreshold100(t *testing.T) {
	// src=150 >= 100 → recol path
	body := []byte{
		40, 1, // count=1
		0x00, 150, // recolSrc[0]=150
		0x00, 50, // recolDst[0]=50
		0,
	}
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "npc"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	foundS, foundD := false, false
	for _, line := range got {
		if len(line) >= 8 && line[:8] == "recol1s=" {
			foundS = true
		}
		if len(line) >= 8 && line[:8] == "recol1d=" {
			foundD = true
		}
	}
	if !foundS || !foundD {
		t.Errorf("expected recol1s= and recol1d=, got: %v", got)
	}
}

// TestUnpackNpc_UnknownOpcode checks warning emission.
func TestUnpackNpc_UnknownOpcode(t *testing.T) {
	body := []byte{77, 0}
	cfg := buildNpcCfgIdx(body)
	var warns []string
	unpackNpc(cfg, 0, nil, 0, nil, nil, nil, nil, nil, nil, nil, "", captureWarnings(&warns), nil)
	if len(warns) == 0 || warns[0] != "unknown npc code 77" {
		t.Errorf("want [\"unknown npc code 77\"], got %v", warns)
	}
}

// --- rev-254 additions (TS @2e3bcf43) ---

// TestUnpackNpc_Opcode106_Multinpc: as code 77 of a loc.
//
// TS source: NpcConfig.ts:171-188 @4da090de.
func TestUnpackNpc_Opcode106_Multinpc(t *testing.T) {
	npcs := makePackFile(3, "imp_dead")
	varbits, varps := makePackFile(9, "imp_state"), makePackFile(8, "imp_varp")
	for _, tc := range []struct {
		body []byte
		want []string
	}{
		{[]byte{106, 0, 9, 0xff, 0xff, 2, 0, 3, 0xff, 0xff, 0, 4, 0}, []string{"[]", "multivar=imp_state", "multinpc=0,imp_dead", "multinpc=2,npc_4"}},
		{[]byte{106, 0xff, 0xff, 0, 8, 0, 0, 3, 0}, []string{"[]", "multivar=imp_varp", "multinpc=0,imp_dead"}},
	} {
		assertLines(t, tc.want, unpackNpc(buildNpcCfgIdx(tc.body), 0, nil, 0, npcs, nil, nil, varbits, varps, nil, nil, "", nil, nil))
	}
}

// TestUnpackNpc_Opcode103_Turnspeed pins turnspeed= from g2.
//
// TS source: NpcConfig.ts:163-165 @2e3bcf43.
func TestUnpackNpc_Opcode103_Turnspeed(t *testing.T) {
	body := []byte{103, 0x01, 0x00, 0} // turnspeed=256
	cfg := buildNpcCfgIdx(body)
	got := unpackNpc(cfg, 0, nil, 0, makePackFile(0, "imp"), nil, nil, nil, nil, nil, nil, "", nil, nil)
	want := []string{"[imp]", "turnspeed=256"}
	assertLines(t, want, got)
}

// TestUnpackNpc_RenameGuard pins the 254 model-rename guard at both code 1 and
// code 60: `(compare && id < compare.size) || modelId < modelRenameOffset` keeps
// the packed name (no rename, no fs move); otherwise renameModel runs.
//
// TS source: NpcConfig.ts:68-74 + 129-135 @2e3bcf43.
func TestUnpackNpc_RenameGuard(t *testing.T) {
	body := []byte{1, 1, 0x00, 0x01, 0} // count=1, modelId=1

	t.Run("compare_id_in_range_keeps_packed_name", func(t *testing.T) {
		srcDir := setupModelTree(t, "model_1")
		modelPack := makePackFile(1, "model_1")
		cfg := buildNpcCfgIdx(body)
		compare := &ConfigIdx{Size: 5} // id 0 < 5 → guard fires
		got := unpackNpcWith(cfg, 0, compare, 0, makePackFile(0, "goblin"), modelPack, srcDir)
		assertLines(t, []string{"[goblin]", "model1=model_1"}, got)
		// no fs move
		if _, err := os.Stat(filepath.Join(srcDir, "models", "npc", "npc_goblin.ob2")); err == nil {
			t.Error("guard must not move the model file")
		}
	})

	t.Run("model_below_offset_keeps_packed_name", func(t *testing.T) {
		srcDir := setupModelTree(t, "model_1")
		modelPack := makePackFile(1, "model_1")
		cfg := buildNpcCfgIdx(body)
		got := unpackNpcWith(cfg, 0, nil, 10, makePackFile(0, "goblin"), modelPack, srcDir) // 1 < 10
		assertLines(t, []string{"[goblin]", "model1=model_1"}, got)
	})

	t.Run("model_at_or_above_offset_renames", func(t *testing.T) {
		srcDir := setupModelTree(t, "model_1")
		modelPack := makePackFile(1, "model_1")
		cfg := buildNpcCfgIdx(body)
		got := unpackNpcWith(cfg, 0, nil, 1, makePackFile(0, "goblin"), modelPack, srcDir) // 1 >= 1
		assertLines(t, []string{"[goblin]", "model1=npc_goblin"}, got)
	})

	t.Run("compare_id_out_of_range_renames", func(t *testing.T) {
		srcDir := setupModelTree(t, "model_1")
		modelPack := makePackFile(1, "model_1")
		cfg := buildNpcCfgIdx(body)
		compare := &ConfigIdx{Size: 0} // id 0 >= 0 → guard half false; offset 0 → rename
		got := unpackNpcWith(cfg, 0, compare, 0, makePackFile(0, "goblin"), modelPack, srcDir)
		assertLines(t, []string{"[goblin]", "model1=npc_goblin"}, got)
	})

	t.Run("head_guard_keeps_packed_name", func(t *testing.T) {
		srcDir := setupModelTree(t, "model_20")
		modelPack := makePackFile(20, "model_20")
		headBody := []byte{60, 1, 0x00, 0x14, 0}
		cfg := buildNpcCfgIdx(headBody)
		got := unpackNpcWith(cfg, 0, nil, 21, makePackFile(0, "hans"), modelPack, srcDir) // 20 < 21
		assertLines(t, []string{"[hans]", "head1=model_20"}, got)
	})
}

// unpackNpcWith is a test shorthand threading compare/modelRenameOffset into
// the full unpackNpc parameter list.
func unpackNpcWith(cfg *ConfigIdx, id int, compare *ConfigIdx, offset int, npcPack, modelPack *pack.PackFile, srcDir string) []string {
	return unpackNpc(cfg, id, compare, offset, npcPack, nil, nil, nil, nil, modelPack, nil, srcDir, nil, nil)
}
