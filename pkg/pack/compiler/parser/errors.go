package parser

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// A syntaxError is one error of the lexer or of the parser, held until the
// parse is over (see flushErrors).
type syntaxError struct {
	line, column int
	msg          string
	parser       bool
	// noViable: a parser error of the kind the jar reports as "no viable
	// alternative"; tok: the index of the token a parser error is at.
	noViable bool
	tok      int
	// unwanted: the token cannot begin the next round of a list — of
	// statements, scripts, a switch's cases — where the list may be over
	unwanted bool
	// readTo: the last token the jar's parser had looked at before it
	// reported a mismatch at tok, where that is further than the token
	// after tok (0: no further)
	readTo int
}

// lexerErrors is the lexer's listener: the parser collects the lexer's
// errors with its own.
type lexerErrors struct{ p *Parser }

func (l lexerErrors) SyntaxError(_ string, line, column int, msg string) {
	l.p.errors = append(l.p.errors, syntaxError{line: line, column: column, msg: msg})
}

// noViableFormats: the errors that are always of the "no viable alternative"
// kind — every alternative of a statement that began well has failed.
var noViableFormats = map[string]bool{
	"expected LPAREN/EQ/SEMICOLON after declaration name but found %s": true,
	"expected LPAREN after switch type but found %s":                   true,
}

// reportError records a syntax error at tok and bumps numErrors. Inside a
// speculative or suppressed parse only the place of the first one is kept.
//
// One position is the jar's own. A `*` right after a name is, to the jar's
// parser, the beginning of a star call `name*(…)(…)` for as long as that
// reading goes on. Where goscape has no use for the `*` (outside a calc) the
// jar's first error is where the star call ends — the token after the `*`
// when no `(` follows it, else the token at which `(list)(list)` breaks off
// — in two cases:
//
//   - the name is also a literal (a hex number, a coord, true / false, null):
//     the literal and the bare name are two readings ANTLR cannot tell
//     apart, its full prediction is left with the star call alone, and the
//     call's own mismatch is the error (`if (0x10 * 5)`: "missing '(' at
//     '5'") — unless every reading fails at one token: `mes(true*)` is the
//     literal and an extra `*` (literalStarCall);
//   - the parser has not yet told what it is reading (inUndecidedPart):
//     inside a `(` group of a condition before any operator of a condition,
//     inside `switch_x (`, inside the index of a statement's first variable. The prediction follows every alternative and
//     fails where the last of them does — "no viable alternative" at the end
//     of the star call (`if ((foo* = 1))`: at the `=`).
//
// Elsewhere the name alone is the reading ANTLR falls back on, and the `*`
// is the error (`def_int $x = foo*;`), as before. RUN: testdata/vectors245.2
// r-syn-*, and the star vectors n-star-*, o-star-* for the fallback.
func (p *Parser) reportError(tok *lexer.Token, format string, args ...any) {
	if p.specDepth > 0 && p.specFail < 0 {
		p.specFail = p.ts.Index()
		p.specFailTok = tok.Index
	}
	p.numErrors++
	if p.specDepth > 0 || p.quiet > 0 {
		return
	}
	noViable := noViableFormats[format] || p.deciding > 0 || p.inUndecidedPart(tok) || slices.Contains(p.headerOpen, tok.Index) ||
		p.followsLiteralName(tok)
	readTo := 0
	if tok.Type == lexer.MUL {
		undecided := p.inUndecidedPart(tok)
		if end, literal, ok := p.starCallEnd(tok); ok && (literal || undecided) {
			tok, noViable = p.ts.TokenAt(end), undecided || !literal
		} else if ok {
			// the `*` is the error, but the jar's parser had read the star
			// call as far as it goes before it fell back on the name, and
			// its lexer with it: a lexer error up to there is reported
			// first. RUN (testdata/vectors245.2 r-starlex-*):
			// `mes(foo *(1 ? 2));` reports the `?`, then the `*`.
			readTo = end
		}
	}
	p.errors = append(p.errors, syntaxError{
		line: tok.Source.Line, column: tok.Source.Column, msg: fmt.Sprintf(format, args...),
		parser: true, noViable: noViable, tok: tok.Index, readTo: readTo, unwanted: p.atListRound(tok),
	})
}

// atListRound reports whether tok stands where a round of a list of
// statements, scripts or cases is over and the next one may begin: after a
// finished statement, or where a script or a case may end without one. Not
// the start of the file: no round is over there.
func (p *Parser) atListRound(tok *lexer.Token) bool {
	prev := p.ts.Before(tok)
	return prev != nil && (prev.Type == lexer.SEMICOLON || prev.Type == lexer.RBRACE || p.listAfter > 0 && prev.Index == p.listAfter)
}

