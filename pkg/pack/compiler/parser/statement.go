package parser

import (
	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// parseStatement dispatches to the per-statement-kind parsers based on
// LA(1). Dispatch order is final and non-overlapping — each TokenType
// case is unique.
//
// NAI-204-D-PARSER-PANIC-SYNC: on hard-fail returns, callers (parseScript,
// parseBlockStatement, parseSwitchCase) MUST call syncToStatement.
func (p *Parser) parseStatement() ast.Statement {
	switch p.ts.LA(1) {
	case lexer.LBRACE:
		return stmtOrNil(p.parseBlockStatement())
	case lexer.RETURN:
		return stmtOrNil(p.parseReturnStatement())
	case lexer.IF:
		return stmtOrNil(p.parseIfStatement())
	case lexer.WHILE:
		return stmtOrNil(p.parseWhileStatement())
	case lexer.SWITCH_TYPE:
		return p.parseSwitchOrExprStatement()
	case lexer.DEF_TYPE:
		// `def_int` is an identifier too (RuneScriptParser.g4, `identifier`):
		// `def_int;` and `def_int(1);` are expression statements — a name,
		// a command call. Only `def_int $…` is a declaration.
		if la2 := p.ts.LA(2); la2 == lexer.SEMICOLON || la2 == lexer.LPAREN || la2 == lexer.MUL {
			return p.parseAssignOrExprStatement()
		}
		return p.parseDeclOrArrayDecl()
	case lexer.SEMICOLON:
		return p.parseEmptyStatement()
	}
	return p.parseAssignOrExprStatement()
}

// stmtOrNil, exprOrNil and varOrNil convert the result of a production
// that returns a concrete node pointer into its interface type, mapping a
// nil pointer to an untyped nil. Every caller detects a failed production
// with `x == nil`; returning the pointer directly from an interface-typed
// dispatcher would wrap a failed (nil) result in a non-nil interface,
// which then passes those checks and is dereferenced later. A malformed
// script must end as a syntax diagnostic, as it does under the TS ANTLR
// parser (ParserErrorListener.ts), not as a panic.
func stmtOrNil[T any, PT interface {
	*T
	ast.Statement
}](n PT) ast.Statement {
	if n == nil {
		return nil
	}
	return n
}

func exprOrNil[T any, PT interface {
	*T
	ast.Expression
}](n PT) ast.Expression {
	if n == nil {
		return nil
	}
	return n
}

func varOrNil[T any, PT interface {
	*T
	ast.VariableExpressionNode
}](n PT) ast.VariableExpressionNode {
	if n == nil {
		return nil
	}
	return n
}

// parseBlockStatement parses `LBRACE statement* RBRACE`. Mirrors TS
// AstBuilder.visitBlockStatement.
func (p *Parser) parseBlockStatement() *ast.BlockStatement {
	startTok := p.ts.LT(1)
	p.ts.Consume() // LBRACE
	stmts := []ast.Statement{}
	// Exit on LBRACK too — a stray script-header inside a block is
	// malformed; without this guard, syncToStatement halts on LBRACK
	// (a sync boundary) without consuming it, and the loop would spin.
	for p.ts.LA(1) != lexer.RBRACE && p.ts.LA(1) != lexer.EOF && p.ts.LA(1) != lexer.LBRACK {
		start := p.ts.Index()
		st := p.parseStatement()
		if st == nil {
			p.syncToStatement(start)
			continue
		}
		stmts = append(stmts, st)
	}
	closeTok, ok := p.consumeIf(lexer.RBRACE)
	if !ok {
		p.reportError(p.ts.LT(1), "expected RBRACE to close block but found %s", p.ts.LA(1))
		return nil
	}
	return &ast.BlockStatement{
		SrcLoc:     spanOf(startTok, &closeTok),
		Statements: stmts,
	}
}

// parseEmptyStatement parses a bare `;`.
func (p *Parser) parseEmptyStatement() *ast.EmptyStatement {
	tok := p.consume() // SEMICOLON
	return &ast.EmptyStatement{SrcLoc: tok.Source}
}

// parseReturnStatement parses `RETURN (LPAREN expressionList? RPAREN)? SEMICOLON`.
// Bare `return;` and `return();` both yield zero-length Expressions.
func (p *Parser) parseReturnStatement() *ast.ReturnStatement {
	startTok := p.ts.LT(1)
	p.ts.Consume() // RETURN
	var exprs []ast.Expression
	if _, ok := p.consumeIf(lexer.LPAREN); ok {
		exprs = p.parseArgumentList()
		if exprs == nil {
			return nil
		}
		if _, ok := p.consumeIf(lexer.RPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close return list but found %s", p.ts.LA(1))
			return nil
		}
	} else {
		exprs = []ast.Expression{}
	}
	semiTok, ok := p.consumeIf(lexer.SEMICOLON)
	if !ok {
		p.reportError(p.ts.LT(1), "expected SEMICOLON after return but found %s", p.ts.LA(1))
		return nil
	}
	return &ast.ReturnStatement{
		SrcLoc:      spanOf(startTok, &semiTok),
		Expressions: exprs,
	}
}

// parseIfStatement parses `IF LPAREN condition RPAREN statement (ELSE statement)?`.
func (p *Parser) parseIfStatement() *ast.IfStatement {
	startTok := p.ts.LT(1)
	p.ts.Consume() // IF
	if _, ok := p.consumeIf(lexer.LPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected LPAREN after if but found %s", p.ts.LA(1))
		return nil
	}
	cond := p.parseCondition()
	if cond == nil {
		return nil
	}
	if _, ok := p.consumeIf(lexer.RPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN after if-condition but found %s", p.ts.LA(1))
		return nil
	}
	thenStmt := p.parseStatement()
	if thenStmt == nil {
		return nil
	}
	var elseStmt ast.Statement
	if _, ok := p.consumeIf(lexer.ELSE); ok {
		elseStmt = p.parseStatement()
		if elseStmt == nil {
			return nil
		}
	}
	endLoc := thenStmt.Source()
	if elseStmt != nil {
		endLoc = elseStmt.Source()
	}
	return &ast.IfStatement{
		SrcLoc: lexer.NodeSourceLocation{
			Name:      startTok.Source.Name,
			Line:      startTok.Source.Line,
			Column:    startTok.Source.Column,
			EndLine:   endLoc.EndLine,
			EndColumn: endLoc.EndColumn,
		},
		Condition:     cond,
		ThenStatement: thenStmt,
		ElseStatement: elseStmt,
	}
}

// parseWhileStatement parses `WHILE LPAREN condition RPAREN statement`.
func (p *Parser) parseWhileStatement() *ast.WhileStatement {
	startTok := p.ts.LT(1)
	p.ts.Consume() // WHILE
	if _, ok := p.consumeIf(lexer.LPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected LPAREN after while but found %s", p.ts.LA(1))
		return nil
	}
	cond := p.parseCondition()
	if cond == nil {
		return nil
	}
	if _, ok := p.consumeIf(lexer.RPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN after while-condition but found %s", p.ts.LA(1))
		return nil
	}
	body := p.parseStatement()
	if body == nil {
		return nil
	}
	return &ast.WhileStatement{
		SrcLoc: lexer.NodeSourceLocation{
			Name:      startTok.Source.Name,
			Line:      startTok.Source.Line,
			Column:    startTok.Source.Column,
			EndLine:   body.Source().EndLine,
			EndColumn: body.Source().EndColumn,
		},
		Condition:     cond,
		ThenStatement: body,
	}
}

// parseArgumentList parses the `expressionList?` of an argument list, up to
// its RPAREN (not consumed): none, or `expression (COMMA expression)*`.
func (p *Parser) parseArgumentList() []ast.Expression {
	if p.ts.LA(1) == lexer.RPAREN {
		return []ast.Expression{}
	}
	return p.parseExpressionList()
}

// parseExpressionList parses `expression (COMMA expression)*`.
func (p *Parser) parseExpressionList() []ast.Expression {
	out := []ast.Expression{}
	first := p.parseExpression()
	if first == nil {
		return nil
	}
	out = append(out, first)
	for p.ts.LA(1) == lexer.COMMA {
		p.ts.Consume()
		nxt := p.parseExpression()
		if nxt == nil {
			return nil
		}
		out = append(out, nxt)
	}
	return out
}

// parseSwitchStatement parses `SWITCH_TYPE parenthesis LBRACE switchCase* RBRACE`.
// Mirrors TS AstBuilder.visitSwitchStatement.
// parseSwitchOrExprStatement decides what a statement starting with
// `switch_…` is. The token is an identifier as well (RuneScriptParser.g4,
// `identifier`), so besides `SWITCH_TYPE parenthesis LBRACE …` the statement
// can be an expression statement: `switch_int;`, `switch_int(1);`. The
// reference's parser reads ahead until only one fits, and so does this: the
// reading that gets further is taken — `switch_obj (coins) ;` is a call,
// `switch_component ()last_com {` a call with its `;` missing at `last_com`.
// Where both end at one token, no alternative is viable there.
func (p *Parser) parseSwitchOrExprStatement() ast.Statement {
	asSwitch, switchAt := p.try(func() bool {
		_, _, ok := p.parseSwitchHead()
		return ok
	})
	if asSwitch {
		return stmtOrNil(p.parseSwitchStatement())
	}
	asExpr, exprAt := p.try(func() bool { return p.parseAssignOrExprStatement() != nil })
	switch {
	case asExpr || exprAt > switchAt:
		return p.parseAssignOrExprStatement()
	case exprAt == switchAt:
		tok := p.ts.TokenAt(switchAt)
		p.reportNoViable(tok, "expected a switch or an expression statement but found %s", tok.Type)
		return nil
	}
	return stmtOrNil(p.parseSwitchStatement())
}

// parseSwitchHead parses `SWITCH_TYPE LPAREN expression RPAREN LBRACE`.
func (p *Parser) parseSwitchHead() (typeToken lexer.Token, cond ast.Expression, ok bool) {
	typeToken = p.consume() // SWITCH_TYPE
	if _, ok := p.consumeIf(lexer.LPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected LPAREN after switch type but found %s", p.ts.LA(1))
		return typeToken, nil, false
	}
	cond = p.parseExpression()
	if cond == nil {
		return typeToken, nil, false
	}
	if _, ok := p.consumeIf(lexer.RPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN after switch condition but found %s", p.ts.LA(1))
		return typeToken, nil, false
	}
	if _, ok := p.consumeIf(lexer.LBRACE); !ok {
		p.reportError(p.ts.LT(1), "expected LBRACE to open switch body but found %s", p.ts.LA(1))
		return typeToken, nil, false
	}
	return typeToken, cond, true
}

func (p *Parser) parseSwitchStatement() *ast.SwitchStatement {
	startTok := p.ts.LT(1)
	typeToken, cond, ok := p.parseSwitchHead()
	if !ok {
		return nil
	}
	cases := []*ast.SwitchCase{}
	for p.ts.LA(1) == lexer.CASE {
		c := p.parseSwitchCase()
		if c == nil {
			return nil
		}
		cases = append(cases, c)
	}
	closeTok, ok := p.consumeIf(lexer.RBRACE)
	if !ok {
		p.reportError(p.ts.LT(1), "expected RBRACE to close switch body but found %s", p.ts.LA(1))
		return nil
	}
	return &ast.SwitchStatement{
		SrcLoc:    spanOf(startTok, &closeTok),
		TypeToken: &ast.Token{SrcLoc: typeToken.Source, Text: typeToken.Text},
		Condition: cond,
		Cases:     cases,
	}
}

// parseSwitchCase parses `CASE (DEFAULT | expressionList) COLON statement*`.
// Mirrors TS AstBuilder.visitSwitchCase. DEFAULT keyword → empty Keys
// slice (parity with TS SwitchCase.isDefault: keys.length === 0).
func (p *Parser) parseSwitchCase() *ast.SwitchCase {
	startTok := p.ts.LT(1)
	p.ts.Consume() // CASE
	var keys []ast.Expression
	// `CASE (DEFAULT | expressionList) COLON`: `default` is an identifier
	// as well, so it is the default case only where the COLON follows;
	// `case default(1) :` and `case default, 1 :` are keys.
	if p.ts.LA(1) == lexer.DEFAULT && p.ts.LA(2) == lexer.COLON {
		p.ts.Consume()
		keys = []ast.Expression{}
	} else if la2 := p.ts.LA(2); p.ts.LA(1) == lexer.DEFAULT && la2 != lexer.LPAREN && la2 != lexer.MUL && la2 != lexer.COMMA {
		// neither the default case nor a key that starts with the name
		// `default` goes on with this token: no viable alternative
		p.reportNoViable(p.ts.LT(2), "expected COLON after case keys but found %s", la2)
		return nil
	} else {
		keys = p.parseExpressionList()
		if keys == nil {
			return nil
		}
	}
	if _, ok := p.consumeIf(lexer.COLON); !ok {
		p.reportError(p.ts.LT(1), "expected COLON after case keys but found %s", p.ts.LA(1))
		return nil
	}
	stmts := []ast.Statement{}
	// Exit on LBRACK too, as parseBlockStatement does: a script header
	// inside a case means the switch was never closed, and the enclosing
	// parseSwitchStatement reports the missing RBRACE.
	for p.ts.LA(1) != lexer.CASE && p.ts.LA(1) != lexer.RBRACE && p.ts.LA(1) != lexer.EOF && p.ts.LA(1) != lexer.LBRACK {
		start := p.ts.Index()
		st := p.parseStatement()
		if st == nil {
			p.syncToStatement(start)
			continue
		}
		stmts = append(stmts, st)
	}
	// Span end: prefer the last consumed sub-node (TS uses ctx.stop —
	// the last token within the SwitchCase rule body). Fall back to the
	// lookahead for empty default cases where no statements/keys were
	// consumed.
	var endLine, endCol int
	if len(stmts) > 0 {
		last := stmts[len(stmts)-1].Source()
		endLine, endCol = last.EndLine, last.EndColumn
	} else if len(keys) > 0 {
		last := keys[len(keys)-1].Source()
		endLine, endCol = last.EndLine, last.EndColumn
	} else {
		endTok := p.ts.LT(1)
		endLine, endCol = endTok.Source.EndLine, endTok.Source.EndColumn
	}
	return &ast.SwitchCase{
		SrcLoc: lexer.NodeSourceLocation{
			Name:      startTok.Source.Name,
			Line:      startTok.Source.Line,
			Column:    startTok.Source.Column,
			EndLine:   endLine,
			EndColumn: endCol,
		},
		Keys:       keys,
		Statements: stmts,
	}
}

// parseDeclOrArrayDecl handles both:
//
//	declarationStatement      : DEF_TYPE DOLLAR advancedIdentifier (EQ expression)? SEMICOLON
//	arrayDeclarationStatement : DEF_TYPE DOLLAR advancedIdentifier parenthesis SEMICOLON
//
// Dispatch happens after consuming `DEF_TYPE DOLLAR advancedIdentifier`:
// LA(1) == LPAREN → array; LA(1) == EQ → decl-with-init; LA(1) == SEMICOLON → decl-no-init.
func (p *Parser) parseDeclOrArrayDecl() ast.Statement {
	startTok := p.ts.LT(1)
	typeToken := p.consume() // DEF_TYPE
	// The reference's parser is still choosing between a declaration, an
	// array declaration and an expression statement here: a token none of
	// them can go on with is "no viable alternative".
	if _, ok := p.consumeIf(lexer.DOLLAR); !ok {
		p.reportNoViable(p.ts.LT(1), "expected DOLLAR after type %q but found %s", typeToken.Text, p.ts.LA(1))
		return nil
	}
	if !isAdvancedIdentifierStart(p.ts.LA(1)) {
		p.reportNoViable(p.ts.LT(1), "expected (advanced) identifier but found %s", p.ts.LA(1))
		return nil
	}
	name := p.parseAdvancedIdentifier()
	switch p.ts.LA(1) {
	case lexer.LPAREN:
		p.ts.Consume() // LPAREN
		size := p.parseExpression()
		if size == nil {
			return nil
		}
		if _, ok := p.consumeIf(lexer.RPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN after array size but found %s", p.ts.LA(1))
			return nil
		}
		semiTok, ok := p.consumeIf(lexer.SEMICOLON)
		if !ok {
			p.reportError(p.ts.LT(1), "expected SEMICOLON after array declaration but found %s", p.ts.LA(1))
			return nil
		}
		return &ast.ArrayDeclarationStatement{
			SrcLoc:      spanOf(startTok, &semiTok),
			TypeToken:   &ast.Token{SrcLoc: typeToken.Source, Text: typeToken.Text},
			Name:        name,
			Initializer: size,
		}
	case lexer.EQ:
		p.ts.Consume() // EQ
		init := p.parseExpression()
		if init == nil {
			return nil
		}
		semiTok, ok := p.consumeIf(lexer.SEMICOLON)
		if !ok {
			p.reportError(p.ts.LT(1), "expected SEMICOLON after declaration initializer but found %s", p.ts.LA(1))
			return nil
		}
		return &ast.DeclarationStatement{
			SrcLoc:      spanOf(startTok, &semiTok),
			TypeToken:   &ast.Token{SrcLoc: typeToken.Source, Text: typeToken.Text},
			Name:        name,
			Initializer: init,
		}
	case lexer.SEMICOLON:
		semiTok := p.consume()
		return &ast.DeclarationStatement{
			SrcLoc:      spanOf(startTok, &semiTok),
			TypeToken:   &ast.Token{SrcLoc: typeToken.Source, Text: typeToken.Text},
			Name:        name,
			Initializer: nil,
		}
	}
	p.reportNoViable(p.ts.LT(1), "expected LPAREN/EQ/SEMICOLON after declaration name but found %s", p.ts.LA(1))
	return nil
}

// parseAssignOrExprStatement parses an assignment or an expression
// statement.
//
// A statement that starts with a variable (`$x`, `$x(…)`, `%x`, `.%x`) is an
// assignment as soon as a COMMA or an EQ follows the variable — nothing else
// can go on that way — and from there it is held to
// `assignableVariable (COMMA assignableVariable)* EQ expressionList SEMICOLON`:
// `$a, $b $ $c = 1;` has its `=` missing at the third `$`, `$a, b = 1;` wants
// a variable at `b`. (goscape tried the whole variable list first and, when
// no `=` came after it, went back to an expression statement, whose error is
// at the first comma.) A variable followed by something else is an expression
// statement if a SEMICOLON follows, and no viable alternative if not.
func (p *Parser) parseAssignOrExprStatement() ast.Statement {
	startTok := p.ts.LT(1)
	la := p.ts.LA(1)
	if la == lexer.DOLLAR || la == lexer.MOD || la == lexer.DOTMOD {
		// The variable — with its index, if it has one — is read while the
		// reference's parser has not yet settled on an assignment or an
		// expression statement: an error inside it is where the last
		// alternative ends, and no viable alternative (`$a(b * 0) = 1;`: at
		// the `0`, the star call `b*(…)` having got that far).
		if ok, at := p.try(func() bool { return p.tryParseAssignableVariable() != nil }); !ok {
			tok := p.ts.TokenAt(at)
			p.reportNoViable(tok, "expected a variable but found %s", tok.Type)
			return nil
		}
		first := p.tryParseAssignableVariable()
		if first == nil {
			return nil
		}
		switch p.ts.LA(1) {
		case lexer.COMMA, lexer.EQ:
			vars := []ast.VariableExpressionNode{first}
			for p.ts.LA(1) == lexer.COMMA {
				p.ts.Consume()
				if la := p.ts.LA(1); la != lexer.DOLLAR && la != lexer.MOD && la != lexer.DOTMOD {
					p.reportError(p.ts.LT(1), "expected a variable after COMMA in assignment but found %s", la)
					return nil
				}
				nxt := p.tryParseAssignableVariable()
				if nxt == nil {
					return nil
				}
				vars = append(vars, nxt)
			}
			if _, ok := p.consumeIf(lexer.EQ); !ok {
				p.reportError(p.ts.LT(1), "expected EQ after the variables of an assignment but found %s", p.ts.LA(1))
				return nil
			}
			exprs := p.parseExpressionList()
			if exprs == nil {
				return nil
			}
			semiTok, ok := p.consumeIf(lexer.SEMICOLON)
			if !ok {
				p.reportError(p.ts.LT(1), "expected SEMICOLON after assignment but found %s", p.ts.LA(1))
				return nil
			}
			return &ast.AssignmentStatement{
				SrcLoc:      spanOf(startTok, &semiTok),
				Vars:        vars,
				Expressions: exprs,
			}
		case lexer.SEMICOLON:
			semiTok := p.consume()
			return &ast.ExpressionStatement{
				SrcLoc:     spanOf(startTok, &semiTok),
				Expression: first.(ast.Expression),
			}
		}
		p.reportNoViable(p.ts.LT(1), "expected SEMICOLON after expression but found %s", p.ts.LA(1))
		return nil
	}
	expr := p.parseExpression()
	if expr == nil {
		return nil
	}
	semiTok, ok := p.consumeIf(lexer.SEMICOLON)
	if !ok {
		p.reportError(p.ts.LT(1), "expected SEMICOLON after expression but found %s", p.ts.LA(1))
		return nil
	}
	return &ast.ExpressionStatement{
		SrcLoc:     spanOf(startTok, &semiTok),
		Expression: expr,
	}
}

// tryParseAssignableVariable parses one of:
//
//	localVariable      : DOLLAR advancedIdentifier
//	localArrayVariable : DOLLAR advancedIdentifier parenthesis
//	gameVariable       : (MOD | DOTMOD) advancedIdentifier
//
// Returns nil if LA(1) doesn't match.
func (p *Parser) tryParseAssignableVariable() ast.VariableExpressionNode {
	switch p.ts.LA(1) {
	case lexer.DOLLAR:
		return varOrNil(p.parseLocalVariableOrArray())
	case lexer.MOD, lexer.DOTMOD:
		return varOrNil(p.parseGameVariable())
	}
	return nil
}
