package typ

import "unicode/utf8"

// The two throws of the reference's `code` getters (@lostcityrs/runescript
// 0.9.4: MetaType.ts:23, ArrayType.ts:31 at RuneScriptTS 497c0a3). A meta
// type (any, nothing, error, unit, type<…>, a script type such as queue or
// proc, hook<…>) and an array type have no `code` property but a getter
// that throws, so reading the code of one ends the compile wherever it is
// read: writing a debugproc's parameter types, the type string of a queue's
// or a timer's arguments, an enum's type argument.
const (
	MetaTypeCodeError  = "MetaType has no character representation."
	ArrayTypeCodeError = "ArrayType has no character representation."
)

// JSCode reads t's code the way the reference's `type.code` does: the
// one-character string, ok=false where the property is undefined (the
// game-variable types, param<…>, dbcolumn<…>, a tuple), and a panic with the
// reference's message for a meta type or an array type — the stand-in for
// its thrown Error, which ServerScriptCompiler.Run returns as an
// *InternalError.
func JSCode(t Type) (code string, ok bool) {
	switch t.(type) {
	case *metaPrimitive, *metaWrapping, *metaScript, *metaHook:
		panic(MetaTypeCodeError)
	case *ArrayType:
		panic(ArrayTypeCodeError)
	}
	code, ok = t.Code()
	return code, ok && code != ""
}

// JSCharCode is `type.code.charCodeAt(0)`: the UTF-16 unit of the code
// character, which for the codes outside ASCII (long 'Ï' 207, dbrow 'Ð' 208,
// dbtable 'Ø' 216, mesanim 'Á' 193, …) is the character's number, not the
// first byte of its UTF-8 form. ok and the panics are JSCode's.
func JSCharCode(t Type) (unit int, ok bool) {
	code, ok := JSCode(t)
	if !ok {
		return 0, false
	}
	r, _ := utf8.DecodeRuneInString(code)
	if r > 0xffff {
		r = (r-0x10000)>>10 + 0xd800 // the high surrogate; no code is that far out
	}
	return int(r), true
}
