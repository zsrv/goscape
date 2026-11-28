package typ

import "testing"

// TestJSCharCode: a type's character code is the character's UTF-16 unit, as
// `code.charCodeAt(0)` gives it in the bundled runescript 0.9.6, not the
// first byte of the code's UTF-8 form. The numbers are from a RUN of that
// compiler: the DEFINE_ARRAY operand of `def_<type> $v(5);` (0:5 | 44:208
// for dbrow) and the type pushed for `enum(<type>, string, ...)`.
func TestJSCharCode(t *testing.T) {
	for _, tc := range []struct {
		t    Type
		want int
	}{
		{PrimitiveInt, 105}, {PrimitiveString, 115}, {PrimitiveBoolean, 49}, {PrimitiveMapzone, 48},
		{PrimitiveLong, 207}, {ScriptVarDbRow, 208}, {ScriptVarDbTable, 216}, {ScriptVarMesAnim, 193},
		{ScriptVarNamedObj, 79}, {ScriptVarStat, 83},
	} {
		got, ok := JSCharCode(tc.t)
		if !ok || got != tc.want {
			t.Errorf("JSCharCode(%s) = %d, %v; want %d", tc.t.Representation(), got, ok, tc.want)
		}
	}
	// `code` is undefined on these
	for _, typ := range []Type{NewVarPlayerType(MetaAny), NewParamType(PrimitiveInt), NewDbColumnType(MetaAny)} {
		if _, ok := JSCharCode(typ); ok {
			t.Errorf("JSCharCode(%s) has a code, want none", typ.Representation())
		}
	}
}

// TestJSCode_GetterThrows: the code getter of a meta type and of an array
// type throws in the reference (MetaType and ArrayType, `get code()`); JSCode
// panics with the same text. RUN: `[debugproc,d](queue $v)` ends in "MetaType
// has no character representation.", `[debugproc,d](intarray $v)` in
// "ArrayType has no character representation.".
func TestJSCode_GetterThrows(t *testing.T) {
	arr, err := NewArrayType(PrimitiveInt)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		t    Type
		want string
	}{
		{MetaAny, MetaTypeCodeError},
		{MetaUnit, MetaTypeCodeError},
		{NewMetaScript("queue", MetaAny, MetaNothing), MetaTypeCodeError},
		{NewMetaWrapping(PrimitiveInt), MetaTypeCodeError},
		{NewMetaHook(MetaUnit), MetaTypeCodeError},
		{arr, ArrayTypeCodeError},
	} {
		func() {
			defer func() {
				if r := recover(); r != tc.want {
					t.Errorf("JSCode(%s): recovered %v, want the panic %q", tc.t.Representation(), r, tc.want)
				}
			}()
			JSCode(tc.t)
		}()
	}
}
