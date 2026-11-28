package parser

import (
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
)

func parseSingleExprStmt(t *testing.T, src string) ast.Expression {
	t.Helper()
	stmts, _ := parseSingleScript(t, src+";")
	es, ok := stmts[0].(*ast.ExpressionStatement)
	if !ok {
		t.Fatalf("stmts[0] = %T, want *ExpressionStatement", stmts[0])
	}
	return es.Expression
}

func TestParseExpression_IntegerDecimal(t *testing.T) {
	e := parseSingleExprStmt(t, "42")
	il, ok := e.(*ast.IntegerLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *IntegerLiteral", e)
	}
	if il.Value != 42 {
		t.Errorf("Value = %d, want 42", il.Value)
	}
}

func TestParseExpression_IntegerNegative(t *testing.T) {
	e := parseSingleExprStmt(t, "-5")
	il, ok := e.(*ast.IntegerLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *IntegerLiteral", e)
	}
	if il.Value != -5 {
		t.Errorf("Value = %d, want -5", il.Value)
	}
}

func TestParseExpression_IntegerHex(t *testing.T) {
	e := parseSingleExprStmt(t, "0xff")
	il, ok := e.(*ast.IntegerLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *IntegerLiteral", e)
	}
	if il.Value != 0xff {
		t.Errorf("Value = %d, want 0xff", il.Value)
	}
}

// The compiler this pin bundles (@lostcityrs/runescript 0.9.4) has no binary
// literal: `0b1010` is an identifier there ("'0b1010' could not be resolved
// to a symbol.", RUN), and it is parsed as one here.
func TestParseExpression_IntegerBinIsAnIdentifier(t *testing.T) {
	e := parseSingleExprStmt(t, "0b1010")
	id, ok := e.(*ast.Identifier)
	if !ok {
		t.Fatalf("expr = %T, want *Identifier", e)
	}
	if id.Text != "0b1010" {
		t.Errorf("Text = %q, want 0b1010", id.Text)
	}
}

// TestIntegerLiteral_ReferenceCompilerVectors: the value each literal is
// compiled to by the compiler this pin bundles, @lostcityrs/runescript 0.9.4
// — RUN through Engine-TS's tools/pack/Compiler.ts under bun on
// `[proc,t]()(int) return(<literal>);` and read back out of the script.dat
// it wrote. The reference keeps parseInt's JavaScript number and wraps it to
// 32 bits when it writes the operand; nothing is out of range. goscape
// reported every value outside the int range as a syntax error.
func TestIntegerLiteral_ReferenceCompilerVectors(t *testing.T) {
	for text, want := range map[string]int32{
		"5":                    5,
		"-5":                   -5,
		"007":                  7,
		"2147483647":           2147483647,
		"2147483648":           -2147483648,
		"-2147483648":          -2147483648,
		"-2147483649":          2147483647,
		"99999999999":          1215752191,
		"-99999999999":         -1215752191,
		"9007199254740993":     0, // 2^53 + 1 is the double 2^53
		"12345678901234567890": -350287872,
		"1234567890123456789012345678901234567890": 0,
		"0x7fffffff":          2147483647,
		"0x80000000":          -2147483648,
		"0xffffffff":          -1,
		"0X1F":                31,
		"0x100000000":         0,
		"0x1ffffffffffffffff": 0,
	} {
		e := parseSingleExprStmt(t, text)
		il, ok := e.(*ast.IntegerLiteral)
		if !ok {
			t.Errorf("%s: expr = %T, want *IntegerLiteral", text, e)
			continue
		}
		if il.Value != want {
			t.Errorf("%s: Value = %d, want %d", text, il.Value, want)
		}
	}
}

func TestParseExpression_Boolean(t *testing.T) {
	e := parseSingleExprStmt(t, "true")
	bl, ok := e.(*ast.BooleanLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *BooleanLiteral", e)
	}
	if !bl.Value {
		t.Errorf("Value = false, want true")
	}
}

func TestParseExpression_Null(t *testing.T) {
	e := parseSingleExprStmt(t, "null")
	nl, ok := e.(*ast.NullLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *NullLiteral", e)
	}
	if nl.Value() != -1 {
		t.Errorf("Value() = %d, want -1", nl.Value())
	}
}

func TestParseExpression_Character(t *testing.T) {
	e := parseSingleExprStmt(t, "'x'")
	cl, ok := e.(*ast.CharacterLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *CharacterLiteral", e)
	}
	if cl.Value != "x" {
		t.Errorf("Value = %q, want %q", cl.Value, "x")
	}
}

