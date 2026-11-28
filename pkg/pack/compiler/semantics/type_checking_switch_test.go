package semantics

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// TestVisitSwitchStatement_InvalidType: the diagnostic of a switch over a name
// that is no type is ScriptRegistration's, wherever the switch stands, and
// leaves the switch with the type `error`; the type checker then says nothing
// more of the type (PreTypeChecking.ts:418-437 / TypeChecking.ts:247-272 of
// runescript 0.9.4; RUN: TestCompile_SwitchTypeIsThePrePass). This test held
// that the type checker reported it.
func TestVisitSwitchStatement_InvalidType(t *testing.T) {
	tm, trm, root, d := newTestFixture(t)
	sr := NewScriptRegistration(tm, trm, root, d, StrictFeatureLevel{})
	sw := &ast.SwitchStatement{TypeToken: &ast.Token{Text: "switch_nonexistent"}}
	inner := &ast.SwitchStatement{TypeToken: &ast.Token{Text: "switch_alsonone"}}
	sw.Cases = []*ast.SwitchCase{{Statements: []ast.Statement{&ast.WhileStatement{ThenStatement: &ast.BlockStatement{Statements: []ast.Statement{inner}}}}}}
	sr.visitStatement(&ast.IfStatement{ThenStatement: sw})
	var got []string
	for _, diag := range d.List() {
		got = append(got, fmt.Sprintf(diag.Message, diag.MessageArgs...))
	}
	if want := []string{"'nonexistent' is not a valid type.", "'alsonone' is not a valid type."}; !slices.Equal(got, want) {
		t.Errorf("ScriptRegistration: %q, want %q", got, want)
	}
	if sw.Type != typ.Type(typ.MetaError) || inner.Type != typ.Type(typ.MetaError) {
		t.Errorf("types %v, %v, want error", sw.Type, inner.Type)
	}

	tc := NewTypeChecker(tm, trm, root, map[string]DynamicCommandHandler{}, d, StrictFeatureLevel{})
	tc.Visit(sw)
	if n := len(d.List()); n != 2 {
		t.Errorf("the type checker added %d diagnostics: %v", n-2, d.List()[2:])
	}
}

func TestVisitSwitchStatement_DuplicateDefault(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	// Register PrimitiveInt so the switch_int lookup succeeds.
	if err := tc.typeManager.RegisterByRepresentation(typ.PrimitiveInt); err != nil {
		t.Fatalf("RegisterByRepresentation: %v", err)
	}
	d1 := &ast.SwitchCase{Keys: nil} // default
	d2 := &ast.SwitchCase{Keys: nil} // duplicate default
	cond := &ast.IntegerLiteral{Value: 0}
	cond.Type = typ.PrimitiveInt
	sw := &ast.SwitchStatement{
		TypeToken: &ast.Token{Text: "switch_int"},
		Condition: cond,
		Cases:     []*ast.SwitchCase{d1, d2},
	}
	tc.Visit(sw)
	found := false
	for _, d := range tc.diagnostics.List() {
		if strings.Contains(d.Message, "Duplicate default") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected MessageSwitchDuplicateDefault; got %v", tc.diagnostics.List())
	}
	if sw.DefaultCase != d1 {
		t.Errorf("DefaultCase = %p, want %p", sw.DefaultCase, d1)
	}
}

func TestIsConstantExpression_IntegerLiteral(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	if !tc.isConstantExpression(&ast.IntegerLiteral{Value: 7}) {
		t.Error("integer literal should be constant")
	}
}

func TestIsConstantExpression_BooleanLiteral(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	if !tc.isConstantExpression(&ast.BooleanLiteral{Value: true}) {
		t.Error("boolean literal should be constant")
	}
}

func TestIsConstantExpression_NullLiteral(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	if !tc.isConstantExpression(&ast.NullLiteral{}) {
		t.Error("null literal should be constant")
	}
}

func TestIsConstantExpression_ConstantVariable(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	cv := &ast.ConstantVariableExpression{Name: &ast.Identifier{Text: "FOO"}}
	if !tc.isConstantExpression(cv) {
		t.Error("constant variable should be constant")
	}
}

func TestIsConstantExpression_LocalVariable_NotConstant(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	lv := &ast.LocalVariableExpression{Name: &ast.Identifier{Text: "x"}}
	if tc.isConstantExpression(lv) {
		t.Error("local variable should NOT be constant")
	}
}
