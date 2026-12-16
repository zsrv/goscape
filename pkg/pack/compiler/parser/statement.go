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
		// `switch_x` and `def_x` are tokens of the grammar's `identifier`
		// rule too. A switch statement is `SWITCH_TYPE ( expression ) {` and
		// a declaration `DEF_TYPE $`; anything else that starts with one of
		// them is an expression statement — the name of a symbol or of a
		// command: `switch_int;`, `switch_int(1);`, `def_obj(1, 2);`. RUN
		// (testdata/vectors245.2 r-idcall-*): "'def_obj' cannot be resolved to
		// a command." goscape reported a syntax error at the second token.
		if p.switchAhead() {
			return stmtOrNil(p.parseSwitchStatement())
		}
	case lexer.DEF_TYPE:
		if p.ts.LA(2) == lexer.DOLLAR {
			return p.parseDeclOrArrayDecl()
		}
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
		exprs = p.parseExpressionList()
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

// parseExpressionList parses `expression (COMMA expression)*`. Returns
// non-nil possibly-empty slice. Returns empty slice if LA(1) is RPAREN.
func (p *Parser) parseExpressionList() []ast.Expression {
	out := []ast.Expression{}
	if p.ts.LA(1) == lexer.RPAREN {
		return out
	}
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

// switchParenthesis returns how far the parentheses that open at open, after a
// `switch_x`, can be a switch's condition as well as a call's arguments: to
// the `)` that closes them — parenthesis is true then — or to the token that
// makes them a call's, a `)` with nothing before it or a `,`.
func (p *Parser) switchParenthesis(open *lexer.Token) (to int, parenthesis bool) {
	end := p.ts.MatchingParen(open)
	tok := p.ts.After(open)
	if tok.Index >= end {
		return tok.Index, false
	}
	for depth := 0; tok.Index < end; tok = p.ts.After(tok) {
		switch tok.Type {
		case lexer.LPAREN:
			depth++
		case lexer.RPAREN:
			depth--
		case lexer.COMMA:
			if depth == 0 {
				return tok.Index, false
			}
		}
	}
	return end, p.ts.TokenAt(end).Type == lexer.RPAREN
}

// parseSwitchStatement parses `SWITCH_TYPE parenthesis LBRACE switchCase* RBRACE`.
// Mirrors TS AstBuilder.visitSwitchStatement.
func (p *Parser) parseSwitchStatement() *ast.SwitchStatement {
	startTok := p.ts.LT(1)
	typeToken := p.consume() // SWITCH_TYPE
	if _, ok := p.consumeIf(lexer.LPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected LPAREN after switch type but found %s", p.ts.LA(1))
		return nil
	}
	// a switch or a call of a command named `switch_x`: undecided up to the `)`
	p.undecided++
	cond := p.parseExpression()
	if cond == nil {
		p.undecided--
		return nil
	}
	if _, ok := p.consumeIf(lexer.RPAREN); !ok {
		p.reportError(p.ts.LT(1), "expected RPAREN after switch condition but found %s", p.ts.LA(1))
		p.undecided--
		return nil
	}
	p.undecided--
	if _, ok := p.consumeIf(lexer.LBRACE); !ok {
		p.reportError(p.ts.LT(1), "expected LBRACE to open switch body but found %s", p.ts.LA(1))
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
	// `default` is a token of the grammar's `identifier` rule too: `case
	// default :` is the default case, and `case default(1) :`, `case
	// default*(1)(2), $x :` are keys that begin with a name `default`. RUN
	// (testdata/vectors245.2 r-casedef-*): `case default (⏎loc_anim(x);` is a
	// call whose `)` is missing at the `;`. After `case default` anything
	// else is "no viable alternative" at that token. goscape took every
	// `case default` for the default case.
	switch la2 := p.ts.LA(2); {
	case p.ts.LA(1) == lexer.DEFAULT && la2 == lexer.COLON:
		p.ts.Consume()
		keys = []ast.Expression{}
	case p.ts.LA(1) == lexer.DEFAULT && la2 != lexer.LPAREN && la2 != lexer.MUL && la2 != lexer.COMMA:
		p.deciding++
		p.reportError(p.ts.LT(2), "expected COLON after case keys but found %s", la2)
		p.deciding--
		return nil
	default:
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
	p.listAfter = p.ts.Before(p.ts.LT(1)).Index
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
	if _, ok := p.consumeIf(lexer.DOLLAR); !ok {
		p.reportError(p.ts.LT(1), "expected DOLLAR after type %q but found %s", typeToken.Text, p.ts.LA(1))
		return nil
	}
	// `def_x $` is the beginning of a declaration and of an array
	// declaration, and the jar's parser is still telling the two apart at
	// the name: a token that is no name there is "no viable alternative",
	// as the token after the name is (noViableFormats). RUN
	// (testdata/vectors245.2 r-declnv-*): `def_int $<= 1;` with a `?` three
	// lines below reports the `?` first.
	p.deciding++
	name := p.parseAdvancedIdentifier()
	p.deciding--
	if name == nil {
		return nil
	}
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
	p.reportError(p.ts.LT(1), "expected LPAREN/EQ/SEMICOLON after declaration name but found %s", p.ts.LA(1))
	return nil
}

// parseAssignOrExprStatement disambiguates between:
//
//	assignmentStatement : assignableVariableList EQ expressionList SEMICOLON
//	expressionStatement : expression SEMICOLON
//
// Both can start with a $local, %game, or .%game variable. The parser
// marks the current position, attempts to parse an assignable-variable
// list with errors suppressed, and if LA(1) lands on EQ it's an
// assignment — otherwise it rewinds and parses as an expression statement.
func (p *Parser) parseAssignOrExprStatement() ast.Statement {
	startTok := p.ts.LT(1)

	la := p.ts.LA(1)
	if la == lexer.DOLLAR || la == lexer.MOD || la == lexer.DOTMOD {
		// A statement that begins with a variable is an assignment as soon
		// as a `,` or a `=` follows the variable: an expression statement
		// has neither there, so the jar's parser is in assignmentStatement
		// from then on and reports what is wrong with the rest where it
		// finds it — a second variable that is none, a missing `=` (RUN:
		// testdata/vectors245.2 r-asg-*; `%a, x = 1;` is a syntax error at the
		// `x`, `$a, $b;` at the `;`). goscape tried the whole `variables =`
		// first and, when that failed, read an expression statement and
		// reported the first `,`.
		mark := p.ts.Mark()
		suppressed := p.suppressErrorsBegin()
		first := p.tryParseAssignableVariable()
		p.suppressErrorsEnd(suppressed)
		committed := first != nil && (p.ts.LA(1) == lexer.COMMA || p.ts.LA(1) == lexer.EQ)
		p.ts.Rewind(mark)
		if committed {
			vars := []ast.VariableExpressionNode{}
			for {
				if la := p.ts.LA(1); la != lexer.DOLLAR && la != lexer.MOD && la != lexer.DOTMOD {
					p.reportError(p.ts.LT(1), "expected a variable to assign to but found %s", p.ts.LA(1))
					return nil
				}
				// the first variable, with its index, is read before the
				// jar's parser knows the statement for an assignment
				if len(vars) == 0 {
					p.undecided++
				}
				v := p.tryParseAssignableVariable()
				if len(vars) == 0 {
					p.undecided--
				}
				if v == nil {
					return nil
				}
				vars = append(vars, v)
				if _, more := p.consumeIf(lexer.COMMA); !more {
					break
				}
			}
			if p.ts.LA(1) != lexer.EQ {
				p.reportError(p.ts.LT(1), "expected EQ after the assigned variables but found %s", p.ts.LA(1))
				return nil
			}
			p.ts.Consume() // EQ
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
		}
		// Not an assignment — rewind and fall through.
		p.ts.Rewind(mark)
	}

	// A statement that begins with a variable, `def_x` or `switch_x` and
	// turns out to be none of an assignment, a declaration, a switch: the
	// jar's parser was still choosing between them and the expression
	// statement when it failed — "no viable alternative" (see flushErrors).
	//
	// A name is told from a declaration or a switch by what follows it: a `*`,
	// or a `(` after `def_x`, is the expression's alone, and so is a `switch_x
	// (` list that is empty or has a second argument — from there on the error
	// is the expression statement's own. RUN (testdata/vectors245.2
	// r-hashord-*): `def_int * } #`, `switch_int () $y #` report the `*` and
	// the `$` before the `#`, `def_int } #` and `switch_int (1) $y #` after it.
	undecided := func(open *lexer.Token, to int) func() {
		oldFrom, oldTo := p.undecidedFrom, p.undecidedTo
		p.undecidedFrom, p.undecidedTo = open.Index, to
		return func() { p.undecidedFrom, p.undecidedTo = oldFrom, oldTo }
	}
	switch la {
	case lexer.DOLLAR, lexer.MOD, lexer.DOTMOD:
		p.deciding++
		defer func() { p.deciding-- }()
		// inside the parentheses of `switch_x (…)` and of `$x(…)` both
		// readings of the statement are still open (inUndecidedPart)
		if la == lexer.DOLLAR && p.ts.LA(3) == lexer.LPAREN {
			defer undecided(p.ts.LT(3), p.ts.MatchingParen(p.ts.LT(3)))()
		}
	case lexer.DEF_TYPE, lexer.SWITCH_TYPE:
		next := p.ts.LT(2)
		switch {
		case la == lexer.SWITCH_TYPE && next.Type == lexer.LPAREN:
			to, parenthesis := p.switchParenthesis(next)
			defer undecided(next, to)()
			if parenthesis {
				p.headerOpen = append(p.headerOpen, p.ts.After(p.ts.TokenAt(to)).Index)
			}
		case next.Type != lexer.MUL && next.Type != lexer.LPAREN:
			p.headerOpen = append(p.headerOpen, next.Index)
		}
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

// tryParseAssignableVariableList attempts to parse
// `assignableVariable (COMMA assignableVariable)*` without reporting
// any errors. Returns nil if the prefix doesn't match an assignable
// variable shape.
func (p *Parser) tryParseAssignableVariableList() []ast.VariableExpressionNode {
	out := []ast.VariableExpressionNode{}
	suppressed := p.suppressErrorsBegin()
	defer p.suppressErrorsEnd(suppressed)

	first := p.tryParseAssignableVariable()
	if first == nil {
		return nil
	}
	out = append(out, first)
	for p.ts.LA(1) == lexer.COMMA {
		p.ts.Consume()
		nxt := p.tryParseAssignableVariable()
		if nxt == nil {
			return nil
		}
		out = append(out, nxt)
	}
	return out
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

// suppressedState saves listener+numErrors for backtracking.
type suppressedState struct {
	listeners []lexer.ErrorListener
	numErrors int
}

// suppressErrorsBegin replaces listeners with nil and snapshots
// numErrors so backtracking attempts can be silently undone.
func (p *Parser) suppressErrorsBegin() suppressedState {
	prev := suppressedState{listeners: p.listeners, numErrors: p.numErrors}
	p.listeners = nil
	p.quiet++
	return prev
}

// suppressErrorsEnd restores the previous listener + numErrors state.
func (p *Parser) suppressErrorsEnd(prev suppressedState) {
	p.listeners = prev.listeners
	p.numErrors = prev.numErrors
	p.quiet--
}

// switchAhead reports whether the SWITCH_TYPE at LA(1) begins a switch
// statement: `( expression )` and then `{`. When what follows is no
// parenthesised expression at all, or is one and neither `{` nor anything an
// expression statement could go on with, the switch statement reports the
// error (both readings end at the same token).
func (p *Parser) switchAhead() bool {
	if p.ts.LA(2) != lexer.LPAREN {
		// `switch_x;` and `switch_x*(…)(…)` are expressions
		return p.ts.LA(2) != lexer.SEMICOLON && p.ts.LA(2) != lexer.MUL
	}
	brace := false
	fail := p.speculate(func() {
		p.ts.Consume() // SWITCH_TYPE
		p.ts.Consume() // LPAREN
		if p.parseExpression() == nil {
			return
		}
		if _, ok := p.consumeIf(lexer.RPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN after switch condition but found %s", p.ts.LA(1))
			return
		}
		brace = p.ts.LA(1) == lexer.LBRACE
	})
	return fail < 0 && brace
}
