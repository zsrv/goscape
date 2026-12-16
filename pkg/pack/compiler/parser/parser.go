// Package parser ports RuneScriptTS's parser layer
// (src/antlr/RuneScriptParser.g4 + src/parser/parser/AstBuilder.ts +
// src/parser/parser/ScriptParser.ts, HEAD b8c338801fbb72d294ff9576a58925a8d3f6de47)
// to a hand-written Go recursive-descent parser over NAI-203's
// lexer.TokenStream.
//
// NAI-204-D-PARSER-PANIC-SYNC: error recovery uses panic-mode sync at
// statement boundaries (SEMICOLON, LBRACE, RBRACE, LBRACK, EOF), not
// ANTLR's DefaultErrorStrategy.
//
// Lazy lexer drain: AddErrorListener registers listeners that flow to
// both the lexer stage (via Lexer.AddErrorListener at drain time) and
// the parser stage. The first Parse* call triggers drain.
package parser

import (
	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
	"slices"
)

// Parser holds one source's parse state. One Parser = one goroutine.
type Parser struct {
	lx         *lexer.Lexer
	ts         *lexer.TokenStream // nil until ensureStream() called
	sourceName string
	listeners  []lexer.ErrorListener
	numErrors  int

	// builderThrow is the first exception the jar's AstBuilder would throw
	// for this source, kept until the parse is over (see astBuilder and
	// throwPending).
	builderThrow error

	// specDepth > 0 while a speculative parse runs (see speculate); specFail
	// is then the stream index of the token at which it first failed, or -1.
	specDepth int
	specFail  int
	// starAhead remembers starCallAhead's answer per `*` token.
	starAhead map[int]bool

	// errors holds the lexer's and the parser's errors until flushErrors;
	// quiet > 0 while errors are suppressed, deciding > 0 while the parser
	// reads a statement the jar's parser has not yet told from another (its
	// errors are "no viable alternative"); specFailTok is the token of a
	// speculative parse's first error.
	errors    []syntaxError
	quiet     int
	deciding  int
	undecided int    // > 0 inside the parentheses of `switch_x (` and of a statement's first variable
	groups    []int8 // the open `(` groups of a condition or a calc: still undecided? (see inUndecidedPart)
	// the tokens of the parentheses that follow `switch_x` or a variable at
	// the start of a statement read as an expression statement (0, 0: none)
	undecidedFrom, undecidedTo int
	specFailTok                int
	// the tokens after a script header's `(` at which the jar's parser has
	// not yet told a list from a statement (see headerParen)
	headerOpen []int
	// the token after the last hex number, coord, true / false or null read
	// as an expression (0: none): see followsLiteralName
	afterLiteralName int
	// the token before the last script's or case's list of statements: the
	// list may be over right after it (0: none; see atListRound)
	listAfter int
}

// NewScriptFileParser constructs a Parser positioned at the scriptFile
// entry rule.
func NewScriptFileParser(input, sourceName string) *Parser {
	return &Parser{
		lx:         lexer.NewLexer(input, sourceName),
		sourceName: sourceName,
	}
}

// NewScriptParser constructs a Parser positioned at the single-script
// entry rule (parses one `[trigger,name]` block).
func NewScriptParser(input, sourceName string) *Parser {
	return &Parser{
		lx:         lexer.NewLexer(input, sourceName),
		sourceName: sourceName,
	}
}

// NewClientScriptParser constructs a Parser positioned at the
// clientScript entry rule (one ClientScript reference, used for
// e.g. cc_setonop).
func NewClientScriptParser(input, sourceName string) *Parser {
	return &Parser{
		lx:         lexer.NewLexer(input, sourceName),
		sourceName: sourceName,
	}
}

// AddErrorListener registers l for both lexer-stage and parser-stage
// syntax errors. Must be called before the first Parse* invocation to
// catch lexer-stage errors. Listeners added after drain still receive
// subsequent parser-stage errors via reportError, but miss any
// lexer-stage errors that already fired during ensureStream.
func (p *Parser) AddErrorListener(l lexer.ErrorListener) {
	p.listeners = append(p.listeners, l)
}

// RemoveErrorListeners drops all registered listeners.
func (p *Parser) RemoveErrorListeners() {
	p.listeners = nil
}

// ensureStream lazily drains the lexer into a TokenStream, wiring all
// registered listeners onto the lexer first so lexer-stage SyntaxError
// callbacks reach them.
func (p *Parser) ensureStream() {
	if p.ts != nil {
		return
	}
	// the lexer's errors are collected with the parser's and handed to the
	// listeners in the jar's order when the parse is over (flushErrors)
	p.lx.AddErrorListener(lexerErrors{p})
	p.ts = lexer.NewTokenStream(p.lx)
}

