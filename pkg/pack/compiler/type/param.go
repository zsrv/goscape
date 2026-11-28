// pkg/pack/compiler/type/param.go
package typ

// paramType wraps an inner Type to represent the RuneScript param type.
// As the ParamType of the compiler this pin runs (RuneScriptCompiler.jar)
// prints it: always with the inner type — "param<any>" for the any-param a
// param command expects, never the bare "param" the later TypeScript
// compilers print (there `param` is a type name of its own; here it is
// none). RUN: `return(npc_param(0));` is "Type mismatch: 'int' was given but
// 'param<any>' was expected." (testdata/vectors245.2 e-z-npcparam-00).
// BaseType() is always BaseVarInteger and DefaultValue() always -1.
//
// Distinct from objtype.ParamType (the config-loader struct). This type
// lives in the compiler type system and is used by ParamCommandHandler
// to carry per-param return-type information through type-checking.
type paramType struct {
	inner   Type
	rep     string
	options TypeOptions
}

// NewParamType constructs a paramType wrapping inner; its representation is
// "param<inner>".
//
// inner must not be nil.
func NewParamType(inner Type) Type {
	if inner == nil {
		panic("NewParamType: inner must not be nil")
	}
	rep := "param<" + inner.Representation() + ">"
	return &paramType{
		inner: inner,
		rep:   rep,
		options: NewTypeOptions(func(o *TypeOptions) {
			o.AllowSwitch = false
			o.AllowArray = false
			o.AllowDeclaration = false
			o.AllowParameter = true
		}),
	}
}

// IsParamType returns (inner, true) if t is a paramType produced by
// NewParamType; otherwise (nil, false). Mirrors the IsDbColumnType /
// IsMetaHook discriminator pattern used by dynamic command handlers.
func IsParamType(t Type) (inner Type, ok bool) {
	pt, ok := t.(*paramType)
	if !ok {
		return nil, false
	}
	return pt.inner, true
}

func (p *paramType) Representation() string        { return p.rep }
func (p *paramType) Code() (string, bool)          { return "", false }
func (p *paramType) BaseType() (BaseVarType, bool) { return BaseVarInteger, true }
func (p *paramType) DefaultValue() any             { return -1 }
func (p *paramType) Options() TypeOptions          { return p.options }
func (p *paramType) Inner() Type                   { return p.inner }
func (p *paramType) AsTypeRef()                    {}
