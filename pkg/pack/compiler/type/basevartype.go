// pkg/pack/compiler/type/basevartype.go
package typ

// BaseVarType enumerates the three low-level storage classes for any Type.
// Mirrors TS src/compiler/type/BaseVarType.ts.
type BaseVarType int

const (
	BaseVarInteger BaseVarType = 0
	BaseVarLong    BaseVarType = 1
	BaseVarString  BaseVarType = 2
)

// JSBaseType is how a base type prints in the reference's messages: the
// number of the TypeScript enum member (BaseVarType.ts at runescript 0.9.4:
// INTEGER 0, STRING 1, LONG 2), or "null" for a type that has none.
func JSBaseType(base BaseVarType, ok bool) string {
	if !ok {
		return "null"
	}
	switch base {
	case BaseVarInteger:
		return "0"
	case BaseVarString:
		return "1"
	case BaseVarLong:
		return "2"
	}
	return "undefined"
}
