// pkg/pack/compiler/runescript/default_type_checkers.go
package runescript

import (
	"reflect"

	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// registerDefaultTypeCheckers installs the default checkers on tm: the
// jar's, ScriptCompiler.setupDefaultTypeCheckers (RuneScriptKt,
// ScriptCompiler.kt:95-127), in its order. TypeManager.Check returns true at
// the first checker that accepts.
//
// The later TypeScript compiler has one more, after all of these: two types
// with one representation are one type. The jar has not, and it shows in the
// script types: a script is written by its trigger alone, so a `proc` with a
// parameter and the type `proc` — a proc without parameters or returns — look
// the same and are not. RUN (testdata/vectors245.2 r-sctype-*): `def_proc $v =
// s;`, `$v = s;`, `~u(s);`, `return(s);`, `gosub(s);` with `[proc,s](int $a)`
// are "Type mismatch: 'proc' was given but 'proc' was expected.", `$v = s` in
// a condition "Operator '=' cannot be applied to 'proc', 'proc'."; goscape
// took them.
func registerDefaultTypeCheckers(tm *typ.TypeManager) {
	// 1) Anything → MetaAny (TOP).
	tm.AddTypeChecker(func(left, _ typ.Type) bool {
		return left == typ.MetaAny
	})

	// 2) MetaNothing → anything (BOTTOM): a jump (`@head_wizard_nothing`)
	// has no value and goes wherever one is expected, as the content's
	// dialogue commands do.
	tm.AddTypeChecker(func(_, right typ.Type) bool {
		return right == typ.MetaNothing
	})

	// 3) Anything ↔ MetaError (propagation).
	tm.AddTypeChecker(func(left, right typ.Type) bool {
		return left == typ.MetaError || right == typ.MetaError
	})

	// 4) Reflexive pointer-equality.
	tm.AddTypeChecker(func(left, right typ.Type) bool {
		return left == right
	})

	// 5) MetaScript: matching trigger identifier + recursive on params +
	// returns. Mirrors TS ScriptCompiler.ts:144
	//
	//   left.trigger === right.trigger && check(left.parameterType, right.parameterType) && check(left.returnType, right.returnType)
	//
	// The trigger identifier is load-bearing: when a script name appears
	// across kinds (e.g. `[debugproc,foo]` AND `[queue,foo]`), the wrong
	// resolution shifts script-id operands in callers like `queue(foo,..)`.
	// Without this guard checker #5 returned true whenever params + returns
	// matched, and resolveSymbol's break-on-first-match picked whichever
	// symbol FindAll happened to return first.
	tm.AddTypeChecker(func(left, right typ.Type) bool {
		lp, lr, lOK := typ.IsMetaScript(left)
		rp, rr, rOK := typ.IsMetaScript(right)
		if !lOK || !rOK {
			return false
		}
		lIdent, _ := typ.MetaScriptTriggerIdent(left)
		rIdent, _ := typ.MetaScriptTriggerIdent(right)
		if lIdent != rIdent {
			return false
		}
		return tm.Check(lp, rp) && tm.Check(lr, rr)
	})

	// 6) MetaHook: recursive on transmit-list type.
	tm.AddTypeChecker(func(left, right typ.Type) bool {
		lh, lOK := typ.IsMetaHook(left)
		rh, rOK := typ.IsMetaHook(right)
		if !lOK || !rOK {
			return false
		}
		return tm.Check(lh, rh)
	})

	// 7) WrappedType: same concrete Go type + recursive on Inner.
	tm.AddTypeChecker(func(left, right typ.Type) bool {
		lw, lOK := left.(typ.WrappedType)
		rw, rOK := right.(typ.WrappedType)
		if !lOK || !rOK {
			return false
		}
		if reflect.TypeOf(left) != reflect.TypeOf(right) {
			return false
		}
		return tm.Check(lw.Inner(), rw.Inner())
	})

	// 8) TupleType: equal child counts + recursive on every child.
	tm.AddTypeChecker(func(left, right typ.Type) bool {
		lt, lOK := left.(*typ.TupleType)
		rt, rOK := right.(*typ.TupleType)
		if !lOK || !rOK {
			return false
		}
		if len(lt.Children) != len(rt.Children) {
			return false
		}
		for i := range lt.Children {
			if !tm.Check(lt.Children[i], rt.Children[i]) {
				return false
			}
		}
		return true
	})
}
