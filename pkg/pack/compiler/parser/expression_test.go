package parser

import (
	"fmt"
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

// TestIntegerLiteral_PinnedJarVectors: what the RuneScriptCompiler.jar of
// this pin makes of an integer or coord literal — the value it pushes, the
// NumberFormatException it dies with, or (no binary literals in its grammar)
// an identifier. Every row was RUN through the jar (testdata/vectors245.2
// x-int-ret-*, y-big-*-int, p-int-hex-17, n-norm-25..32, z-hex-*).
func TestIntegerLiteral_PinnedJarVectors(t *testing.T) {
	const nfe = "java.lang.NumberFormatException: For input string: "
	for _, tc := range []struct {
		text   string
		value  int32
		throws string
	}{
		{text: "00", value: 0},
		{text: "-0", value: 0},
		{text: "007", value: 7},
		{text: "-007", value: -7},
		{text: "01", value: 1},
		{text: "-2147483648", value: -2147483648},
		{text: "0x0", value: 0},
		{text: "0XaB", value: 171},
		{text: "0x7FFFFFFF", value: 2147483647},
		{text: "0xffffffff", value: -1},
		{text: "0x00000000ffffffff", value: -1},
		{text: "0x100000000", value: 0},
		{text: "0x100000001", value: 1},
		{text: "0xfffffffff", value: -1},
		{text: "0x7fffffffffffffff", value: -1},
		{text: "0x123456789abcdef0", value: -1698898192},
		{text: "2147483648", throws: nfe + `"2147483648"`},
		{text: "4294967296", throws: nfe + `"4294967296"`},
		{text: "-4294967295", throws: nfe + `"-4294967295"`},
		{text: "-99999999999", throws: nfe + `"-99999999999"`},
		{text: "9007199254740993", throws: nfe + `"9007199254740993"`},
		{text: "99999999999999999999", throws: nfe + `"99999999999999999999"`},
		{text: "1234567890123456789012345678901234567890", throws: nfe + `"1234567890123456789012345678901234567890"`},
		{text: "0x8000000000000000", throws: nfe + `"8000000000000000" under radix 16`},
		{text: "0xffffffffffffffff", throws: nfe + `"ffffffffffffffff" under radix 16`},
		{text: "0x1ffffffffffffffff", throws: nfe + `"1ffffffffffffffff" under radix 16`},
		{text: "0_50_50_0_0", value: 52432000},
		{text: "0_50_50_0_64", value: 52432064},
		{text: "4_50_50_0_0", value: 52432000},
		{text: "0_256_256_63_63", value: 1032255},
		{text: "9_999_999_99_99", value: 511244771},
		{text: "99999999999_50_50_0_0", throws: nfe + `"99999999999"`},
	} {
		t.Run(tc.text, func(t *testing.T) {
			var thrown string
			var got int32
			func() {
				defer func() {
					if r := recover(); r != nil {
						thrown = fmt.Sprint(r)
					}
				}()
				switch e := parseSingleExprStmt(t, tc.text).(type) {
				case *ast.IntegerLiteral:
					got = e.Value
				case *ast.CoordLiteral:
					got = e.Value
				default:
					t.Fatalf("expr = %T, want a literal", e)
				}
			}()
			if thrown != tc.throws {
				t.Fatalf("thrown %q, want %q", thrown, tc.throws)
			}
			if got != tc.value {
				t.Errorf("value = %d, want %d", got, tc.value)
			}
		})
	}
	for _, text := range []string{"0b101", "0B11", "0b1", "0b11111111111111111111111111111111", "0b100000000000000000000000000000001", "1e5", "5L", "0x", "0xg"} {
		if e, ok := parseSingleExprStmt(t, text).(*ast.Identifier); !ok || e.Text != text {
			t.Errorf("%s: parsed as %T, want the identifier", text, parseSingleExprStmt(t, text))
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
