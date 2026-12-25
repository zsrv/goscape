package parser

import (
	"fmt"
	"strconv"
	"unicode/utf16"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// parseExpression dispatches on LA(1) to one of the expression-shape
// productions per grammar rule `expression`. Calls / paren / calc /
// precedence-climber land in T9; T8 covers literals, variables, and
// bare-identifier subset plus joined-string-collapse.
func (p *Parser) parseExpression() ast.Expression {
	// `call : identifier LPAREN … | identifier MUL LPAREN … RPAREN LPAREN …`,
	// and a hex, boolean, null or coord literal is an identifier too: with an
	// argument list behind it, it is the name of a command (`true(1)` is
	// "'true' cannot be resolved to a command." in the reference, RUN).
	if isIdentifierStart(p.ts.LA(1)) && (p.ts.LA(2) == lexer.LPAREN || p.ts.LA(2) == lexer.MUL && p.starCallAt(p.ts.LT(2))) {
		name := p.parseIdentifier()
		if name == nil {
			return nil
		}
		star := p.ts.LA(1) == lexer.MUL
		if star {
			p.ts.Consume()
		}
		return exprOrNil(p.parseCommandCallTail(name, star))
	}
	switch p.ts.LA(1) {
	// Literals
	case lexer.INTEGER_LITERAL, lexer.HEX_LITERAL, lexer.BIN_LITERAL:
		return exprOrNil(p.parseIntegerLiteral())
	case lexer.COORD_LITERAL:
		return exprOrNil(p.parseCoordLiteral())
	case lexer.BOOLEAN_LITERAL:
		return exprOrNil(p.parseBooleanLiteral())
	case lexer.CHAR_LITERAL:
		return exprOrNil(p.parseCharacterLiteral())
	case lexer.NULL_LITERAL:
		return exprOrNil(p.parseNullLiteral())
	case lexer.QUOTE_OPEN:
		return p.parseStringLiteralOrJoined()

	// Variables
	case lexer.DOLLAR:
		return exprOrNil(p.parseLocalVariableOrArray())
	case lexer.MOD, lexer.DOTMOD:
		return exprOrNil(p.parseGameVariable())
	case lexer.CARET:
		return exprOrNil(p.parseConstantVariable())

	// Call shapes
	case lexer.TILDE:
		return exprOrNil(p.parseProcCall())
	case lexer.AT:
		return exprOrNil(p.parseJumpCall())

	// Parenthesized expression or calc
	case lexer.LPAREN:
		return exprOrNil(p.parseParenthesizedExpression())
	case lexer.CALC:
		return exprOrNil(p.parseCalcExpression())
	}

	// Bare identifier — covers all identifier-start tokens per grammar
	// `identifier` rule. May be followed by LPAREN for a command call.
	if isIdentifierStart(p.ts.LA(1)) {
		name := p.parseIdentifier()
		if name == nil {
			return nil
		}
		return name
	}

	p.reportError(p.ts.LT(1), "expected expression but found %s", p.ts.LA(1))
	return nil
}

// starCallAt reports whether the MUL token tok is the `*` of a star
// command's call,
//
//	identifier MUL LPAREN expressionList? RPAREN LPAREN expressionList? RPAREN
//
// rather than a multiplication sign after a name: the answer the reference's
// parser comes to, worked out for the whole file by tagStarCalls.
func (p *Parser) starCallAt(tok *lexer.Token) bool {
	if p.starCalls == nil {
		p.starCalls = map[int]bool{}
		seen, types := p.seenTokens()
		tagged, _ := tagStarCalls(types)
		for i, t := range tagged {
			if t == starCall {
				p.starCalls[seen[i].Index] = true
			}
		}
	}
	return p.starCalls[tok.Index]
}

// parseCommandCallTail parses the LPAREN expressionList? RPAREN (one or
// two times for `name*(args)(args2)`). `star` reflects whether the
// caller already consumed the MUL.
func (p *Parser) parseCommandCallTail(name *ast.Identifier, star bool) *ast.CommandCallExpression {
	if _, ok := p.consumeIf(lexer.LPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected LPAREN after command name but found %s", p.ts.LA(1))
		return nil
	}
	args := p.parseExpressionList()
	if args == nil {
		return nil
	}
	rparen1, ok := p.consumeIf(lexer.RPAREN)
	if !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN to close command args but found %s", p.ts.LA(1))
		return nil
	}
	var args2 []ast.Expression
	endTok := rparen1
	if star {
		if _, ok := p.consumeIf(lexer.LPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected LPAREN after `*` for star command but found %s", p.ts.LA(1))
			return nil
		}
		args2 = p.parseExpressionList()
		if args2 == nil {
			return nil
		}
		rparen2, ok := p.consumeIf(lexer.RPAREN)
		if !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close star command args2 but found %s", p.ts.LA(1))
			return nil
		}
		endTok = rparen2
	}
	startLoc := name.SrcLoc
	return &ast.CommandCallExpression{
		SrcLoc: lexer.NodeSourceLocation{
			Name: startLoc.Name, Line: startLoc.Line, Column: startLoc.Column,
			EndLine: endTok.Source.EndLine, EndColumn: endTok.Source.EndColumn,
		},
		Name:       name,
		Arguments:  args,
		Arguments2: args2,
	}
}

