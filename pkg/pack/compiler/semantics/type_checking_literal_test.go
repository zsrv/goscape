package semantics

import (
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

func TestVisitIntegerLiteral_NoHintDefaultsToInt(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	il := &ast.IntegerLiteral{Value: 5}
	tc.Visit(il)
	gotType, _ := il.Type.(typ.Type)
	if gotType != typ.PrimitiveInt {
		t.Errorf("il.Type = %v, want PrimitiveInt", il.Type)
	}
}

// TestVisitIntegerLiteral_IsAnIntWhateverIsExpected: the pinned compiler jar
// types an integer literal as int under every hint (RUN; see
// visitIntegerLiteral) — it is not turned into a boolean, a string or a
// symbol lookup as the TypeScript compiler of the later pins does.
func TestVisitIntegerLiteral_IsAnIntWhateverIsExpected(t *testing.T) {
	for _, hint := range []typ.Type{typ.PrimitiveBoolean, typ.PrimitiveString, typ.PrimitiveCoord} {
		tc := newBasicCheckingFixture(t)
		il := &ast.IntegerLiteral{Value: 1}
		il.TypeHint = hint
		tc.Visit(il)
		if gotType, _ := il.Type.(typ.Type); gotType != typ.PrimitiveInt {
			t.Errorf("hint %s: il.Type = %v, want int", hint.Representation(), il.Type)
		}
	}
}

// TestVisitBooleanLiteral_IsABooleanWhereAStringIsExpected: likewise `true`
// under a string hint stays a boolean.
func TestVisitBooleanLiteral_IsABooleanWhereAStringIsExpected(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	bl := &ast.BooleanLiteral{Value: true}
	bl.TypeHint = typ.PrimitiveString
	tc.Visit(bl)
	if gotType, _ := bl.Type.(typ.Type); gotType != typ.PrimitiveBoolean {
		t.Errorf("bl.Type = %v, want boolean", bl.Type)
	}
}

// TestVisitIdentifier_IsItsSymbolWhereAStringIsExpected: an identifier under
// a string hint is resolved like any other — it is the symbol it names, of
// that symbol's type, or unresolved. RUN, the jar this pin runs
// (testdata/vectors245.2 p-sym-obj-as-string, k-c01): `return(bronze_axe);`
// from a string proc is "Type mismatch: 'namedobj' was given but 'string' was
// expected." and `mes(foo);` "'foo' could not be resolved to a symbol.". The
// later TypeScript compilers make both the strings "bronze_axe" / "foo";
// goscape did too.
func TestVisitIdentifier_IsItsSymbolWhereAStringIsExpected(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	coins := &symbol.BasicSymbol{Name: "coins", Type: typ.ScriptVarNamedObj}
	tc.rootTable.Insert(symbol.SymbolTypeBasic(typ.ScriptVarNamedObj), coins)

	id := &ast.Identifier{Text: "coins"}
	id.TypeHint = typ.PrimitiveString
	tc.Visit(id)
	if gotType, _ := id.Type.(typ.Type); gotType != typ.ScriptVarNamedObj {
		t.Errorf("coins under a string hint: type = %v, want namedobj", id.Type)
	}
	if id.Reference != symbol.Symbol(coins) {
		t.Errorf("coins under a string hint: reference = %v, want the obj symbol", id.Reference)
	}

	unknown := &ast.Identifier{Text: "foo"}
	unknown.TypeHint = typ.PrimitiveString
	tc.Visit(unknown)
	if gotType, _ := unknown.Type.(typ.Type); gotType != typ.MetaError {
		t.Errorf("foo under a string hint: type = %v, want the error type", unknown.Type)
	}
	if n := len(tc.diagnostics.List()); n != 1 {
		t.Errorf("foo under a string hint: %d diagnostics, want the unresolved-symbol one", n)
	}
}

func TestVisitCoordLiteral(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	cl := &ast.CoordLiteral{Value: 12345}
	tc.Visit(cl)
	gotType, _ := cl.Type.(typ.Type)
	if gotType != typ.PrimitiveCoord {
		t.Errorf("cl.Type = %v, want PrimitiveCoord", cl.Type)
	}
}

func TestVisitBooleanLiteral_FeatureDisabled(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	tc.features.DisableBooleans = true
	bl := &ast.BooleanLiteral{Value: true}
	tc.Visit(bl)
	found := false
	for _, d := range tc.diagnostics.List() {
		if strings.Contains(d.Message, "Boolean") || strings.Contains(d.Message, "disabled") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected MessageFeatureDisabledBoolean; got %v", tc.diagnostics.List())
	}
	gotType, _ := bl.Type.(typ.Type)
	if gotType != typ.MetaError {
		t.Errorf("bl.Type = %v, want MetaError", bl.Type)
	}
}

func TestVisitBooleanLiteral_Enabled(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	bl := &ast.BooleanLiteral{Value: true}
	tc.Visit(bl)
	gotType, _ := bl.Type.(typ.Type)
	if gotType != typ.PrimitiveBoolean {
		t.Errorf("bl.Type = %v, want PrimitiveBoolean", bl.Type)
	}
}

func TestVisitCharacterLiteral(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	cl := &ast.CharacterLiteral{Value: "a"}
	tc.Visit(cl)
	gotType, _ := cl.Type.(typ.Type)
	if gotType != typ.PrimitiveChar {
		t.Errorf("cl.Type = %v, want PrimitiveChar", cl.Type)
	}
}

func TestVisitNullLiteral_DefaultsToInt(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	nl := &ast.NullLiteral{}
	tc.Visit(nl)
	gotType, _ := nl.Type.(typ.Type)
	if gotType != typ.PrimitiveInt {
		t.Errorf("nl.Type = %v, want PrimitiveInt", nl.Type)
	}
}

func TestVisitNullLiteral_RespectsHint(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	nl := &ast.NullLiteral{}
	nl.TypeHint = typ.PrimitiveString
	tc.Visit(nl)
	gotType, _ := nl.Type.(typ.Type)
	if gotType != typ.PrimitiveString {
		t.Errorf("nl.Type = %v, want PrimitiveString", nl.Type)
	}
}

func TestVisitStringLiteral_NoHintIsString(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	sl := &ast.StringLiteral{Value: "hello"}
	tc.Visit(sl)
	gotType, _ := sl.Type.(typ.Type)
	if gotType != typ.PrimitiveString {
		t.Errorf("sl.Type = %v, want PrimitiveString", sl.Type)
	}
}

func TestVisitJoinedStringExpression_PropagatesToString(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	jse := &ast.JoinedStringExpression{Parts: []ast.StringPart{
		&ast.BasicStringPart{Value: "hi"},
	}}
	tc.Visit(jse)
	gotType, _ := jse.Type.(typ.Type)
	if gotType != typ.PrimitiveString {
		t.Errorf("jse.Type = %v, want PrimitiveString", jse.Type)
	}
}
