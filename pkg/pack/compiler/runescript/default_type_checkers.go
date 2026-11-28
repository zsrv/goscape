// pkg/pack/compiler/runescript/default_type_checkers.go
package runescript

import (
	"reflect"

	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// registerDefaultTypeCheckers installs the 8 default checkers on tm.
// Mirrors TS ScriptCompiler.setupDefaultTypeCheckers L121-204.
//
// Order matters: TypeManager.Check returns true at the first checker that
// accepts. More-specific shapes come BEFORE the representation-string
// fallback so the fallback only fires when no structural rule matches.
//
// The TS "allow Nothing on the right" checker is commented out in source
// (TS L130-131) — comment preserved here, code omitted.
func registerDefaultTypeCheckers(tm *typ.TypeManager) {
	// 1) Anything → MetaAny (TOP).
	tm.AddTypeChecker(func(left, _ typ.Type) bool {
		return left == typ.MetaAny
	})

	// 2) There is no "nothing is assignable to anything" checker. The
	// RuneScriptTS source has it commented out (ScriptCompiler.ts:134) and so
	// has the published @lostcityrs/runescript 0.9.6 this pin bundles:
	// setupDefaultTypeCheckers there registers Any, Error, identity, Script,
	// Hook, wrapped, tuple and representation — READ in its dist/runescript.js
	// — and a `nothing` where a value is expected is a type mismatch (RUN:
	// `$i, $j = @l, 1;` in a label is "'nothing,int' was given but 'int,int'
	// was expected."). The 0.9.4 of the older pins did ship the checker, and
	// goscape carried it here; with it this pin's compiler accepted what the
	// reference rejects.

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
	// matched, and resolveSymbol's break-on-first-match (type_checking_expr
	// L989) picked whichever symbol FindAll happened to return first. The
	// earlier comment claimed the representation-string fallback (checker
	// #9) would catch trigger mismatches, but that fallback is never
	// reached when #5 short-circuits true.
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

	// 9) Representation-string fallback (last-resort).
	tm.AddTypeChecker(func(left, right typ.Type) bool {
		return left.Representation() == right.Representation()
	})
}