// parseProcCall parses `TILDE identifier (LPAREN expressionList? RPAREN)?`.
func (p *Parser) parseProcCall() *ast.ProcCallExpression {
	startTok := p.ts.LT(1)
	p.ts.Consume() // TILDE
	name := p.parseIdentifier()
	if name == nil {
		return nil
	}
	var args []ast.Expression
	endLoc := name.SrcLoc
	if _, ok := p.consumeIf(lexer.LPAREN); ok {
		args = p.parseExpressionList()
		if args == nil {
			return nil
		}
		rparen, ok := p.consumeIf(lexer.RPAREN)
		if !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close proc args but found %s", p.ts.LA(1))
			return nil
		}
		endLoc = rparen.Source
	} else {
		args = []ast.Expression{}
	}
	return &ast.ProcCallExpression{
		SrcLoc: lexer.NodeSourceLocation{
			Name: startTok.Source.Name, Line: startTok.Source.Line, Column: startTok.Source.Column,
			EndLine: endLoc.EndLine, EndColumn: endLoc.EndColumn,
		},
		Name:      name,
		Arguments: args,
	}
}

// parseJumpCall parses `AT identifier (LPAREN expressionList? RPAREN)?`.
func (p *Parser) parseJumpCall() *ast.JumpCallExpression {
	startTok := p.ts.LT(1)
	p.ts.Consume() // AT
	name := p.parseIdentifier()
	if name == nil {
		return nil
	}
	var args []ast.Expression
	endLoc := name.SrcLoc
	if _, ok := p.consumeIf(lexer.LPAREN); ok {
		args = p.parseExpressionList()
		if args == nil {
			return nil
		}
		rparen, ok := p.consumeIf(lexer.RPAREN)
		if !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close jump args but found %s", p.ts.LA(1))
			return nil
		}
		endLoc = rparen.Source
	} else {
		args = []ast.Expression{}
	}
	return &ast.JumpCallExpression{
		SrcLoc: lexer.NodeSourceLocation{
			Name: startTok.Source.Name, Line: startTok.Source.Line, Column: startTok.Source.Column,
			EndLine: endLoc.EndLine, EndColumn: endLoc.EndColumn,
		},
		Name:      name,
		Arguments: args,
	}
}

// parseParenthesizedExpression parses `LPAREN expression RPAREN`.
func (p *Parser) parseParenthesizedExpression() *ast.ParenthesizedExpression {
	startTok := p.ts.LT(1)
	p.ts.Consume() // LPAREN
	inner := p.parseExpression()
	if inner == nil {
		return nil
	}
	rparen, ok := p.consumeIf(lexer.RPAREN)
	if !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN to close parenthesized expression but found %s", p.ts.LA(1))
		return nil
	}
	return &ast.ParenthesizedExpression{
		SrcLoc:     spanOf(startTok, &rparen),
		Expression: inner,
	}
}

