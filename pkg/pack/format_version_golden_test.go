package pack

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// packFormatGolden is the SHA-256 of the packers' output over the fixed
// fixtures in TestPackFormatVersionGolden, at FormatVersion 3.
//
// It exists to make FormatVersion enforceable instead of aspirational. A
// format version is only as good as someone remembering to bump it, and that
// is exactly the discipline that failed during the rev-274 sync: the config
// opcodes moved, the per-family byte tests correctly failed and were updated,
// and nothing connected that to "the cached outputs are now wrong". This
// closes the loop — CI names the constant instead of relying on memory.
const packFormatGolden = "4a89fd93f658948f679d343dfacb0cf76303c321a819a8c831eec424d5f23ad8"

// TestPackFormatVersionGolden hashes the encoded output of one deterministic
// config per family. Any change to a packed byte moves the hash.
//
// IF THIS TEST FAILS AND THE CHANGE IS INTENDED:
//  1. Bump pack.FormatVersion in format_stamp.go (add a history line).
//  2. Replace packFormatGolden above with the hash the failure reports.
//
// Both steps, not just the second. Updating only the golden re-arms the exact
// trap this guards: every existing data/pack tree in the wild would keep its
// stale artifacts, because the recorded format still matches.
//
// Coverage is deliberately narrow — one small config per family, exercising
// the opcode-emission path rather than breadth of content. Breadth is what the
// per-family tests and the byte-parity gate against Server291-ref are for;
// this test only has to notice that SOMETHING moved.
func TestPackFormatVersionGolden(t *testing.T) {
	h := sha256.New()

	add := func(name string, data []byte) {
		fmt.Fprintf(h, "%s:%d:", name, len(data))
		h.Write(data)
	}

	// --- hunt: exercises check_invcat (opcode 18) and the renumbered
	// extracheck_var window (19-21), both moved by the rev-274 sync.
	{
		pf := buildHuntPF("g_hunt")
		cfgs := map[string][]ConfigLine{
			"g_hunt": {
				{Key: "type", Value: objtype.HuntModePlayer},
				{Key: "check_invcat", Value: huntCheckInvCat{inv: 1, category: 2, condition: ">", val: 3}},
			},
		}
		pd, err := packHuntConfigs(cfgs, pf, nil)
		if err != nil {
			t.Fatalf("hunt: %v", err)
		}
		add("hunt", pd.Dat.Data)
	}
	{
		pf := buildHuntPF("g_hunt_var")
		cfgs := map[string][]ConfigLine{
			"g_hunt_var": {
				{Key: "type", Value: objtype.HuntModePlayer},
				{Key: "extracheck_var", Value: huntCheckVarParsed{varp: 7, condition: ">", val: 10}},
			},
		}
		pd, err := packHuntConfigs(cfgs, pf, nil)
		if err != nil {
			t.Fatalf("hunt extracheck: %v", err)
		}
		add("hunt_extracheck", pd.Dat.Data)
	}

	// --- npc: exercises wanderrange/maxrange, which moved 200/201 -> 26/27.
	{
		npcPack := npcOneSlotPack("g_npc")
		cfgs := map[string][]ConfigLine{
			"g_npc": {
				{Key: "wanderrange", Value: 5},
				{Key: "maxrange", Value: 10},
				{Key: "category", Value: 3},
				{Key: "multivar", Value: "g_varp"}, // since rev-291
				{Key: "multinpc", Value: "1,g_npc"},
			},
		}
		server, client, err := packNpcConfigs(cfgs, npcPack, newTestPF("varbit", nil), newTestPF("varp", map[int]string{6: "g_varp"}), nil)
		if err != nil {
			t.Fatalf("npc: %v", err)
		}
		add("npc_server", server.Dat.Data)
		add("npc_client", client.Dat.Data)
	}

	// --- seq: exercises the reachforward / duplicatebehaviour renames.
	{
		cfgs := map[string][]ConfigLine{
			"g_seq": {
				{Key: "reachforward", Value: true},
				{Key: "duplicatebehaviour", Value: 2},
				{Key: "priority", Value: 4},
			},
		}
		server, client := packSeqConfigs(cfgs, seqOneSlotPack("g_seq"), nil)
		add("seq_server", server.Dat.Data)
		add("seq_client", client.Dat.Data)
	}

	// --- loc and obj: exercise what rev-289 added.
	{
		cfgs := map[string][]ConfigLine{
			"g_loc": {
				{Key: "multivar", Value: "g_varbit"},
				{Key: "multiloc", Value: "1,g_loc"},
			},
		}
		server, client, err := packLocConfigs(cfgs, locOneSlotPack("g_loc"), newTestPF("model", nil),
			newTestPF("varbit", map[int]string{5: "g_varbit"}), newTestPF("varp", nil), nil)
		if err != nil {
			t.Fatalf("loc: %v", err)
		}
		add("loc_server", server.Dat.Data)
		add("loc_client", client.Dat.Data)
	}
	{
		cfgs := map[string][]ConfigLine{"g_obj": {{Key: "team", Value: 1}}}
		server, client, err := packObjConfigs(cfgs, objOneSlotPack("g_obj"), nil)
		if err != nil {
			t.Fatalf("obj: %v", err)
		}
		add("obj_server", server.Dat.Data)
		add("obj_client", client.Dat.Data)
	}

	got := hex.EncodeToString(h.Sum(nil))
	if got != packFormatGolden {
		t.Errorf(`packed output changed (FormatVersion currently %d).

  got  %s
  want %s

If this change is intended, do BOTH of these:
  1. bump pack.FormatVersion in format_stamp.go (and add a history line)
  2. set packFormatGolden in this file to the "got" hash above

Updating only the golden leaves every existing data/pack tree carrying stale
artifacts, because their recorded format would still match.`,
			FormatVersion, got, packFormatGolden)
	}
}
