package semantics

import (
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

func TestVisitAssignment_MultiAssignArrayRejected(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	// LHS array element (Index non-nil ⇒ IsArray)
	arr := &ast.LocalVariableExpression{
		Name:  &ast.Identifier{Text: "arr"},
		Index: &ast.IntegerLiteral{Value: 0},
	}
	scalar := &ast.LocalVariableExpression{Name: &ast.Identifier{Text: "y"}}
	rhs1 := &ast.IntegerLiteral{Value: 1}
	rhs1.Type = typ.PrimitiveInt
	rhs2 := &ast.IntegerLiteral{Value: 2}
	rhs2.Type = typ.PrimitiveInt
	a := &ast.AssignmentStatement{
		Vars:        []ast.VariableExpressionNode{arr, scalar},
		Expressions: []ast.Expression{rhs1, rhs2},
	}
	tc.Visit(a)
	found := false
	for _, d := range tc.diagnostics.List() {
		if d.Message == diagnostics.MessageAssignMultiArray {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected MessageAssignMultiArray; got %v", tc.diagnostics.List())
	}
}

// TestVisitExpressionStatement_NoWarning: a statement whose value is discarded
// draws no diagnostic — runescript 0.9.4 has no "Value is discarded." (see
// visitExpressionStatement; RUN: TestCompile_DiscardedValueIsNoWarning). This
// test held the warning of the compiler's later versions.
func TestVisitExpressionStatement_NoWarning(t *testing.T) {
	tc := newBasicCheckingFixture(t)
	lit := &ast.IntegerLiteral{Value: 1}
	lit.Type = typ.PrimitiveInt
	es := &ast.ExpressionStatement{Expression: lit}
	tc.Visit(es)
	if got := tc.diagnostics.List(); len(got) != 0 {
		t.Errorf("diagnostics %v, want none", got)
	}
}