func TestParseExpression_CoordLiteral(t *testing.T) {
	e := parseSingleExprStmt(t, "0_50_50_0_0")
	cl, ok := e.(*ast.CoordLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *CoordLiteral", e)
	}
	// x=(50<<6)|(0&0x3fff)=3200; z=(50<<6)|(0&0x3fff)=3200; y=0
	// packed = 3200|(3200<<14)|(0<<28) = 52432000
	// Parity with TS AstBuilder.visitCoordLiteral lines 306-316.
	if cl.Value != 52432000 {
		t.Errorf("Value = %d, want 52432000", cl.Value)
	}
}

func TestParseExpression_StringLiteralNoInterp(t *testing.T) {
	e := parseSingleExprStmt(t, `"hello"`)
	sl, ok := e.(*ast.StringLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *StringLiteral", e)
	}
	if sl.Value != "hello" {
		t.Errorf("Value = %q, want %q", sl.Value, "hello")
	}
}

func TestParseExpression_StringLiteralWithEscape(t *testing.T) {
	e := parseSingleExprStmt(t, `"hello \"world\""`)
	sl, ok := e.(*ast.StringLiteral)
	if !ok {
		t.Fatalf("expr = %T, want *StringLiteral", e)
	}
	if sl.Value != `hello "world"` {
		t.Errorf("Value = %q, want %q", sl.Value, `hello "world"`)
	}
}

func TestParseExpression_LocalVariable(t *testing.T) {
	e := parseSingleExprStmt(t, "$var")
	lv, ok := e.(*ast.LocalVariableExpression)
	if !ok {
		t.Fatalf("expr = %T, want *LocalVariableExpression", e)
	}
	if lv.Name.Text != "var" {
		t.Errorf("Name.Text = %q, want %q", lv.Name.Text, "var")
	}
	if lv.IsArray() {
		t.Error("IsArray = true, want false")
	}
}

func TestParseExpression_LocalArrayVariable(t *testing.T) {
	e := parseSingleExprStmt(t, "$arr(0)")
	lv, ok := e.(*ast.LocalVariableExpression)
	if !ok {
		t.Fatalf("expr = %T, want *LocalVariableExpression", e)
	}
	if !lv.IsArray() {
		t.Fatal("IsArray = false, want true")
	}
	if lv.Index == nil {
		t.Fatal("Index = nil")
	}
}

func TestParseExpression_GameVariableMod(t *testing.T) {
	e := parseSingleExprStmt(t, "%var")
	gv, ok := e.(*ast.GameVariableExpression)
	if !ok {
		t.Fatalf("expr = %T, want *GameVariableExpression", e)
	}
	if gv.Dot {
		t.Error("Dot = true, want false")
	}
	if gv.Name.Text != "var" {
		t.Errorf("Name.Text = %q, want %q", gv.Name.Text, "var")
	}
}

func TestParseExpression_GameVariableDotMod(t *testing.T) {
	e := parseSingleExprStmt(t, ".%var")
	gv, ok := e.(*ast.GameVariableExpression)
	if !ok {
		t.Fatalf("expr = %T, want *GameVariableExpression", e)
	}
	if !gv.Dot {
		t.Error("Dot = false, want true")
	}
}

func TestParseExpression_ConstantVariable(t *testing.T) {
	e := parseSingleExprStmt(t, "^max")
	cv, ok := e.(*ast.ConstantVariableExpression)
	if !ok {
		t.Fatalf("expr = %T, want *ConstantVariableExpression", e)
	}
	if cv.Name.Text != "max" {
		t.Errorf("Name.Text = %q, want %q", cv.Name.Text, "max")
	}
}

func TestParseExpression_BareIdentifier(t *testing.T) {
	e := parseSingleExprStmt(t, "some_name")
	id, ok := e.(*ast.Identifier)
	if !ok {
		t.Fatalf("expr = %T, want *Identifier", e)
	}
	if id.Text != "some_name" {
		t.Errorf("Text = %q, want %q", id.Text, "some_name")
	}
}

func TestParseExpressionStatement(t *testing.T) {
	stmts, _ := parseSingleScript(t, "42;")
	es, ok := stmts[0].(*ast.ExpressionStatement)
	if !ok {
		t.Fatalf("stmts[0] = %T, want *ExpressionStatement", stmts[0])
	}
	if _, ok := es.Expression.(*ast.IntegerLiteral); !ok {
		t.Fatalf("Expression = %T, want *IntegerLiteral", es.Expression)
	}
}