// ParseScriptFile parses the input as a full scriptFile production.
// Returns nil if at least one syntax error was reported (parity with
// TS ScriptParser.invokeParser's "numberOfSyntaxErrors > 0 ⇒ return null").
func (p *Parser) ParseScriptFile() *ast.ScriptFile {
	p.ensureStream()
	sf := p.parseScriptFileBody()
	p.flushErrors()
	if p.numErrors > 0 {
		return nil
	}
	p.throwPending()
	return sf
}

// ParseScript parses the input as a single script production.
func (p *Parser) ParseScript() *ast.Script {
	p.ensureStream()
	s := p.parseScript()
	p.flushErrors()
	if p.numErrors > 0 {
		return nil
	}
	p.throwPending()
	return s
}

// ParseClientScript parses the input as a single clientScript expression.
func (p *Parser) ParseClientScript() *ast.ClientScriptExpression {
	p.ensureStream()
	c := p.parseClientScriptBody()
	p.flushErrors()
	if p.numErrors > 0 {
		return nil
	}
	p.throwPending()
	return c
}

// parseClientScriptBody parses the standalone `clientScript` grammar
// entry rule:
//
//	clientScript
//	    : identifier (LPAREN args=expressionList? RPAREN)?
//	      (LBRACE triggers=expressionList? RBRACE)? EOF
//	    ;
//
// Mirrors TS AstBuilder.visitClientScript.
func (p *Parser) parseClientScriptBody() *ast.ClientScriptExpression {
	startTok := p.ts.LT(1)
	name := p.parseIdentifier()
	if name == nil {
		return nil
	}

	var args []ast.Expression
	if _, ok := p.consumeIf(lexer.LPAREN); ok {
		args = p.parseExpressionList()
		if args == nil {
			return nil
		}
		if _, ok := p.consumeIf(lexer.RPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close clientscript args but found %s", p.ts.LA(1))
			return nil
		}
	} else {
		args = []ast.Expression{}
	}

	var triggers []ast.Expression
	if _, ok := p.consumeIf(lexer.LBRACE); ok {
		triggers = p.parseTransmitList()
		if triggers == nil {
			return nil
		}
		if _, ok := p.consumeIf(lexer.RBRACE); !ok {
			p.reportError(p.ts.LT(1), "expected RBRACE to close clientscript triggers but found %s", p.ts.LA(1))
			return nil
		}
	} else {
		triggers = []ast.Expression{}
	}

	if p.ts.LA(1) != lexer.EOF {
		p.reportError(p.ts.LT(1), "expected EOF after clientscript but found %s", p.ts.LA(1))
		return nil
	}
	endTok := p.ts.LT(1) // EOF
	return &ast.ClientScriptExpression{
		SrcLoc:       spanOf(startTok, endTok),
		Name:         name,
		Arguments:    args,
		TransmitList: triggers,
	}
}

// NewSingleExpressionParser constructs a Parser positioned at the
// single-expression entry rule. Used by TypeChecking (NAI-206) to
// re-parse constant values (TS parseConstantExpressionTree at
// src/compiler/semantics/TypeChecking.ts L1340-1356, HEAD
// b8c338801fbb72d294ff9576a58925a8d3f6de47).
//
// TS uses ANTLR's DISCARD_ERROR_LISTENER static singleton to silence
// syntax errors; goscape's hand-written parser accumulates errors via
// the listener chain — callers RemoveErrorListeners() after construction
// to mirror that behaviour, then check the return value of
// ParseSingleExpression (nil ⇒ syntax error, parity with TS
// numberOfSyntaxErrors > 0 ⇒ return null).
//
// NAI-206-D-CONST-PARSE: TS uses ANTLR static DISCARD_ERROR_LISTENER;
// goscape uses RemoveErrorListeners() + return-value check. Behaviour-
// equivalent: syntax errors yield nil.
func NewSingleExpressionParser(input, sourceName string) *Parser {
	return NewSingleExpressionParserAt(input, sourceName, 1, 0)
}

// NewSingleExpressionParserAt is NewSingleExpressionParser with explicit
// (lineBase, colBase) lexer offsets so the parsed AST's source locations map
// back to the host call site. Mirrors the TS pattern
// `new AstBuilder(source.name, source.line - 1, source.column - 1)` from
// parseConstantExpression — see lexer.NewLexerAt.
func NewSingleExpressionParserAt(input, sourceName string, lineBase, colBase int) *Parser {
	return &Parser{
		lx:         lexer.NewLexerAt(input, sourceName, lineBase, colBase),
		sourceName: sourceName,
	}
}

