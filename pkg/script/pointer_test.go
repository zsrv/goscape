package script

import (
	"errors"
	"testing"
)

// The wording is Engine-TS's, RUN (tools/serverdiff `probe-protect`,
// [debugproc,zznpcdelay], seed 12345 tick 51): "script error: p_delay
// Required pointer: ProtectedActivePlayer, current: ActivePlayer, ActiveNpc".
func TestRequiredPointerErrorHasTheReferenceWording(t *testing.T) {
	s := &ScriptState{
		Script:   &ScriptFile{Opcodes: []Opcode{OpPDelay}, IntOperands: []int32{0}},
		Self:     &mockPlayer{},
		Pointers: PtrActivePlayer | PtrActiveNpc,
	}
	err := requireProtectedActivePlayer(s, "P_DELAY")
	var ref *RefError
	if !errors.As(err, &ref) || !errors.Is(err, ErrScriptNotProtected) {
		t.Fatalf("err = %v, want a RefError wrapping ErrScriptNotProtected", err)
	}
	if err.Error() != "P_DELAY: script not protected" {
		t.Errorf("goscape's own wording changed: %q", err.Error())
	}
	if want := "Required pointer: ProtectedActivePlayer, current: ActivePlayer, ActiveNpc"; ref.Ref != want {
		t.Errorf("Ref = %q, want %q", ref.Ref, want)
	}
	// the secondary — READ, not run: ScriptState.pointerPrint lists the set
	// pointers in ordinal order (ScriptState.ts:201-209)
	s.Script.IntOperands[0] = 1
	s.Self2 = &mockPlayer{}
	s.Pointers = PtrActivePlayer | PtrActivePlayer2 | PtrProtectedActivePlayer | PtrActiveLoc2 | PtrActiveObj
	err = requireProtectedActivePlayer(s, "P_DELAY")
	if !errors.As(err, &ref) {
		t.Fatalf("err = %v", err)
	}
	if want := "Required pointer: ProtectedActivePlayer2, current: ActivePlayer, ActivePlayer2, ProtectedActivePlayer, ActiveLoc2, ActiveObj"; ref.Ref != want {
		t.Errorf("Ref = %q, want %q", ref.Ref, want)
	}
}
