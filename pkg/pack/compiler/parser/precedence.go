package parser

import (
	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
	"slices"
)

// parseCondition climbs the condition operator precedence ladder.
//
// Precedence (low → high), per grammar's left-recursive alt order:
//
//	OR
//	AND
//	EQ | EXCL
//	LT | GT | LTE | GTE
//	atom: LPAREN condition RPAREN | expression
//
// All operators left-associative.
func (p *Parser) parseCondition() ast.Expression {
	return p.parseConditionOr()
}

func (p *Parser) parseConditionOr() ast.Expression {
	left := p.parseConditionAnd()
	if left == nil {
		return nil
	}
	for p.ts.LA(1) == lexer.OR {
		opTok := p.consume()
		p.groupDecided()
		right := p.parseConditionAnd()
		if right == nil {
			return nil
		}
		left = &ast.ConditionExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

func (p *Parser) parseConditionAnd() ast.Expression {
	left := p.parseConditionEq()
	if left == nil {
		return nil
	}
	for p.ts.LA(1) == lexer.AND {
		opTok := p.consume()
		p.groupDecided()
		right := p.parseConditionEq()
		if right == nil {
			return nil
		}
		left = &ast.ConditionExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

func (p *Parser) parseConditionEq() ast.Expression {
	left := p.parseConditionRel()
	if left == nil {
		return nil
	}
	for la := p.ts.LA(1); la == lexer.EQ || la == lexer.EXCL; la = p.ts.LA(1) {
		opTok := p.consume()
		p.groupDecided()
		right := p.parseConditionRel()
		if right == nil {
			return nil
		}
		left = &ast.ConditionExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

func (p *Parser) parseConditionRel() ast.Expression {
	left := p.parseConditionAtom()
	if left == nil {
		return nil
	}
	for {
		la := p.ts.LA(1)
		if la != lexer.LT && la != lexer.GT && la != lexer.LTE && la != lexer.GTE {
			break
		}
		opTok := p.consume()
		p.groupDecided()
		right := p.parseConditionAtom()
		if right == nil {
			return nil
		}
		left = &ast.ConditionExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

// parseConditionAtom handles `LPAREN condition RPAREN` (wrapped in a
// ParenthesizedExpression) or falls through to a normal expression.
func (p *Parser) parseConditionAtom() ast.Expression {
	if p.ts.LA(1) == lexer.LPAREN {
		startTok := p.ts.LT(1)
		p.ts.Consume() // LPAREN
		// `(` in a condition opens a condition or an expression, and the
		// jar's parser does not know which until well after the `)`
		// — until an operator shows at the group's own level (an expression
		// has none): p.groups holds, for each open group, whether it is
		// still undecided
		p.groups = append(p.groups, groupOpen)
		defer func(n int) { p.groups = p.groups[:n] }(len(p.groups) - 1)
		inner := p.parseCondition()
		if inner == nil {
			return nil
		}
		rparen, ok := p.consumeIf(lexer.RPAREN)
		if !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close parenthesized condition but found %s", p.ts.LA(1))
			return nil
		}
		return &ast.ParenthesizedExpression{
			SrcLoc:     spanOf(startTok, &rparen),
			Expression: inner,
		}
	}
	return p.parseExpression()
}

// parseArithmetic climbs the arithmetic operator precedence ladder.
//
// Precedence (low → high), per grammar:
//
//	OR
//	AND
//	PLUS | MINUS
//	MUL | DIV | MOD
//	atom: LPAREN arithmetic RPAREN | expression
//
// All operators left-associative.
func (p *Parser) parseArithmetic() ast.Expression {
	return p.parseArithmeticOr()
}

func (p *Parser) parseArithmeticOr() ast.Expression {
	left := p.parseArithmeticAnd()
	if left == nil {
		return nil
	}
	for p.ts.LA(1) == lexer.OR {
		opTok := p.consume()
		p.groupDecided()
		right := p.parseArithmeticAnd()
		if right == nil {
			return nil
		}
		left = &ast.ArithmeticExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

func (p *Parser) parseArithmeticAnd() ast.Expression {
	left := p.parseArithmeticAdd()
	if left == nil {
		return nil
	}
	for p.ts.LA(1) == lexer.AND {
		opTok := p.consume()
		p.groupDecided()
		right := p.parseArithmeticAdd()
		if right == nil {
			return nil
		}
		left = &ast.ArithmeticExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

func (p *Parser) parseArithmeticAdd() ast.Expression {
	left := p.parseArithmeticMul()
	if left == nil {
		return nil
	}
	for la := p.ts.LA(1); la == lexer.PLUS || la == lexer.MINUS; la = p.ts.LA(1) {
		opTok := p.consume()
		p.groupDecided()
		right := p.parseArithmeticMul()
		if right == nil {
			return nil
		}
		left = &ast.ArithmeticExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

func (p *Parser) parseArithmeticMul() ast.Expression {
	left := p.parseArithmeticAtom()
	if left == nil {
		return nil
	}
	for la := p.ts.LA(1); la == lexer.MUL || la == lexer.DIV || la == lexer.MOD; la = p.ts.LA(1) {
		opTok := p.consume()
		p.groupDecided()
		right := p.parseArithmeticAtom()
		if right == nil {
			return nil
		}
		left = &ast.ArithmeticExpression{
			SrcLoc:   spanOfNodes(left, right),
			Left:     left,
			Operator: &ast.Token{SrcLoc: opTok.Source, Text: opTok.Text},
			Right:    right,
		}
	}
	return left
}

// parseArithmeticAtom handles `LPAREN arithmetic RPAREN` (wrapped in a
// ParenthesizedExpression) or falls through to a normal expression.
func (p *Parser) parseArithmeticAtom() ast.Expression {
	if p.ts.LA(1) == lexer.LPAREN {
		startTok := p.ts.LT(1)
		p.ts.Consume() // LPAREN
		// arithmetic in parentheses or an expression in parentheses: the
		// same open question as a `(` group of a condition
		p.groups = append(p.groups, groupOpen)
		defer func(n int) { p.groups = p.groups[:n] }(len(p.groups) - 1)
		inner := p.parseArithmetic()
		if inner == nil {
			return nil
		}
		rparen, ok := p.consumeIf(lexer.RPAREN)
		if !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close parenthesized arithmetic but found %s", p.ts.LA(1))
			return nil
		}
		return &ast.ParenthesizedExpression{
			SrcLoc:     spanOf(startTok, &rparen),
			Expression: inner,
		}
	}
	return p.parseExpression()
}

// spanOfNodes builds a NodeSourceLocation covering both endpoint nodes.
func spanOfNodes(start, stop ast.Node) lexer.NodeSourceLocation {
	a, b := start.Source(), stop.Source()
	return lexer.NodeSourceLocation{
		Name:      a.Name,
		Line:      a.Line,
		Column:    a.Column,
		EndLine:   b.EndLine,
		EndColumn: b.EndColumn,
	}
}

// The states of an open `(` group (Parser.groups).
const (
	groupDecided int8 = iota // an operator showed: a condition, or arithmetic
	groupOpen                // nothing but one expression so far: either reading still stands
	groupCalc                // the parentheses of a calc: no open question, and operators inside say nothing about the groups around
)

// groupDecided notes that an operator was read at the level of the innermost
// open `(` group. That group is a condition (or arithmetic) from here on —
// and so is every group around it up to the nearest calc: a `(` group that
// is an expression in parentheses can only hold expressions in parentheses.
func (p *Parser) groupDecided() {
	for i := len(p.groups) - 1; i >= 0 && p.groups[i] != groupCalc; i-- {
		p.groups[i] = groupDecided
	}
}

// inUndecidedPart reports whether the token is inside parentheses the jar's
// parser reads with more than one alternative still open: a `(` group of a
// condition or of a calc that has shown no operator yet (however deep inside
// it), the parentheses of `switch_x (`, the index of a statement's first
// variable.
func (p *Parser) inUndecidedPart(tok *lexer.Token) bool {
	return p.undecided > 0 || slices.Contains(p.groups, groupOpen) ||
		p.undecidedFrom < tok.Index && tok.Index <= p.undecidedTo
}
