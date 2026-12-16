package parser

import (
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// parseExpression dispatches on LA(1) to one of the expression-shape
// productions per grammar rule `expression`. Calls / paren / calc /
// precedence-climber land in T9; T8 covers literals, variables, and
// bare-identifier subset plus joined-string-collapse.
func (p *Parser) parseExpression() ast.Expression {
	// A token of the grammar's `identifier` rule that is also a literal — a
	// hex number, a coord, true / false, null — names a command where a call
	// follows it: `expression` tries `call` before `literal`, and nothing but
	// a call can put a `(` after one of these. RUN (testdata/vectors245.2
	// r-idcall-*): `0x10(1);` is "'0x10' cannot be resolved to a command.",
	// `0_50_50_1_1*()(1)` a star call. goscape read the literal and reported
	// the `(` as a syntax error.
	switch p.ts.LA(1) {
	case lexer.HEX_LITERAL, lexer.COORD_LITERAL, lexer.BOOLEAN_LITERAL, lexer.NULL_LITERAL:
		call := p.ts.LA(2) == lexer.LPAREN
		if !call && p.ts.LA(2) == lexer.MUL && p.ts.LA(3) == lexer.LPAREN {
			p.speculate(func() {
				p.ts.Consume() // the name
				call = p.starCallAhead()
			})
		}
		if call {
			name := p.parseIdentifier()
			if name == nil {
				return nil
			}
			if p.ts.LA(1) == lexer.LPAREN {
				return exprOrNil(p.parseCommandCallTail(name /*star=*/, false))
			}
			p.ts.Consume() // MUL
			return exprOrNil(p.parseCommandCallTail(name /*star=*/, true))
		}
		p.afterLiteralName = p.ts.LT(2).Index // see followsLiteralName
	}
	switch p.ts.LA(1) {
	// Literals
	case lexer.INTEGER_LITERAL, lexer.HEX_LITERAL:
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
		if p.ts.LA(1) == lexer.LPAREN {
			return exprOrNil(p.parseCommandCallTail(name /*star=*/, false))
		}
		if p.ts.LA(1) == lexer.MUL && p.ts.LA(2) == lexer.LPAREN && p.starCallAhead() {
			p.ts.Consume() // MUL
			return exprOrNil(p.parseCommandCallTail(name /*star=*/, true))
		}
		return name
	}

	p.reportError(p.ts.LT(1), "expected expression but found %s", p.ts.LA(1))
	return nil
}

// starCallAhead reports whether the `*(` at LA(1), LA(2), after a name, begins
// the two argument lists of a star command or is the multiplication sign after
// an identifier.
//
// The jar this pin runs parses with ANTLR on (the ATN of its generated
// RuneScriptParser, dumped)
//
//	expression : parenthesis | calc | call | … | identifier ;
//	call       : identifier '*' '(' expressionList? ')' '(' expressionList? ')'
//	           | identifier '(' expressionList? ')' | … ;
//	arithmetic : '(' arithmetic ')' | expression | arithmetic op arithmetic ;
//
// and at the name ANTLR has two readings — a call, or an identifier followed
// by whatever may follow an expression anywhere, which for `*` is the rest of
// an arithmetic — and reads on until one of them cannot go on:
//
//   - the call goes on through `* ( expressionList? ) (`;
//   - the identifier goes on through `* ( arithmetic )`.
//
// It takes the star command when the identifier reading fails first — a `,`
// or nothing between the parentheses, or the `(` of the second list — and
// the identifier when the call fails first or both fail at one token. Then
// the `*` is the operator inside calc and a syntax error anywhere else.
//
// RUN against the jar (testdata/vectors245.2 n-star-*, o-star-*):
//
//	foo*(1);                  "mismatched input '*' expecting ';'" at the `*`
//	calc(foo*(1))             the type checker's "Operator '*' cannot be applied to 'proc', 'int'."
//	foo*(1 2)(3);             at the `*` again: both readings fail at the `2`
//	foo*(1,)(3);              a star command, refused at the `)` after the comma
//	calc(foo*(1, 2))          a star command, "missing '(' at ')'" where the second list should be
//
// goscape committed to the star command at `*(` and reported the missing
// second list, at the token after the first.
func (p *Parser) starCallAhead() bool {
	at := p.ts.Index()
	if star, ok := p.starAhead[at]; ok {
		return star
	}
	// the call: `* ( expressionList? ) (`
	callFail := p.speculate(func() {
		p.ts.Consume() // MUL
		p.ts.Consume() // LPAREN
		// the first list may be empty: `name*()(…)`
		if p.ts.LA(1) != lexer.RPAREN && p.parseExpressionList() == nil {
			return
		}
		if _, ok := p.consumeIf(lexer.RPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close command args but found %s", p.ts.LA(1))
			return
		}
		if p.ts.LA(1) != lexer.LPAREN {
			p.reportError(p.ts.LT(1), "expected LPAREN after `*` for star command but found %s", p.ts.LA(1))
		}
	})
	star := callFail < 0
	if !star {
		// the identifier: `* ( arithmetic )`
		arithFail := p.speculate(func() {
			p.ts.Consume() // MUL
			p.parseArithmeticAtom()
		})
		star = arithFail >= 0 && arithFail < callFail
	}
	if p.starAhead == nil {
		p.starAhead = map[int]bool{}
	}
	p.starAhead[at] = star
	return star
}

// parseCommandCallTail parses the LPAREN expressionList? RPAREN (one or
// two times for `name*(args)(args2)`). `star` reflects whether the
// caller already consumed the MUL.
func (p *Parser) parseCommandCallTail(name *ast.Identifier, star bool) *ast.CommandCallExpression {
	if _, ok := p.consumeIf(lexer.LPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected LPAREN after command name but found %s", p.ts.LA(1))
		return nil
	}
	// The jar's tree builder reads a star call's SECOND list first: of two
	// literals it cannot read, one in each list, the second list's is the
	// one it throws on. RUN (testdata/vectors245.2 r-starthrow-*):
	// `foo*(2147483648)(99999999999)` ends in NumberFormatException: For
	// input string: "99999999999".
	thrownBefore := p.builderThrow
	args := p.parseExpressionList()
	if args == nil {
		return nil
	}
	thrownInFirst := p.builderThrow
	if star && thrownBefore == nil {
		p.builderThrow = nil
		defer func() {
			if p.builderThrow == nil {
				p.builderThrow = thrownInFirst
			}
		}()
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
		// The jar's tree builder takes the two lists by their index among
		// the lists PRESENT in the parse tree (`expressionList(0)`,
		// `expressionList(1)`), and an empty `()` has no list: after an
		// empty first pair the second pair's list is list 0 — the call's
		// arguments — and there is no second list. RUN (testdata/vectors245.2
		// r-star2-*): `mes*()("a")` compiles to mes("a"), `add*()(1, 2)` to
		// add(1, 2), and `queue*()(q, 1)` is the queue with no arguments for
		// the queued script. goscape kept the lists by their parentheses.
		if len(args) == 0 && len(args2) > 0 {
			args, args2 = args2, args
		}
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
	// the calc's own parentheses are no open question: operators inside
	// them say nothing about a `(` group around the calc
	p.groups = append(p.groups, groupCalc)
	arith := p.parseArithmetic()
	p.groups = p.groups[:len(p.groups)-1]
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

// NumberFormatException is the java.lang.NumberFormatException the compiler
// this pin runs dies with on a number it cannot read. The jar's AstBuilder
// converts a literal with Kotlin's String.toInt / toLong(16) and catches
// nothing (RuneScriptKt AstBuilder.visitIntegerLiteral / visitCoordLiteral;
// RUN: `return(2147483648);` ends the jar with
//
//	Exception in thread "main" java.lang.NumberFormatException: For input string: "2147483648"
//	    at ...AstBuilder.visitIntegerLiteral(AstBuilder.kt:309)
//
// and exit status 1, no diagnostic printed — not even the ones other sources
// would have had). The parser panics with it once the source is parsed (see
// Parser.astBuilder: the jar builds its tree only for a source without a
// syntax error); ServerScriptCompiler.Run returns the panic as an
// *InternalError, so the compile fails the same way: with this text and
// without a source position.
type NumberFormatException struct {
	Input string // the text handed to Integer.parseInt / Long.parseLong
	Radix int
}

// Error is the JVM's line for the exception: class name, then the message
// NumberFormatException.forInputString builds (the radix is named unless it
// is 10).
func (e *NumberFormatException) Error() string {
	msg := `java.lang.NumberFormatException: For input string: "` + e.Input + `"`
	if e.Radix != 10 {
		msg += " under radix " + strconv.Itoa(e.Radix)
	}
	return msg
}

// IllegalStateException is a java.lang.IllegalStateException of the jar's
// AstBuilder — Kotlin's error(message) — as NumberFormatException above is
// its java.lang.NumberFormatException.
type IllegalStateException struct {
	Message string
}

// Error is the JVM's line for the exception: class name, then the message.
func (e *IllegalStateException) Error() string {
	return "java.lang.IllegalStateException: " + e.Message
}

// parseIntegerLiteral handles INTEGER_LITERAL / HEX_LITERAL.
func (p *Parser) parseIntegerLiteral() *ast.IntegerLiteral {
	tok := p.consume()
	lit := &ast.IntegerLiteral{SrcLoc: tok.Source}
	p.astBuilder(func() { lit.Value = decodeIntegerLiteralText(tok.Type, tok.Text) })
	return lit
}

// decodeIntegerLiteralText converts a lexer integer-literal token's text into
// an int32 the way the jar's AstBuilder.visitIntegerLiteral does:
//
//	if (text.length > 1 && text[0] == '0' && (text[1] == 'x' || text[1] == 'X'))
//	    return IntegerLiteral(ctx.location, text.substring(2).toLong(16).toInt())
//	return IntegerLiteral(ctx.location, text.toInt())
//
// A decimal literal is Integer.parseInt of the whole text: outside the int
// range it throws. A hex literal is Long.parseLong of the digits, cut to its
// low 32 bits: `0xffffffff` is -1, `0x100000000` is 0 and only a value past
// 0x7fffffffffffffff throws. All RUN (testdata/vectors245.2 p-int-*, y-big-*).
// It panics with a *NumberFormatException where the jar throws one.
func decodeIntegerLiteralText(tt lexer.TokenType, text string) int32 {
	if tt == lexer.HEX_LITERAL {
		n, err := strconv.ParseInt(text[2:], 16, 64)
		if err != nil {
			panic(&NumberFormatException{Input: text[2:], Radix: 16})
		}
		return int32(n)
	}
	return javaParseInt(text)
}

// javaParseInt is Integer.parseInt(text) for a run of digits with an optional
// leading '-': the value, or the jar's NumberFormatException as a panic.
func javaParseInt(text string) int32 {
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		panic(&NumberFormatException{Input: text, Radix: 10})
	}
	return int32(n)
}

// parseCoordLiteral handles COORD_LITERAL as the jar's
// AstBuilder.visitCoordLiteral does:
//
//	val parts = text.split('_').map { it.toInt() }
//	val x = parts[1] shl 6 or parts[3] and 0x3FFF
//	val z = parts[2] shl 6 or parts[4] and 0x3FFF
//	val y = parts[0] and 0x3
//	val packed = z or (x shl 14) or (y shl 28)
//
// `shl`, `or` and `and` are Kotlin infix functions: one precedence, applied
// left to right, so the mask covers the whole of x and z —
// ((parts[1] shl 6) or parts[3]) and 0x3FFF — and a map square past 255 loses
// its high bits. The TypeScript compiler of the later pins wrote the same
// line with `<<`, `|` and `&`, where `&` binds first and only the local part
// is masked; goscape had that form. RUN: `0_256_256_63_63` is 1032255 in the
// jar (goscape wrote 269467711) and `9_999_999_99_99` 511244771
// (testdata/vectors245.2 n-norm-28, -29). A part outside the int range is the
// NumberFormatException of its own text (n-norm-32).
func (p *Parser) parseCoordLiteral() *ast.CoordLiteral {
	tok := p.consume()
	var parts []int32
	if !p.astBuilder(func() { parts = splitCoordParts(tok.Text) }) {
		return &ast.CoordLiteral{SrcLoc: tok.Source}
	}
	if len(parts) != 5 {
		p.reportError(&tok, "coord literal %q must have 5 underscore-separated parts", tok.Text)
		return nil
	}
	x := ((parts[1] << 6) | parts[3]) & 0x3fff
	z := ((parts[2] << 6) | parts[4]) & 0x3fff
	y := parts[0] & 0x3
	packed := z | (x << 14) | (y << 28)
	return &ast.CoordLiteral{SrcLoc: tok.Source, Value: packed}
}

// splitCoordParts splits "A_B_C_D_E" into [A, B, C, D, E] as ints.
func splitCoordParts(text string) []int32 {
	var out []int32
	for seg := range strings.SplitSeq(text, "_") {
		out = append(out, javaParseInt(seg))
	}
	return out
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
		p.reportLexical(&tok, "invalid character literal %q: too short", tok.Text)
		return nil
	}
	inner := tok.Text[1 : len(tok.Text)-1]
	cleaned, err := unescapeStringPart(inner)
	if err != nil {
		p.reportLexical(&tok, "invalid character literal %q: %v", tok.Text, err)
		return nil
	}
	runes := []rune(cleaned)
	if len(runes) != 1 {
		// a token the lexer already reported (no closing quote, or nothing
		// between the quotes); the jar's lexer makes no token of it
		p.reportLexical(&tok, "invalid character literal %q: cleaned text %q is not exactly 1 char", tok.Text, cleaned)
		return nil
	}
	// The jar's AstBuilder.visitCharacterLiteral throws unless the cleaned
	// text is one char — one UTF-16 unit, which a character outside the BMP
	// is not, though the lexer takes it for a char literal (it reads code
	// points). RUN (testdata/vectors245.2 n-chr-03, o-chr-10): `def_char $c =
	// '😀';` and `'𐀀'` end the compile in
	//
	//	java.lang.IllegalStateException: invalid character literal: text='😀', cleaned=😀
	//
	// while U+FFFF compiles (65535). As every throw of the tree builder, it
	// waits for the end of the parse (see astBuilder).
	p.astBuilder(func() {
		if utf16.RuneLen(runes[0]) != 1 {
			panic(&IllegalStateException{Message: "invalid character literal: text=" + tok.Text + ", cleaned=" + cleaned})
		}
	})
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
	// a local or an array: undecided at the name, as a declaration is (RUN
	// testdata/vectors245.2 r-hashord-*: `mes($ $y #` reports the `#` first)
	p.deciding++
	name := p.parseAdvancedIdentifier()
	p.deciding--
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
