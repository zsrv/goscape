// pkg/pack/compiler/semantics/strict_feature.go
package semantics

// StrictFeatureLevel toggles feature-disabling at compile time.
// Mirrors TS src/compiler/StrictFeatureLevel.ts at HEAD
// b8c338801fbb72d294ff9576a58925a8d3f6de47.
//
// NAI-205-D-STRICT-INVERTED-POLARITY: TS uses `{ procs?: boolean }`
// where missing-key = enabled (idiomatic in TS); goscape flips polarity
// to `DisableX bool` so the zero value (== TS empty record) corresponds
// to "nothing disabled". If you add fields, name them `DisableX`,
// NEVER `EnableX` — flipping back regresses test fixtures silently.
//
// Every field is a feature control of the later compilers (RuneScriptTS
// 0785696 and after); the runescript 0.9.4 this pin bundles has none, and
// behaves as the zero value does. What 0.9.4 lacks altogether — the hint
// conversions of literals, the checking of label references passed as
// arguments, the overlay rule of the button triggers — is not in this
// compiler either, and is no field here.
//
// TopLevelDefOnly is the lone non-Disable field: TS default is `false`
// (top-level def NOT enforced), matching Go's bool zero value. Naming
// it `DisableTopLevelDefOnly` would invert the meaning.
type StrictFeatureLevel struct {
	DisableProcs            bool // TS procs (default true; disabled → no proc decl/call + no locals)
	DisableEnums            bool // TS enums
	DisableStructs          bool // TS structs
	DisableDBTables         bool // TS dbtables
	DisableBooleans         bool // TS booleans
	DisableMacros           bool // TS macros (default true; disabled → no macro parse/expand)
	DisableLogicalAnd       bool // TS logicalAnd (default true; disabled → '&' rejected in conditions)
	DisableCalc             bool // TS calc (default true; disabled → calc(...) lowering rejected)
	DisableRelationalEquals bool // TS relationalEquals (default true; disabled → '<=' '>=' rejected)
	DisableQueueTyped       bool // TS queueTyped (default true; disabled → typed queue variants rejected)
	DisablePointerInversion bool // TS pointerInversion (default true; disabled → conditional pointer-setter inversion rejected)
	TopLevelDefOnly         bool // TS topLevelDefOnly (default false; enabling rejects non-top-level def_T)
}