// parseCalcExpression parses `CALC LPAREN arithmetic RPAREN`. Inner
// expression is parsed via the arithmetic precedence climber.
func (p *Parser) parseCalcExpression() *ast.CalcExpression {
	startTok := p.ts.LT(1)
	p.ts.Consume() // CALC
	if _, ok := p.consumeIf(lexer.LPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected LPAREN after calc but found %s", p.ts.LA(1))
		return nil
	}
	arith := p.parseArithmetic()
	if arith == nil {
		return nil
	}
	rparen, ok := p.consumeIf(lexer.RPAREN)
	if !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN to close calc but found %s", p.ts.LA(1))
		return nil
	}
	return &ast.CalcExpression{
		SrcLoc:     spanOf(startTok, &rparen),
		Expression: arith,
	}
}

// parseIntegerLiteral handles INTEGER_LITERAL / HEX_LITERAL / BIN_LITERAL.
// Mirrors TS AstBuilder.visitIntegerLiteral / visitHexLiteral /
// visitBinLiteral (AstBuilder.ts:297-307 @ runescript 0.9.7): the literal is
// kept as text plus radix, `0x` / `0b` stripped. Its value — and whether it
// fits its type — is decided by type checking, so a literal of any length
// parses.
func (p *Parser) parseIntegerLiteral() *ast.IntegerLiteral {
	tok := p.consume()
	switch tok.Type {
	case lexer.HEX_LITERAL:
		return &ast.IntegerLiteral{SrcLoc: tok.Source, Value: tok.Text[2:], Radix: ast.RadixHexadecimal}
	case lexer.BIN_LITERAL:
		return &ast.IntegerLiteral{SrcLoc: tok.Source, Value: tok.Text[2:], Radix: ast.RadixBinary}
	default: // INTEGER_LITERAL
		return &ast.IntegerLiteral{SrcLoc: tok.Source, Value: tok.Text, Radix: ast.RadixDecimal}
	}
}

// parseCoordLiteral handles COORD_LITERAL. Bit-packs per TS
// AstBuilder.visitCoordLiteral lines 306-316.
func (p *Parser) parseCoordLiteral() *ast.CoordLiteral {
	tok := p.consume()
	parts, err := splitCoordParts(tok.Text)
	if err != nil {
		p.reportError(&tok, "invalid coord literal %q: %v", tok.Text, err)
		return nil
	}
	if len(parts) != 5 {
		p.reportError(&tok, "coord literal %q must have 5 underscore-separated parts", tok.Text)
		return nil
	}
	x := (parts[1] << 6) | (parts[3] & 0x3fff)
	z := (parts[2] << 6) | (parts[4] & 0x3fff)
	y := parts[0] & 0x3
	packed := int32(z | (x << 14) | (y << 28))
	return &ast.CoordLiteral{SrcLoc: tok.Source, Value: packed}
}

// splitCoordParts splits "A_B_C_D_E" into [A, B, C, D, E] as ints.
func splitCoordParts(text string) ([]int32, error) {
	out := []int32{}
	start := 0
	for i := 0; i <= len(text); i++ {
		if i == len(text) || text[i] == '_' {
			seg := text[start:i]
			n, err := strconv.ParseInt(seg, 10, 32)
			if err != nil {
				return nil, err
			}
			out = append(out, int32(n))
			start = i + 1
		}
	}
	return out, nil
}

// parseBooleanLiteral handles BOOLEAN_LITERAL.
func (p *Parser) parseBooleanLiteral() *ast.BooleanLiteral {
	tok := p.consume()
	return &ast.BooleanLiteral{SrcLoc: tok.Source, Value: tok.Text == "true"}
}