func TestParseAssignmentStatement_Single(t *testing.T) {
	stmts, _ := parseSingleScript(t, "$var = 0;")
	as, ok := stmts[0].(*ast.AssignmentStatement)
	if !ok {
		t.Fatalf("stmts[0] = %T, want *AssignmentStatement", stmts[0])
	}
	if got, want := len(as.Vars), 1; got != want {
		t.Fatalf("len(Vars) = %d, want %d", got, want)
	}
	if got, want := len(as.Expressions), 1; got != want {
		t.Fatalf("len(Expressions) = %d, want %d", got, want)
	}
}

func TestParseAssignmentStatement_Multi(t *testing.T) {
	stmts, _ := parseSingleScript(t, "$a, $b = 1, 2;")
	as := stmts[0].(*ast.AssignmentStatement)
	if got, want := len(as.Vars), 2; got != want {
		t.Fatalf("len(Vars) = %d, want %d", got, want)
	}
	if got, want := len(as.Expressions), 2; got != want {
		t.Fatalf("len(Expressions) = %d, want %d", got, want)
	}
}

func TestParseAssignmentStatement_GameVarLhs(t *testing.T) {
	stmts, _ := parseSingleScript(t, "%var = 1;")
	as := stmts[0].(*ast.AssignmentStatement)
	if _, ok := as.Vars[0].(*ast.GameVariableExpression); !ok {
		t.Fatalf("Vars[0] = %T, want *GameVariableExpression", as.Vars[0])
	}
}

// TestParseExpression_StringWithTagOnlyIsJoined pins the spec §8 rule:
// a string containing a tag (but no interpolation) collapses to
// JoinedStringExpression, not StringLiteral.
func TestParseExpression_StringWithTagOnlyIsJoined(t *testing.T) {
	e := parseSingleExprStmt(t, `"<br>"`)
	if _, ok := e.(*ast.JoinedStringExpression); !ok {
		t.Fatalf("expr = %T, want *JoinedStringExpression for tag-only string", e)
	}
}

// TestParseExpression_StringWithPTagIsJoinedWithPTagPart pins parser-
// level handling of STRING_P_TAG: the `<p,name>` tag must produce a
// PTagStringPart inside a JoinedStringExpression.
func TestParseExpression_StringWithPTagIsJoinedWithPTagPart(t *testing.T) {
	e := parseSingleExprStmt(t, `"<p,head>text"`)
	js, ok := e.(*ast.JoinedStringExpression)
	if !ok {
		t.Fatalf("expr = %T, want *JoinedStringExpression", e)
	}
	if len(js.Parts) == 0 {
		t.Fatal("Parts is empty")
	}
	if _, ok := js.Parts[0].(*ast.PTagStringPart); !ok {
		t.Fatalf("Parts[0] = %T, want *PTagStringPart", js.Parts[0])
	}
}

// TestParse_StarCallNeedsItsSecondList: `name*(…)` is a star command only
// with its second argument list (starCallAhead). Every row is from a RUN of
// the bundled runescript 0.9.4 over the statement on line 2 of a proc
// (fixture vectors n-star-*): the sources without a syntax error there must
// parse here, and the first syntax error of the others must be at the same
// column — the `*`, where goscape reported the token after the first list.
func TestParse_StarCallNeedsItsSecondList(t *testing.T) {
	for _, stmt := range []string{"foo*(1)(2);", "def_int $x = foo*(1)(2);", "(foo*(1)(2));", "def_int $x = calc(foo*(1));"} {
		p, cl := newTestParserCollecting(t, "[proc,t]\n"+stmt+"\n")
		if sf := p.ParseScriptFile(); sf == nil || len(cl.Errors) != 0 {
			t.Errorf("%s: errors %+v, want none", stmt, cl.Errors)
		}
	}
	for _, tc := range []struct {
		stmt   string
		column int
	}{
		{"foo*(1);", 4},
		{"def_int $x = foo*(1);", 17},
		{"mes(foo*(1));", 8},
		{"(foo*(1));", 5},
		{"if (foo*(1) = 1) {\n    return;\n}", 8},
		{"foo*;", 4},
	} {
		p, cl := newTestParserCollecting(t, "[proc,t]\n"+tc.stmt+"\n")
		p.ParseScriptFile()
		if len(cl.Errors) == 0 || cl.Errors[0].Line != 2 || cl.Errors[0].Column != tc.column {
			t.Errorf("%s: errors %+v, want the first at 2:%d", tc.stmt, cl.Errors, tc.column)
		}
	}
}
