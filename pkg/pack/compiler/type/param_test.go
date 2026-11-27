package typ

import "testing"

// TestParamType_Representation: a param type always prints its inner type,
// `param<any>` included — ParamType.ts:15 of the bundled runescript 0.9.4 is
// `param<${inner.representation}>` with no bare form. RUN against it:
// `return(npc_param(coins));` is "Type mismatch: 'namedobj' was given but
// 'param<any>' was expected.".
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
