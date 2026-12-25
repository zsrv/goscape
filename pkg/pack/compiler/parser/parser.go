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
)

// Parser holds one source's parse state. One Parser = one goroutine.
type Parser struct {
	lx         *lexer.Lexer
	ts         *lexer.TokenStream // nil until ensureStream() called
	sourceName string
	listeners  []lexer.ErrorListener
	numErrors  int
	// starCalls holds the Index of every MUL token that is the `*` of a star
	// command's call; nil until starCallAt first asks.
	starCalls map[int]bool
	// builderThrow is the message of the first Error the reference's tree
	// builder would throw for this file, "" for none; see BuilderThrow.
	builderThrow string
	// stop caches firstStop for the file's tokens.
	stop *syntaxStop
	// tokenLimit bounds the input's tokens (0: no bound); tokenOverflow says
	// the input has more. See SetTokenLimit.
	tokenLimit    int
	tokenOverflow bool
}

// BuilderThrow returns the message of the Error the reference's tree builder
// (AstBuilder) throws for this file, or "" — the first one in source order,
// after the file has been parsed. It is thrown only when the tree is built,
// which is when the parser reported no syntax error (HasParserSyntaxError);
// the lexer's errors do not count.
func (p *Parser) BuilderThrow() string { return p.builderThrow }

// HasParserSyntaxError reports whether the reference's parser — not its
// lexer — has a syntax error in this file: whether there is a token its
// grammar cannot take.
func (p *Parser) HasParserSyntaxError() bool { return p.syntaxStop().at >= 0 }

func (p *Parser) syntaxStop() syntaxStop {
	if p.stop == nil {
		_, types := p.seenTokens()
		stop := firstStop(types)
		p.stop = &stop
	}
	return *p.stop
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
	for _, l := range p.listeners {
		p.lx.AddErrorListener(l)
	}
	var ok bool
	p.ts, ok = lexer.NewTokenStreamLimit(p.lx, p.tokenLimit)
	p.tokenOverflow = !ok
}

// SetTokenLimit bounds the tokens of the input, all channels counted (0: no
// bound). It has to be called before anything is parsed; TokenLimitExceeded
// then tells whether the input is longer, in which case it was not read to
// its end and what the parser makes of it means nothing.
func (p *Parser) SetTokenLimit(limit int) { p.tokenLimit = limit }

// TokenLimitExceeded reports whether the input has more tokens than
// SetTokenLimit allows.
func (p *Parser) TokenLimitExceeded() bool {
	p.ensureStream()
	return p.tokenOverflow
}

// ParseScriptFile parses the input as a full scriptFile production.
// Returns nil if at least one syntax error was reported (parity with
// TS ScriptParser.invokeParser's "numberOfSyntaxErrors > 0 ⇒ return null").
func (p *Parser) ParseScriptFile() *ast.ScriptFile {
	p.ensureStream()
	sf := p.parseScriptFileBody()
	if p.numErrors > 0 {
		return nil
	}
	return sf
}

// ParseScript parses the input as a single script production.
func (p *Parser) ParseScript() *ast.Script {
	p.ensureStream()
	s := p.parseScript()
	if p.numErrors > 0 {
		return nil
	}
	return s
}

// ParseClientScript parses the input as a single clientScript expression.
func (p *Parser) ParseClientScript() *ast.ClientScriptExpression {
	p.ensureStream()
	c := p.parseClientScriptBody()
	if p.numErrors > 0 {
		return nil
	}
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