// followsLiteralName reports whether tok comes right after a hex number, a
// coord, true / false or null that was read as an expression, and is a token
// that may follow an expression somewhere in the grammar. An error at such a
// token is "no viable alternative" in the jar: the literal and the bare name
// are two alternatives its first, context-free pass cannot tell apart while
// the input goes on in some context, so it starts again with the context —
// and there none goes on. After a token that follows an expression nowhere
// (a name, a `$`, a `{`) the pass fails at once, falls back on the literal,
// and the error is the plain mismatch it is after any other expression. RUN
// (testdata/vectors245.2 r-litnv-*), each with a `?` three lines below:
// `mes(null = 1);`, `mes(true < 1);`, `mes(null;` report the `?` first;
// `mes(null 1);`, `mes(null $x);`, `mes(foo = 1);`, `mes(1 = 1);` their own
// token.
func (p *Parser) followsLiteralName(tok *lexer.Token) bool {
	if p.afterLiteralName == 0 || tok.Index != p.afterLiteralName {
		return false
	}
	switch tok.Type {
	case lexer.RPAREN, lexer.COMMA, lexer.SEMICOLON, lexer.COLON, lexer.RBRACE,
		lexer.EQ, lexer.EXCL, lexer.LT, lexer.GT, lexer.LTE, lexer.GTE, lexer.AND, lexer.OR,
		lexer.DIV, lexer.MOD, lexer.PLUS, lexer.MINUS:
		return true
	}
	return false
}

// reportLexical records an error the parser finds in a token the jar's lexer
// would not have made — a char literal with nothing, or more than one
// character, between its quotes. To the jar it is an error of the lexer
// ("token recognition error"), and it takes its place among those: in the
// order of the text, before the parser's first error where the parser had
// read that far (flushErrors).
func (p *Parser) reportLexical(tok *lexer.Token, format string, args ...any) {
	if p.specDepth > 0 || p.quiet > 0 {
		p.reportError(tok, format, args...)
		return
	}
	p.numErrors++
	p.errors = append(p.errors, syntaxError{line: tok.Source.Line, column: tok.Source.Column, msg: fmt.Sprintf(format, args...)})
}

// starCallEnd reads `name * ( list? ) ( list? )` from the name before the
// `*` at mul and returns the index of the token at which that reading fails,
// if it fails after the `*`.
func (p *Parser) starCallEnd(mul *lexer.Token) (end int, literal, ok bool) {
	name := p.ts.Before(mul)
	if name == nil || !isIdentifierStart(name.Type) {
		return 0, false, false
	}
	// `~name`, `@name`, `$name`, `%name`, `^name` are no command's name
	if sigil := p.ts.Before(name); sigil != nil {
		switch sigil.Type {
		case lexer.TILDE, lexer.AT, lexer.DOLLAR, lexer.CARET, lexer.MOD, lexer.DOTMOD:
			return 0, false, false
		}
	}
	mark := p.ts.Mark()
	p.ts.Rewind(name.Index)
	list := func(what string) bool {
		if _, ok := p.consumeIf(lexer.LPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected LPAREN of the star call's "+what+" list but found %s", p.ts.LA(1))
			return false
		}
		if p.ts.LA(1) != lexer.RPAREN && p.parseExpressionList() == nil {
			return false
		}
		if _, ok := p.consumeIf(lexer.RPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN of the star call's "+what+" list but found %s", p.ts.LA(1))
			return false
		}
		return true
	}
	failTok := -1
	p.speculateTok(func() {
		p.ts.Consume() // the name
		p.ts.Consume() // MUL
		if list("first") {
			list("second")
		}
	}, &failTok)
	p.ts.Rewind(mark)
	switch name.Type {
	case lexer.HEX_LITERAL, lexer.COORD_LITERAL, lexer.BOOLEAN_LITERAL, lexer.NULL_LITERAL:
		literal = failTok > mul.Index && p.literalStarCall(mul, failTok)
	}
	return failTok, literal, failTok > mul.Index
}