// parseCharacterLiteral handles CHAR_LITERAL: `'x'` after stripping
// quotes + unescaping must have length 1.
func (p *Parser) parseCharacterLiteral() *ast.CharacterLiteral {
	tok := p.consume()
	if len(tok.Text) < 2 {
		p.reportError(&tok, "invalid character literal %q: too short", tok.Text)
		return nil
	}
	inner := tok.Text[1 : len(tok.Text)-1]
	cleaned, err := unescapeStringPart(inner)
	if err != nil {
		p.reportError(&tok, "invalid character literal %q: %v", tok.Text, err)
		return nil
	}
	runes := []rune(cleaned)
	if len(runes) != 1 {
		// a token the lexer already reported (no closing quote, or nothing
		// between the quotes); the reference's lexer makes no token of it
		p.reportError(&tok, "invalid character literal %q: cleaned text %q is not exactly 1 char", tok.Text, cleaned)
		return nil
	}
	// AstBuilder.visitCharacterLiteral in the bundled runescript 0.9.7:
	// `if (cleaned.length !== 1) throw Error(`invalid character literal:
	// text=${text}, cleaned=${cleaned}`)`. The length is in UTF-16 units, so
	// the one character the lexer lets through that fails here is one outside
	// the BMP (RUN: `def_char $c = '😀';` ends the compile in that throw).
	//
	// The throw is the tree builder's, and the reference builds a file's tree
	// only when its parser reported no syntax error (ScriptParser.invokeParser:
	// `if (parser.numberOfSyntaxErrors > 0) return null`): beside a parser
	// syntax error anywhere in the file the literal is never looked at and
	// the file is rejected for the syntax error; beside a lexer error alone
	// the tree is built and the throw stands. So it is only noted here
	// (BuilderThrow); the parse phase raises it when the file has no parser
	// syntax error. goscape used to panic on the spot.
	if utf16.RuneLen(runes[0]) != 1 && p.builderThrow == "" {
		p.builderThrow = fmt.Sprintf("invalid character literal: text=%s, cleaned=%s", tok.Text, cleaned)
	}
	return &ast.CharacterLiteral{SrcLoc: tok.Source, Value: cleaned}
}

// parseNullLiteral handles NULL_LITERAL.
func (p *Parser) parseNullLiteral() *ast.NullLiteral {
	tok := p.consume()
	return &ast.NullLiteral{SrcLoc: tok.Source}
}

// parseStringLiteralOrJoined handles QUOTE_OPEN through QUOTE_CLOSE.
//
// Decision: if the body contains only STRING_TEXT parts, return
// *StringLiteral; if any STRING_TAG / STRING_CLOSE_TAG /
// STRING_PARTIAL_TAG / STRING_P_TAG / STRING_EXPR_START appears,
// return *JoinedStringExpression.
func (p *Parser) parseStringLiteralOrJoined() ast.Expression {
	startTok := p.consume() // QUOTE_OPEN

	type rawPart struct {
		kind lexer.TokenType
		tok  lexer.Token
		expr ast.Expression
		src  lexer.NodeSourceLocation
	}
	var raw []rawPart
	hasNonText := false

	for {
		la := p.ts.LA(1)
		switch la {
		case lexer.STRING_TEXT:
			tok := p.consume()
			raw = append(raw, rawPart{kind: la, tok: tok, src: tok.Source})
		case lexer.STRING_TAG, lexer.STRING_CLOSE_TAG, lexer.STRING_PARTIAL_TAG:
			tok := p.consume()
			raw = append(raw, rawPart{kind: la, tok: tok, src: tok.Source})
			hasNonText = true
		case lexer.STRING_P_TAG:
			tok := p.consume()
			raw = append(raw, rawPart{kind: la, tok: tok, src: tok.Source})
			hasNonText = true
		case lexer.STRING_EXPR_START:
			startExpr := p.consume()
			inner := p.parseExpression()
			if inner == nil {
				return nil
			}
			endExpr, ok := p.consumeIf(lexer.STRING_EXPR_END)
			if !ok {
				p.reportError(p.ts.LT(1), "expected > to close string interpolation but found %s", p.ts.LA(1))
				return nil
			}
			raw = append(raw, rawPart{
				kind: la,
				tok:  startExpr,
				expr: inner,
				src:  spanOf(&startExpr, &endExpr),
			})
			hasNonText = true
		case lexer.QUOTE_CLOSE:
			closeTok := p.consume()
			if !hasNonText {
				var sb []byte
				for _, r := range raw {
					unesc, err := unescapeStringPart(r.tok.Text)
					if err != nil {
						p.reportError(&r.tok, "invalid escape in string: %v", err)
						return nil
					}
					sb = append(sb, unesc...)
				}
				return &ast.StringLiteral{
					SrcLoc: spanOf(&startTok, &closeTok),
					Value:  string(sb),
				}
			}
			parts := []ast.StringPart{}
			for _, r := range raw {
				switch r.kind {
				case lexer.STRING_TEXT:
					unesc, err := unescapeStringPart(r.tok.Text)
					if err != nil {
						p.reportError(&r.tok, "invalid escape in string: %v", err)
						return nil
					}
					parts = append(parts, &ast.BasicStringPart{SrcLoc: r.src, Value: unesc})
				case lexer.STRING_TAG, lexer.STRING_CLOSE_TAG, lexer.STRING_PARTIAL_TAG:
					parts = append(parts, &ast.BasicStringPart{SrcLoc: r.src, Value: r.tok.Text})
				case lexer.STRING_P_TAG:
					parts = append(parts, &ast.PTagStringPart{SrcLoc: r.src, Value: r.tok.Text})
				case lexer.STRING_EXPR_START:
					parts = append(parts, &ast.ExpressionStringPart{SrcLoc: r.src, Expression: r.expr})
				}
			}
			return &ast.JoinedStringExpression{
				SrcLoc: spanOf(&startTok, &closeTok),
				Parts:  parts,
			}
		case lexer.EOF:
			p.reportError(p.ts.LT(1), "unexpected EOF inside string literal")
			return nil
		default:
			p.reportError(p.ts.LT(1), "unexpected token %s inside string literal", la)
			return nil
		}
	}
}

