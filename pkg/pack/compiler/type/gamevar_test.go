// pkg/pack/compiler/type/gamevar_test.go
package typ

import "testing"

func TestGameVarType_Representations(t *testing.T) {
	cases := []struct {
		ctor func(Type) Type
		want string
	}{
		{func(t Type) Type { return NewVarPlayerType(t) }, "varp<int>"},
		{func(t Type) Type { return NewVarBitType(t) }, "varbit<int>"},
		{func(t Type) Type { return NewVarNpcType(t) }, "varn<int>"},
		{func(t Type) Type { return NewVarSharedType(t) }, "vars<int>"},
	}
	for _, c := range cases {
		got := c.ctor(PrimitiveInt).Representation()
		if got != c.want {
			t.Fatalf("rep = %q, want %q", got, c.want)
		}
	}
}

// TestGameVarType_AsInThePinnedJar: default options (everything allowed) and
// no base type or default value. RUN, the jar (testdata/vectors245.2 t-varp-*):
// `[proc,t](varp $v) return;` compiles and counts no local; `switch_varp ($v)`
// is refused only for the int it switches on; `if ($a = $b)` on two of them is
// "Internal compiler error: Type has no defined base type: ...". goscape had
// the later TypeScript compilers' all-false options and int base type
// (TestGameVarType_OptionsAllFalse).
func TestGameVarType_AsInThePinnedJar(t *testing.T) {
	for _, v := range []Type{NewVarPlayerType(PrimitiveInt), NewVarBitType(PrimitiveInt), NewVarNpcType(PrimitiveInt), NewVarSharedType(PrimitiveString)} {
		if o := v.Options(); !o.AllowSwitch || !o.AllowArray || !o.AllowDeclaration || !o.AllowParameter {
			t.Errorf("%s options = %+v; want all true", v.Representation(), o)
		}
		if _, ok := v.BaseType(); ok {
			t.Errorf("%s has a base type; want none", v.Representation())
		}
		if v.DefaultValue() != nil {
			t.Errorf("%s has default value %v; want none", v.Representation(), v.DefaultValue())
		}
	}
}

func TestGameVarType_SatisfiesAstTypeRef(t *testing.T) {
	var _ astTypeRef = NewVarPlayerType(PrimitiveInt)
	var _ astTypeRef = NewVarBitType(PrimitiveInt)
	var _ astTypeRef = NewVarNpcType(PrimitiveInt)
	var _ astTypeRef = NewVarSharedType(PrimitiveInt)
}
