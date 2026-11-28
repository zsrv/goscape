// pkg/pack/compiler/trigger/server_trigger_type_test.go
package trigger

import "testing"

// TestServerTriggerTypeAll_Count: the jar's ServerTriggerType has 151
// constants (RUN: tools/compilerdiff/java/DumpCompiler over the jar,
// jar/tables.txt: 152 triggers with the `command` trigger). The table had
// 156: the later compiler's six if_button1 … if_buttond, and no
// ai_walktrigger.
func TestServerTriggerTypeAll_Count(t *testing.T) {
	if got := len(ServerTriggerTypeAll); got != 151 {
		t.Fatalf("ServerTriggerTypeAll length = %d, want 151", got)
	}
	names := map[string]bool{}
	for _, tr := range ServerTriggerTypeAll {
		names[tr.Identifier] = true
	}
	if !names["ai_walktrigger"] || names["if_button1"] || names["if_buttond"] {
		t.Errorf("ai_walktrigger registered: %v; if_button1: %v; if_buttond: %v — want true, false, false",
			names["ai_walktrigger"], names["if_button1"], names["if_buttond"])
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
