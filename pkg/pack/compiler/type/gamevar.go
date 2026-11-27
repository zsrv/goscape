// pkg/pack/compiler/type/gamevar.go
package typ

// GameVarType-family: four shapes that wrap an inner Type. Mirrors
// TS wrapped/GameVarType.ts.
//
// All four share field shape (inner, rep, options) — defined once via gameVarBase.
type gameVarBase struct {
	inner   Type
	rep     string
	options TypeOptions
}

// newGameVarOptions: the default options, everything allowed. The jar this
// pin runs gives its VarPlayerType / VarBitType / VarNpcType / VarSharedType
// no options of their own, so `varp` (a registered type name) is accepted as
// a parameter, a declaration, a switch type and an array's element — RUN:
// `[proc,t](varp $v) return;` compiles (testdata/vectors245.2 t-varp-param) and
// what uses such a local dies in the writer instead (t-varp-def, -paramuse).
// The later TypeScript compilers forbid all four; goscape had their options.
func newGameVarOptions() TypeOptions {
	return NewTypeOptions()
}

type VarPlayerType struct{ gameVarBase }
type VarBitType struct{ gameVarBase }
type VarNpcType struct{ gameVarBase }
type VarSharedType struct{ gameVarBase }

func NewVarPlayerType(inner Type) *VarPlayerType {
	return &VarPlayerType{gameVarBase{inner, "varp<" + inner.Representation() + ">", newGameVarOptions()}}
}

func NewVarBitType(inner Type) *VarBitType {
	return &VarBitType{gameVarBase{inner, "varbit<" + inner.Representation() + ">", newGameVarOptions()}}
}

func NewVarNpcType(inner Type) *VarNpcType {
	return &VarNpcType{gameVarBase{inner, "varn<" + inner.Representation() + ">", newGameVarOptions()}}
}

func NewVarSharedType(inner Type) *VarSharedType {
	return &VarSharedType{gameVarBase{inner, "vars<" + inner.Representation() + ">", newGameVarOptions()}}
}

// Type-interface methods on gameVarBase. Concrete-type method-sets pick these up
// via Go struct embedding. All four sub-types share these implementations.
func (g gameVarBase) Representation() string { return g.rep }
func (g gameVarBase) Code() (string, bool)   { return "", false }

// BaseType: none. In the jar this pin runs the game-variable types leave
// baseType and defaultValue null — a %var is typed by its inner type and the
// wrapper itself is never on the stack. So a local of such a type has no slot
// (RUN: `[proc,t](varp $v) return;` compiles with no locals at all,
// testdata/vectors245.2 t-varp-param), comparing two of them is the code
// generator's "Internal compiler error: Type has no defined base type"
// (m-varp-eq) and returning one is a throw (t-varp-ret). The later TypeScript
// compilers give them the int base type and -1; goscape had that.
func (g gameVarBase) BaseType() (BaseVarType, bool) { return 0, false }
func (g gameVarBase) DefaultValue() any             { return nil }
func (g gameVarBase) Options() TypeOptions          { return g.options }
func (g gameVarBase) Inner() Type                   { return g.inner }
func (g gameVarBase) AsTypeRef()                    {}