// ParseSingleExpression parses the input as a single expression. Mirrors
// TS RuneScriptParser.singleExpression() entry rule. Returns nil on
// syntax error (parity with TS numberOfSyntaxErrors > 0 ⇒ null).
//
// Requires EOF after the expression; trailing tokens are reported as a
// syntax error and the function returns nil.
func (p *Parser) ParseSingleExpression() ast.Expression {
	p.ensureStream()
	expr := p.parseExpression()
	p.flushErrors()
	if expr == nil {
		return nil
	}
	if p.numErrors > 0 {
		return nil
	}
	if p.ts.LA(1) != lexer.EOF {
		p.reportError(p.ts.LT(1), "expected EOF after expression but found %s", p.ts.LA(1))
		return nil
	}
	p.throwPending()
	return expr
}

// parseTransmitList parses `expression (COMMA expression)*` stopping at
// RBRACE. Returns a non-nil possibly-empty slice. Mirrors the
// expressionList grammar rule but terminates on RBRACE instead of
// RPAREN (used exclusively by parseClientScriptBody's trigger list).
func (p *Parser) parseTransmitList() []ast.Expression {
	out := []ast.Expression{}
	if p.ts.LA(1) == lexer.RBRACE {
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

// astBuilder runs conv, a conversion the jar's AstBuilder applies to a token
// (String.toInt on an integer literal, the length check on a char literal),
// and reports whether it went through. Where conv panics with what the
// AstBuilder throws — a *NumberFormatException, an *IllegalStateException —
// the throw is not let out here: the first one is kept for throwPending.
//
// The jar this pin runs builds its tree only after the whole source is
// parsed, and only if the parser met no syntax error
// (me.filby.neptune.runescript.parser.ScriptParser.invokeParser, bytecode):
//
//	val tree = entry(parser)
//	if (parser.numberOfSyntaxErrors > 0) return null
//	return AstBuilder(...).visit(tree)
//
// So a literal the AstBuilder cannot read ends the compile with its exception
// only in a source that parses; beside a syntax error of the PARSER the
// source is refused with its diagnostics and nothing is thrown. An error of
// the LEXER (a character or an escape no token rule matches) is not counted
// there, and the tree is built — and throws — all the same. RUN
// (testdata/vectors245.2 o-prec-0 … -7): `mes(999999999999999999999999999999);`
// followed by `foo(;` is the syntax error at 3:5, and followed by
// `mes("a\b");` — a lexer error — it is java.lang.NumberFormatException.
// goscape converted while it parsed and threw at the literal, whatever came
// after it.
func (p *Parser) astBuilder(conv func()) (ok bool) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		thrown, isErr := r.(error)
		if !isErr || !isBuilderThrow(thrown) {
			panic(r)
		}
		if p.builderThrow == nil {
			p.builderThrow = thrown
		}
		ok = false
	}()
	conv()
	return true
}

// isBuilderThrow reports whether err is an exception of the jar's AstBuilder.
func isBuilderThrow(err error) bool {
	switch err.(type) {
	case *NumberFormatException, *IllegalStateException:
		return true
	}
	return false
}

// throwPending panics with the first exception the jar's AstBuilder would
// have thrown for this source. The entry points call it once the source is
// parsed and the parser reported no syntax error of its own (numErrors counts
// those alone; the lexer's go to the listeners directly) — see astBuilder.
// The panic reaches Compile's caller as an *InternalError.
func (p *Parser) throwPending() {
	if p.builderThrow != nil {
		panic(p.builderThrow)
	}
}

// speculate runs parse from the current token without letting any of it
// show — no error reaches a listener, the error count and the tree builder's
// pending throw are restored, the stream is rewound — and returns the stream
// index of the token at which parse first reported an error, or -1 if it
// reported none.
func (p *Parser) speculate(parse func()) (failedAt int) {
	return p.speculateTok(parse, nil)
}

// speculateTok is speculate; it also stores the index of the token the first
// error was reported at (-1: none) in failTok.
func (p *Parser) speculateTok(parse func(), failTok *int) (failedAt int) {
	outerTok := p.specFailTok
	p.specFailTok = -1
	// what a speculative parse learns about the open `(` groups is taken
	// back with it
	groups := slices.Clone(p.groups)
	defer func() {
		p.groups = groups
		if failTok != nil {
			*failTok = p.specFailTok
		}
		p.specFailTok = outerTok
	}()
	mark := p.ts.Mark()
	listeners, numErrors, builderThrow, outerFail := p.listeners, p.numErrors, p.builderThrow, p.specFail
	p.listeners, p.specFail = nil, -1
	p.specDepth++
	parse()
	failedAt = p.specFail
	p.specDepth--
	p.listeners, p.numErrors, p.builderThrow, p.specFail = listeners, numErrors, builderThrow, outerFail
	p.ts.Rewind(mark)
	return failedAt
}