// unescapeStringPart replaces `\\ \' \" \<` with the unescaped chars.
// Mirrors TS AstBuilder.unescape lines 463-480.
func unescapeStringPart(value string) (string, error) {
	var out []byte
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\\' {
			if i == len(value)-1 {
				return "", errUnsupportedEscape{next: '\\'}
			}
			n := value[i+1]
			switch n {
			case '\\', '\'', '"', '<':
				out = append(out, n)
				i++
				continue
			}
			return "", errUnsupportedEscape{next: n}
		}
		out = append(out, c)
	}
	return string(out), nil
}

type errUnsupportedEscape struct{ next byte }

func (e errUnsupportedEscape) Error() string {
	return "unsupported escape sequence: \\" + string([]byte{e.next})
}

// parseLocalVariableOrArray handles `$name` and `$name(index)`.
func (p *Parser) parseLocalVariableOrArray() *ast.LocalVariableExpression {
	startTok := p.ts.LT(1)
	p.ts.Consume() // DOLLAR
	name := p.parseAdvancedIdentifier()
	if name == nil {
		return nil
	}
	if p.ts.LA(1) != lexer.LPAREN {
		return &ast.LocalVariableExpression{
			SrcLoc: lexer.NodeSourceLocation{
				Name: startTok.Source.Name, Line: startTok.Source.Line, Column: startTok.Source.Column,
				EndLine: name.SrcLoc.EndLine, EndColumn: name.SrcLoc.EndColumn,
			},
			Name: name,
		}
	}
	p.ts.Consume() // LPAREN
	idx := p.parseExpression()
	if idx == nil {
		return nil
	}
	rparen, ok := p.consumeIf(lexer.RPAREN)
	if !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN after array index but found %s", p.ts.LA(1))
		return nil
	}
	return &ast.LocalVariableExpression{
		SrcLoc: spanOf(startTok, &rparen),
		Name:   name,
		Index:  idx,
	}
}

// parseGameVariable handles `%name` and `.%name`.
func (p *Parser) parseGameVariable() *ast.GameVariableExpression {
	startTok := p.ts.LT(1)
	dot := startTok.Type == lexer.DOTMOD
	p.ts.Consume() // MOD or DOTMOD
	name := p.parseAdvancedIdentifier()
	if name == nil {
		return nil
	}
	return &ast.GameVariableExpression{
		SrcLoc: lexer.NodeSourceLocation{
			Name: startTok.Source.Name, Line: startTok.Source.Line, Column: startTok.Source.Column,
			EndLine: name.SrcLoc.EndLine, EndColumn: name.SrcLoc.EndColumn,
		},
		Dot:  dot,
		Name: name,
	}
}

// parseConstantVariable handles `^name`.
func (p *Parser) parseConstantVariable() *ast.ConstantVariableExpression {
	startTok := p.ts.LT(1)
	p.ts.Consume() // CARET
	name := p.parseAdvancedIdentifier()
	if name == nil {
		return nil
	}
	return &ast.ConstantVariableExpression{
		SrcLoc: lexer.NodeSourceLocation{
			Name: startTok.Source.Name, Line: startTok.Source.Line, Column: startTok.Source.Column,
			EndLine: name.SrcLoc.EndLine, EndColumn: name.SrcLoc.EndColumn,
		},
		Name: name,
	}
}
