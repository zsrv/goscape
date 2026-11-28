package typ

import "strings"

// KotlinString renders t the way the compiler this pin runs — the Kotlin
// RuneScriptCompiler.jar — prints a type when it puts one into an exception
// or an "Internal compiler error" diagnostic with `$type` / `%s`: the type's
// toString(), not its representation. goscape uses it to give those failures
// the jar's text.
//
//   - a primitive or config type is an enum constant and prints its name: INT,
//     LONG, STRING, NAMEDOBJ, LOC_SHAPE (READ: the constants of PrimitiveType
//     and ScriptVarType in the jar, via javap);
//   - VarPlayerType / VarBitType / VarNpcType / VarSharedType are data classes:
//     `VarPlayerType(inner=INT)`;
//   - an array is Guava's toStringHelper: `ArrayType{inner=...}`;
//   - MetaType.Any is a plain object and prints its class and identity hash,
//     `me.filby.neptune.runescript.compiler.type.MetaType$Any@57bd2029`. The
//     hash differs from run to run; it is written `@*` here, as the fixture's
//     vectors write it.
//
// RUN (testdata/vectors245.2): LONG (x-long-ret-var), VarPlayerType(inner=INT),
// VarNpcType(inner=INT), VarSharedType(inner=STRING) (m-varp-eq, m-varn-eq,
// m-vars-eq), VarPlayerType / VarBitType over MetaType$Any and the array of
// them (t-varp-*, t-varbit-*). Any other type falls back to its
// representation in upper case, which is the enum name for all but the four
// listed in kotlinEnumNames.
func KotlinString(t Type) string {
	switch v := t.(type) {
	case nil:
		return "null"
	case *VarPlayerType:
		return "VarPlayerType(inner=" + KotlinString(v.Inner()) + ")"
	case *VarBitType:
		return "VarBitType(inner=" + KotlinString(v.Inner()) + ")"
	case *VarNpcType:
		return "VarNpcType(inner=" + KotlinString(v.Inner()) + ")"
	case *VarSharedType:
		return "VarSharedType(inner=" + KotlinString(v.Inner()) + ")"
	case *ArrayType:
		return "ArrayType{inner=" + KotlinString(v.Inner()) + "}"
	case *TupleType:
		// Guava's toStringHelper again: TupleType{children=[INT, STAT]}
		parts := make([]string, len(v.Children))
		for i, c := range v.Children {
			parts[i] = KotlinString(c)
		}
		return "TupleType{children=[" + strings.Join(parts, ", ") + "]}"
	case *metaScript:
		return "me.filby.neptune.runescript.compiler.type.MetaType$Script@*"
	case *dbColumnType:
		return "me.filby.neptune.serverscript.compiler.type.DbColumnType@*"
	}
	// the meta types are plain objects: class and identity hash (RUN: the
	// "Unable to find id for ServerScriptSymbol(…)" texts of testdata
	// vectors r-noid-*; tools/compilerdiff/jar/tables.txt has every
	// registered type's toString)
	switch t {
	case MetaAny:
		return "me.filby.neptune.runescript.compiler.type.MetaType$Any@*"
	case MetaUnit:
		return "me.filby.neptune.runescript.compiler.type.MetaType$Unit@*"
	case MetaNothing:
		return "me.filby.neptune.runescript.compiler.type.MetaType$Nothing@*"
	case MetaError:
		return "me.filby.neptune.runescript.compiler.type.MetaType$Error@*"
	}
	rep := t.Representation()
	if name, ok := kotlinEnumNames[rep]; ok {
		return name
	}
	return strings.ToUpper(rep)
}

// kotlinEnumNames: the ScriptVarType constants whose name is not their
// representation in upper case.
var kotlinEnumNames = map[string]string{
	"locshape":  "LOC_SHAPE",
	"wma":       "MAPAREA",
	"verifyobj": "VERIFY_OBJECT",
}

// CodeGetterThrow is the exception line the jar dies with when it reads the
// character code of t, or "" when reading it is harmless (a code, or none).
// In the jar a MetaType's and an ArrayType's `code` getters throw instead of
// returning null; goscape's Code() answers "none" for both, which let such a
// type through wherever a code is written. RUN (testdata/vectors245.2):
// `[debugproc,d](queue $v)` and `softtimer(st, 1, $v, $v)` with an
// ai_walktrigger $v end in "MetaType has no character representation."
// (e-d-queue-debugproc, e-u-ai_walktrigger-softtimer), `[debugproc,t](intarray
// $a)` in the ArrayType one (z-dbg-4).
func CodeGetterThrow(t Type) string {
	switch t.(type) {
	case *ArrayType:
		return "java.lang.IllegalStateException: ArrayType has no character representation."
	case *metaPrimitive, *metaWrapping, *metaScript, *metaHook:
		return "java.lang.IllegalStateException: MetaType has no character representation."
	}
	return ""
}