// literalStarCall reports whether the jar's parser reads `name * …` as a star
// call although the name is a literal too (`null`, `true`, a hex number, a
// coord) and the call fails at the token callFail.
//
// At such a name ANTLR follows three alternatives: the call, and the literal
// and the identifier, which go on with whatever may follow an expression
// anywhere — after `*`, the rest of an arithmetic. Its first, context-free
// pass ends in one of two ways:
//
//   - every alternative fails at one token: it falls back on the literal,
//     and the `*` after it is the error (`mes(true*)`, `mes(null*(1 2))`);
//   - otherwise it starts again with the context, in which a `*` cannot
//     follow the literal, and the call is all that is left — the error is the
//     call's own. That is so when one reading fails before the other
//     (`mes(null * 5 +)`: missing `(` at the `5`; `mes(null*(1 +))`: at the
//     `+`), and when the two readings come to stand inside one and the same
//     construct, which the pass takes for an ambiguity: a `(`, `calc`, a
//     variable, a `~` or `@` call, a string, or a call's arguments inside
//     the first parentheses (`mes(null*((1 2)))`, `mes(null*(calc(1 +)))`:
//     the call's error, inside).
//
// RUN: testdata/vectors245.2 r-litstar-*.
func (p *Parser) literalStarCall(mul *lexer.Token, callFail int) bool {
	operand := -1
	at := p.ts.Mark()
	p.ts.Rewind(mul.Index)
	p.speculateTok(func() {
		p.ts.Consume() // MUL
		if p.parseArithmeticAtom() == nil {
			return
		}
		// after the operand the arithmetic goes on with an operator or ends
		// at a `)`: `mes(null*(1) 2)` fails at the `2` in both readings
		switch p.ts.LA(1) {
		case lexer.MUL, lexer.DIV, lexer.MOD, lexer.PLUS, lexer.MINUS, lexer.AND, lexer.OR, lexer.RPAREN:
		default:
			p.reportError(p.ts.LT(1), "expected an operator or RPAREN after the operand but found %s", p.ts.LA(1))
		}
	}, &operand)
	p.ts.Rewind(at)
	if operand != callFail {
		return true // one reading fails first, or the multiplication does not fail
	}
	// both fail at callFail: an ambiguity before it? Without one, the two
	// readings share no more than `(`, one token and `)`.
	var between []lexer.TokenType
	for t := p.ts.After(mul); t != nil && t.Index < callFail && len(between) < 4; t = p.ts.After(t) {
		between = append(between, t.Type)
	}
	switch len(between) {
	case 0, 1:
		return false
	case 2:
		return opensConstruct(between[1])
	case 3:
		return opensConstruct(between[1]) || between[2] != lexer.RPAREN
	}
	return true
}

// opensConstruct reports whether an expression that begins with t goes on
// after it: a parenthesis, a calc, a variable, a proc or jump call, a string.
func opensConstruct(t lexer.TokenType) bool {
	switch t {
	case lexer.LPAREN, lexer.CALC, lexer.DOLLAR, lexer.MOD, lexer.DOTMOD, lexer.CARET, lexer.TILDE, lexer.AT, lexer.QUOTE_OPEN:
		return true
	}
	return false
}

// flushErrors hands the collected errors to the listeners, in the order the
// jar reports them as far as the parser's first error. The jar lexes on
// demand, so what its lexer reports before the parser's first error depends
// on how far the parser had read by then:
//
//   - before it reports a mismatch (a missing or an extra token) its error
//     strategy looks at the token after (singleTokenDeletion reads LA(2)):
//     the lexer's errors up to that token come first;
//   - not so for a token that cannot begin the next round of a list, where
//     the list's loop finds it (sync's reportUnwantedToken, "extraneous input
//     '}' expecting {<EOF>, '['"): only the lexer's errors up to the token
//     itself come first (atListRound). RUN (testdata/vectors245.2
//     r-hashord-*): `x; } #`, `[proc,t]() } #` report the `}`, then the `#`;
//   - to word "no viable alternative at input '…'" it asks the token stream
//     for the text, and BufferedTokenStream.getText fills the stream to the
//     end of the file first: ALL the lexer's errors come first.
//
// RUN (testdata/vectors245.2 r-syn-*): `def_int $v "= null;⏎mes("a⏎b");` — a
// declaration with a string where `=` or `;` should be — is reported as the
// two line ends inside the strings (2:21, 3:7) and then the `"` (2:12); `$x =
// (1)"abc"; mes("a⏎b");` as the `"` (missing `;`) and then the line end.
// What follows the parser's first error is in source order — the jar's
// parser goes on in its own way after an error, and nothing is held to it.
func (p *Parser) flushErrors() {
	errs := p.errors
	p.errors = nil
	first := slices.IndexFunc(errs, func(e syntaxError) bool { return e.parser })
	// the lexer's errors alone are in the order of the text (goscape's lexer
	// reports a char literal it cannot finish before the text ahead of it)
	out := slices.Clone(errs)
	slices.SortStableFunc(out, func(a, b syntaxError) int {
		return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.column, b.column))
	})
	if first >= 0 {
		pe := errs[first]
		limitLine, limitColumn := 1<<30, 0
		if !pe.noViable && p.ts != nil {
			seen := p.ts.After(p.ts.TokenAt(pe.tok))
			if pe.unwanted {
				seen = p.ts.TokenAt(pe.tok)
			}
			if pe.readTo > seen.Index {
				seen = p.ts.TokenAt(pe.readTo)
			}
			if seen.Type != lexer.EOF {
				limitLine, limitColumn = seen.Source.Line, seen.Source.Column
			}
		}
		out = nil
		var rest []syntaxError
		for i, e := range errs {
			switch {
			case i == first:
			case !e.parser && (e.line < limitLine || e.line == limitLine && e.column <= limitColumn):
				out = append(out, e)
			default:
				rest = append(rest, e)
			}
		}
		slices.SortStableFunc(out, func(a, b syntaxError) int {
			return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.column, b.column))
		})
		slices.SortStableFunc(rest, func(a, b syntaxError) int {
			return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.column, b.column))
		})
		out = append(append(out, pe), rest...)
	}
	for _, e := range out {
		for _, l := range p.listeners {
			l.SyntaxError(p.sourceName, e.line, e.column, e.msg)
		}
	}
}

