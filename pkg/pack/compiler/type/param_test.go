package typ

import "testing"

// TestParamType_Representation: a param type always prints its inner type,
// `param<any>` included. RUN, the jar this pin runs (testdata/vectors245.2
// e-z-npcparam-00, e-z-ocparam-param-00): `return(npc_param(0));` is "Type
// mismatch: 'int' was given but 'param<any>' was expected." and
// `oc_param(coins, 0)` "... 'namedobj,int' was given but 'obj,param<any>' was
// expected."; goscape printed the bare `param` of the later compilers.
func TestParamType_Representation(t *testing.T) {
	for _, tc := range []struct {
		inner Type
		want  string
	}{
		{MetaAny, "param<any>"},
		{PrimitiveInt, "param<int>"},
		{PrimitiveString, "param<string>"},
		{ScriptVarNamedObj, "param<namedobj>"},
	} {
		if got := NewParamType(tc.inner).Representation(); got != tc.want {
			t.Errorf("NewParamType(%s): got %q, want %q", tc.inner.Representation(), got, tc.want)
		}
	}
}
