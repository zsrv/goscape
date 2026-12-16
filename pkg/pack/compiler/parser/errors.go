package parser

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// A syntaxError is one error of the lexer or the parser, held until the
// parse is over (see flushErrors).
type syntaxError struct {
	line, column int
	msg          string
	parser       bool
	// seenLine, seenColumn: for a parser error, where the lexer had got to
	// when the reference's parser reports it — the start of the token the
	// parser had looked at last.
	seenLine, seenColumn int
}

// speculation is a parse that is tried and taken back: its errors are not
// reported, only where the first one was.
type speculation struct {
	fail int // token index of the first error; -1: none
	// far is the furthest token at which an alternative that was not taken
	// ended. The reference's prediction follows every alternative of every
	// decision inside the part it is reading, and fails where the last of
	// them does: in `switch_int ((a * 0)) {` the reading of `a *` as a star
	// call goes on to the `0`, past the `*` at which the name alone ends.
	far int
}

// SyntaxError collects the lexer's errors (the Parser is the lexer's
// listener).
func (p *Parser) SyntaxError(_ string, line, column int, msg string) {
	p.errors = append(p.errors, syntaxError{line: line, column: column, msg: msg})
}

// reportError records a syntax error at tok and bumps numErrors.
//
// It is an error of the kind the reference's parser reports after looking
// one token further — ANTLR's default error strategy, before it words a
// mismatch, checks whether dropping the token would help (singleTokenDeletion
// reads LA(2)) — so an error of the lexer in or before the token after tok
// comes out first: `mes(mesKardia doesn't seem …` is "token recognition
// error at: ”t '" (column 20) before the parser's complaint about `doesn`
// (column 15). See reportNoViable for the other kind.
func (p *Parser) reportError(tok *lexer.Token, format string, args ...any) {
	p.report(tok, p.ts.After(tok), format, args...)
}

// reportNoViable records a syntax error at tok of the kind the reference's
// parser reports without looking further: a token that could start an
// alternative was followed by one at which every alternative of the decision
// had failed (NoViableAltException: `$a 5;`, `$a, $= 1;`, `def_int 5;`),
// tok being that last token. A token that can start no alternative at all is
// caught before the prediction, and is of the other kind.
func (p *Parser) reportNoViable(tok *lexer.Token, format string, args ...any) {
	p.report(tok, tok, format, args...)
}

func (p *Parser) report(tok, seen *lexer.Token, format string, args ...any) {
	p.numErrors++
	if p.spec != nil {
		if p.spec.fail < 0 {
			p.spec.fail = tok.Index
		}
		return
	}
	p.errors = append(p.errors, syntaxError{
		line: tok.Source.Line, column: tok.Source.Column, msg: fmt.Sprintf(format, args...), parser: true,
		seenLine: seen.Source.Line, seenColumn: seen.Source.Column,
	})
}

// try runs a parse that is taken back: the stream is where it was, nothing
// is reported and numErrors is unchanged. It returns whether the parse went
// through and, if not, the index of the token its first error is at;
// otherwise the index of the token it stopped before.
func (p *Parser) try(parse func() bool) (ok bool, at int) {
	mark, errs, outer := p.ts.Mark(), p.numErrors, p.spec
	p.spec = &speculation{fail: -1, far: -1}
	ok = parse()
	if p.spec.fail >= 0 {
		ok, at = false, max(p.spec.fail, p.spec.far)
	} else {
		at = p.ts.LT(1).Index
	}
	p.spec, p.numErrors = outer, errs
	p.ts.Rewind(mark)
	return ok, at
}

// finish ends a parse: the errors go to the listeners (flushErrors), and a
// throw of the reference's tree builder that the parse came across is thrown
// now, if the tree would have been built — the parser found no syntax error
// (the lexer's do not count: ScriptParser.ts checks parser
// .numberOfSyntaxErrors). The panic reaches the compiler's caller as an
// *InternalError.
func (p *Parser) finish() {
	p.flushErrors()
	if throw := p.treeThrow; throw != "" {
		p.treeThrow = ""
		if p.numErrors == 0 {
			panic(throw)
		}
	}
}

// settleFirstError puts the errors of a script file in the order they are
// reported in: the one the reference prints first, first; the rest by
// position.
//
// Where the reference's first error is follows from its grammar, not from how
// goscape's parser happens to read a broken file: FirstSyntaxError works it
// out (the first token the grammar cannot take, or a lexer error the
// reference's on-demand lexer reports before its parser gets that far). If
// none of goscape's own errors is at that position one is added there. The
// wording of every syntax error, and which ones follow the first, stay
// goscape's own: the reference's are ANTLR's token names and error recovery.
//
// The grammar is asked only about a file with an error; one neither the lexer
// nor the parser finds anything wrong with is taken for valid.
func (p *Parser) settleFirstError() {
	if len(p.errors) == 0 {
		return
	}
	line, column, ok := p.FirstSyntaxError()
	if !ok {
		return
	}
	p.settled = true
	slices.SortStableFunc(p.errors, func(a, b syntaxError) int {
		return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.column, b.column))
	})
	first := syntaxError{line: line, column: column, msg: "unexpected input", parser: true}
	if at := slices.IndexFunc(p.errors, func(e syntaxError) bool { return e.line == line && e.column == column }); at >= 0 {
		first = p.errors[at]
		p.errors = slices.Delete(p.errors, at, at+1)
	}
	p.errors = slices.Insert(p.errors, 0, first)
	if p.numErrors == 0 && p.syntaxStop().at >= 0 {
		p.numErrors++ // the reference's parser has an error goscape's has not
	}
}

// flushErrors hands the collected errors to the listeners, in the order the
// reference reports them as far as the first error of the parser: its lexer
// runs on demand, so the lexer's errors up to where the parser had looked
// come first, then the parser's. What follows is in source order — the
// reference's parser goes on in its own way after an error, and nothing is
// held to it. The errors of a script file are in order already
// (settleFirstError).
func (p *Parser) flushErrors() {
	errs := p.errors
	p.errors = nil
	if p.settled {
		for _, e := range errs {
			for _, l := range p.listeners {
				l.SyntaxError(p.sourceName, e.line, e.column, e.msg)
			}
		}
		return
	}
	// "up to": an error of the lexer at the very place of the token looked
	// at last is the lexer's complaint about that token (goscape's lexer
	// hands on a token for a char literal or string it could not finish;
	// the reference's skips the text), and came before the token did.
	before := func(e syntaxError, line, column int) bool {
		return e.line < line || e.line == line && e.column <= column
	}
	first := slices.IndexFunc(errs, func(e syntaxError) bool { return e.parser })
	var out []syntaxError
	if first >= 0 {
		pe := errs[first]
		var rest []syntaxError
		for i, e := range errs {
			switch {
			case i == first:
			case !e.parser && before(e, pe.seenLine, pe.seenColumn):
				out = append(out, e)
			default:
				rest = append(rest, e)
			}
		}
		slices.SortStableFunc(rest, func(a, b syntaxError) int {
			return cmp.Or(cmp.Compare(a.line, b.line), cmp.Compare(a.column, b.column))
		})
		out = append(append(out, pe), rest...)
	} else {
		out = errs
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
