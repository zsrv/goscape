package ast

import (
	"math"
	"strconv"

	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// IntegerLiteral covers TS IntegerLiteral, HEX_LITERAL, BIN_LITERAL
// (lexer disambiguates the source-text shape, but AstBuilder collapses
// them into one IntegerLiteral with a parsed numeric Value — parity
// with AstBuilder.visitIntegerLiteral lines 296-303).
type IntegerLiteral struct {
	SrcLoc lexer.NodeSourceLocation
	Value  int32
	// Number is the literal as the reference holds it: the JavaScript
	// number parseInt gave, not yet cut to 32 bits (Value is ToInt32 of
	// it). The two differ for a literal outside the int range, which the
	// reference's instruction writer wraps and its switch-table writer
	// refuses. Zero in a hand-built literal means "Value".
	Number    float64
	Reference SymbolRef // NAI-206-owned (TS Literal.reference)
	ExpressionBase
}

// JSNumberString is JavaScript's Number-to-string conversion for the values
// an integer literal can hold (integral doubles and ±Infinity): the shortest
// digits that read back as the same double, written out in full below 1e21
// and as d.ddde+N from there — "4294967297", "123456789012345680000",
// "1e+21", "1.2345678901234568e+39". It is how the reference's errors print
// such a number (`Received 1e+21`).
func JSNumberString(n float64) string {
	switch {
	case math.IsInf(n, 1):
		return "Infinity"
	case math.IsInf(n, -1):
		return "-Infinity"
	case n >= 1e21 || n <= -1e21:
		return strconv.FormatFloat(n, 'e', -1, 64)
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}

func (l *IntegerLiteral) Source() lexer.NodeSourceLocation { return l.SrcLoc }
func (l *IntegerLiteral) Kind() NodeKind                   { return KindIntegerLiteral }
func (l *IntegerLiteral) Children() []Node                 { return nil }
func (l *IntegerLiteral) isNode()                          {}
func (l *IntegerLiteral) isExpression()                    {}

// CoordLiteral is the packed coord value computed from `N_N_N_N_N`
// source per AstBuilder.visitCoordLiteral lines 306-316:
//
//	parts = text.split('_').map(int)
//	x = (parts[1] << 6) | (parts[3] & 0x3fff)
//	z = (parts[2] << 6) | (parts[4] & 0x3fff)
//	y = parts[0] & 0x3
//	value = z | (x << 14) | (y << 28)
type CoordLiteral struct {
	SrcLoc lexer.NodeSourceLocation
	Value  int32
	ExpressionBase
}

func (l *CoordLiteral) Source() lexer.NodeSourceLocation { return l.SrcLoc }
func (l *CoordLiteral) Kind() NodeKind                   { return KindCoordLiteral }
func (l *CoordLiteral) Children() []Node                 { return nil }
func (l *CoordLiteral) isNode()                          {}
func (l *CoordLiteral) isExpression()                    {}

// BooleanLiteral is `true` | `false`. Mirrors TS BooleanLiteral.
type BooleanLiteral struct {
	SrcLoc lexer.NodeSourceLocation
	Value  bool
	ExpressionBase
}

func (l *BooleanLiteral) Source() lexer.NodeSourceLocation { return l.SrcLoc }
func (l *BooleanLiteral) Kind() NodeKind                   { return KindBooleanLiteral }
func (l *BooleanLiteral) Children() []Node                 { return nil }
func (l *BooleanLiteral) isNode()                          {}
func (l *BooleanLiteral) isExpression()                    {}

// CharacterLiteral is `'x'` (single character after unescape). Mirrors
// TS CharacterLiteral. Parser-side AstBuilder.visitCharacterLiteral
// validates len==1; in goscape that validation happens at parse time.
type CharacterLiteral struct {
	SrcLoc lexer.NodeSourceLocation
	Value  string // exactly 1 unicode codepoint when valid
	ExpressionBase
}

func (l *CharacterLiteral) Source() lexer.NodeSourceLocation { return l.SrcLoc }
func (l *CharacterLiteral) Kind() NodeKind                   { return KindCharacterLiteral }
func (l *CharacterLiteral) Children() []Node                 { return nil }
func (l *CharacterLiteral) isNode()                          {}
func (l *CharacterLiteral) isExpression()                    {}

// StringLiteral is a quote-delimited string containing only STRING_TEXT
// parts (no tags, no interpolation). Strings with tags / interpolation
// parse to JoinedStringExpression. Mirrors TS StringLiteral.
type StringLiteral struct {
	SrcLoc        lexer.NodeSourceLocation
	Value         string     // unescaped
	Reference     SymbolRef  // NAI-206-owned (TS Literal.reference)
	SubExpression Expression // NAI-206-owned (clientscript re-parse target)
	ExpressionBase
}

func (l *StringLiteral) Source() lexer.NodeSourceLocation { return l.SrcLoc }
func (l *StringLiteral) Kind() NodeKind                   { return KindStringLiteral }
func (l *StringLiteral) Children() []Node                 { return nil }
func (l *StringLiteral) isNode()                          {}
func (l *StringLiteral) isExpression()                    {}

// NullLiteral is `null` — has the constant numeric value -1 (parity
// with TS NullLiteral which extends Literal<number> with value=-1).
type NullLiteral struct {
	SrcLoc lexer.NodeSourceLocation
	ExpressionBase
}

func (l *NullLiteral) Source() lexer.NodeSourceLocation { return l.SrcLoc }
func (l *NullLiteral) Kind() NodeKind                   { return KindNullLiteral }
func (l *NullLiteral) Children() []Node                 { return nil }
func (l *NullLiteral) isNode()                          {}
func (l *NullLiteral) isExpression()                    {}

// Value returns the constant -1, parity with TS NullLiteral(value=-1).
func (l *NullLiteral) Value() int32 { return -1 }
