// pkg/pack/compiler/trigger/server_trigger_type_test.go
package trigger

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/pointer"
)

func TestServerTriggerTypeAll_Count(t *testing.T) {
	const want = 151
	if got := len(ServerTriggerTypeAll); got != want {
		t.Errorf("ServerTriggerTypeAll length = %d, want %d", got, want)
	}
}

func TestServerTriggerProc(t *testing.T) {
	if ServerTriggerProc.Identifier != "proc" {
		t.Errorf("ServerTriggerProc.Identifier = %q, want \"proc\"", ServerTriggerProc.Identifier)
	}
	if ServerTriggerProc.ID != 0 {
		t.Errorf("ServerTriggerProc.ID = %d, want 0", ServerTriggerProc.ID)
	}
}

func TestServerTriggerLabel(t *testing.T) {
	if ServerTriggerLabel.Identifier != "label" {
		t.Errorf("ServerTriggerLabel.Identifier = %q, want \"label\"", ServerTriggerLabel.Identifier)
	}
}

func TestServerTriggerTypeAll_AllRegisterable(t *testing.T) {
	for i, tr := range ServerTriggerTypeAll {
		if tr.Identifier == "" {
			t.Errorf("ServerTriggerTypeAll[%d].Identifier empty", i)
		}
	}
}

// Cross-referenced IDs (also pinned in runescript/server_pointer_checker.go).
func TestServerTriggerCrossRefIDs(t *testing.T) {
	cases := []struct {
		tr   *TriggerType
		want int
		name string
	}{
		{ServerTriggerIfButton, 147, "ServerTriggerIfButton"},
		{ServerTriggerInvButton1, 149, "ServerTriggerInvButton1"},
		{ServerTriggerInvButton2, 150, "ServerTriggerInvButton2"},
		{ServerTriggerInvButton3, 151, "ServerTriggerInvButton3"},
		{ServerTriggerInvButton4, 152, "ServerTriggerInvButton4"},
		{ServerTriggerInvButton5, 153, "ServerTriggerInvButton5"},
		{ServerTriggerInvButtonD, 154, "ServerTriggerInvButtonD"},
	}
	for _, c := range cases {
		if c.tr.ID != c.want {
			t.Errorf("%s.ID = %d, want %d", c.name, c.tr.ID, c.want)
		}
	}
}

// TestServerTriggers_ButtonTriggersListPActivePlayer: the if_button and
// inv_button triggers give their scripts p_active_player, on any interface.
// RUN: ServerTriggerType.ALL of the runescript 0.9.4 this pin bundles,
// printed under bun — if_button `active_player, p_active_player, last_com`,
// inv_button1..5 `active_player, p_active_player, last_item, last_slot`,
// inv_buttond `active_player, p_active_player, last_slot, last_targetslot`.
// The later compilers took p_active_player out of these lists and had the
// server's pointer checker give it back unless the interface is an overlay
// (RuneScriptTS fe0ae0a); goscape carried that rule behind a flag.
func TestServerTriggers_ButtonTriggersListPActivePlayer(t *testing.T) {
	want := map[*TriggerType][]*pointer.PointerType{
		ServerTriggerIfButton:   {pointer.ActivePlayer, pointer.PActivePlayer, pointer.LastCom},
		ServerTriggerInvButton1: {pointer.ActivePlayer, pointer.PActivePlayer, pointer.LastItem, pointer.LastSlot},
		ServerTriggerInvButton2: {pointer.ActivePlayer, pointer.PActivePlayer, pointer.LastItem, pointer.LastSlot},
		ServerTriggerInvButton3: {pointer.ActivePlayer, pointer.PActivePlayer, pointer.LastItem, pointer.LastSlot},
		ServerTriggerInvButton4: {pointer.ActivePlayer, pointer.PActivePlayer, pointer.LastItem, pointer.LastSlot},
		ServerTriggerInvButton5: {pointer.ActivePlayer, pointer.PActivePlayer, pointer.LastItem, pointer.LastSlot},
		ServerTriggerInvButtonD: {pointer.ActivePlayer, pointer.PActivePlayer, pointer.LastSlot, pointer.LastTargetSlot},
	}
	for tr, pointers := range want {
		if tr.Pointers.Len() != len(pointers) {
			t.Errorf("%s lists %d pointers, want %d", tr.Identifier, tr.Pointers.Len(), len(pointers))
		}
		for _, p := range pointers {
			if !tr.Pointers.Has(p) {
				t.Errorf("%s does not list %s", tr.Identifier, p.Representation)
			}
		}
	}
}

// TestServerTriggerTypeAll_Runescript094: the trigger table is the one of
// the runescript 0.9.4 this pin bundles — every trigger's id, name, subject
// mode, whether and which parameters and returns it has, and its pointers.
// testdata/triggers094.txt is RUN: ServerTriggerType.ALL printed under bun
// from the 0.9.4 sources.
//
// goscape's table was the later compilers': it had if_button1..5 and
// if_buttond (aliases of the inv_button triggers that 0.9.4 does not know:
// `[if_button1,…]` is "'if_button1' is not a valid trigger type.") and lacked
// ai_walktrigger (id 156, which 0.9.4 compiles).
func TestServerTriggerTypeAll_Runescript094(t *testing.T) {
	b, err := os.ReadFile("testdata/triggers094.txt")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for line := range strings.Lines(string(b)) {
		if !strings.HasPrefix(line, "#") {
			want = append(want, strings.TrimSuffix(line, "\n"))
		}
	}
	rep := func(allowed bool, ty interface{ Representation() string }, isNil bool) string {
		if isNil {
			return fmt.Sprintf("%v/null", allowed)
		}
		return fmt.Sprintf("%v/%s", allowed, ty.Representation())
	}
	var got []string
	for _, tr := range ServerTriggerTypeAll {
		mode := "name"
		if tr.SubjectMode == ModeNone {
			mode = "none"
		} else if m, ok := IsTypeMode(tr.SubjectMode); ok {
			mode = fmt.Sprintf("type(%s,%v,%v)", m.Type.Representation(), m.Category, m.Global)
		}
		ptrs := "null"
		if tr.Pointers != nil {
			var names []string
			for _, p := range tr.Pointers.All() {
				names = append(names, p.Representation)
			}
			slices.Sort(names)
			ptrs = strings.Join(names, ",")
		}
		got = append(got, fmt.Sprintf("%d %s %s params=%s returns=%s ptrs=%s", tr.ID, tr.Identifier, mode,
			rep(tr.AllowParameters, tr.Parameters, tr.Parameters == nil), rep(tr.AllowReturns, tr.Returns, tr.Returns == nil), ptrs))
	}
	for i := range max(len(got), len(want)) {
		switch {
		case i >= len(got):
			t.Errorf("missing: %s", want[i])
		case i >= len(want):
			t.Errorf("not a trigger of 0.9.4: %s", got[i])
		case got[i] != want[i]:
			t.Errorf("trigger %d:\n  goscape: %s\n  0.9.4:   %s", i, got[i], want[i])
		}
	}
}
