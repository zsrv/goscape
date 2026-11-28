package semantics

import (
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

// TestVisitIntegerLiteral_IntUnderAnyHint: an integer literal is an int
// whatever is wanted of it, as in the runescript 0.9.4 this pin bundles
// (TypeChecking.ts:923-925). This test pinned the later compilers'
// conversion (1 under a boolean hint is a boolean). RUN on 0.9.4, fixture
// vectors k-ret2, k-ret3, x-def-boolean-01: `return(1)` from a boolean proc,
// `return(5)` from a string proc and `def_boolean $v = 1` are each "Type
// mismatch: 'int' was given but '...' was expected."
func TestVisitIntegerLiteral_IntUnderAnyHint(t *testing.T) {
	for _, hint := range []typ.Type{typ.PrimitiveBoolean, typ.PrimitiveString, typ.ScriptVarObj, typ.PrimitiveCoord} {
		for _, value := range []int32{0, 1, 5} {
			tc := newBasicCheckingFixture(t)
			il := &ast.IntegerLiteral{Value: value}
			il.TypeHint = hint
			tc.Visit(il)
			if gotType, _ := il.Type.(typ.Type); gotType != typ.PrimitiveInt {
				t.Errorf("%d under a %s hint: type %v, want int", value, hint.Representation(), il.Type)
			}
			if il.Reference != nil {
				t.Errorf("%d under a %s hint: resolved to %v, want no symbol lookup", value, hint.Representation(), il.Reference)
			}
		}
	}
}

// TestVisitBooleanLiteral_BooleanUnderStringHint: a boolean literal is a
// boolean under a string hint too (TypeChecking.ts:931-933 at 0.9.4; the
// later compilers make it the string). RUN on 0.9.4, fixture vector
// x-def-string-14: `def_string $v = true` is "Type mismatch: 'boolean' was
// given but 'string' was expected."
func TestVisitBooleanLiteral_BooleanUnderStringHint(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	bl := &ast.BooleanLiteral{Value: true}
	bl.TypeHint = typ.PrimitiveString
	tc.Visit(bl)
	if gotType, _ := bl.Type.(typ.Type); gotType != typ.PrimitiveBoolean {
		t.Errorf("bl.Type = %v, want PrimitiveBoolean", bl.Type)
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