// expect consumes the current default-channel token if its type matches
// tt and returns it. Otherwise reports an "expected X but found Y"
// error using the current token's source location, returns a zero
// Token, and DOES NOT advance (caller decides whether to sync).
func (p *Parser) expect(tt lexer.TokenType) lexer.Token {
	if p.ts.LA(1) != tt {
		cur := p.ts.LT(1)
		p.reportError(cur, "expected %s but found %s", tt, cur.Type)
		return lexer.Token{}
	}
	cur := *p.ts.LT(1)
	p.ts.Consume()
	return cur
}

// consumeIf consumes and returns the current token (with ok=true) if
// its type matches tt; otherwise leaves the stream untouched and
// returns ok=false. Use when a production allows an optional token.
func (p *Parser) consumeIf(tt lexer.TokenType) (lexer.Token, bool) {
	if p.ts.LA(1) != tt {
		return lexer.Token{}, false
	}
	cur := *p.ts.LT(1)
	p.ts.Consume()
	return cur, true
}

// consume unconditionally returns the current token and advances. Used
// where dispatch already verified LA(1) — typical at the top of a
// production after a switch.
func (p *Parser) consume() lexer.Token {
	cur := *p.ts.LT(1)
	p.ts.Consume()
	return cur
}

// syncToStatement consumes tokens until LA(1) is a statement-boundary
// token (SEMICOLON, LBRACE, RBRACE, LBRACK, or EOF). If sync landed on
// SEMICOLON, consume it (assume the statement is done) and return.
//
// start is the token index at which the failed statement began. When
// neither the statement nor the sync consumed anything — the failed
// statement began on a boundary token the calling loop does not stop on,
// such as a stray RBRACE at script level — one token is dropped, so a
// statement loop can never spin on the same token (it used to, reporting
// the same error until memory ran out).
//
// NAI-204-D-PARSER-PANIC-SYNC: panic-mode sync — see package doc.
func (p *Parser) syncToStatement(start int) {
	for {
		switch p.ts.LA(1) {
		case lexer.SEMICOLON:
			p.ts.Consume()
			return
		case lexer.LBRACE, lexer.RBRACE, lexer.LBRACK:
			if p.ts.Index() == start {
				p.ts.Consume()
			}
			return
		case lexer.EOF:
			return
		}
		p.ts.Consume()
	}
}

// spanOf builds a NodeSourceLocation covering from start's beginning to
// stop's end. Both inputs are 1-based; the lexer hands tokens already
// in 1-based, so no offset arithmetic is applied here.
func spanOf(start, stop *lexer.Token) lexer.NodeSourceLocation {
	if start == nil && stop == nil {
		return lexer.NodeSourceLocation{}
	}
	if start == nil {
		start = stop
	}
	if stop == nil {
		stop = start
	}
	return lexer.NodeSourceLocation{
		Name:      start.Source.Name,
		Line:      start.Source.Line,
		Column:    start.Source.Column,
		EndLine:   stop.Source.EndLine,
		EndColumn: stop.Source.EndColumn,
	}
}
