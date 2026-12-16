package parser

import (
	"slices"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// parseScriptFileBody parses `script* EOF`. Mirrors TS
// AstBuilder.visitScriptFile + ScriptParser.invokeParser.
func (p *Parser) parseScriptFileBody() *ast.ScriptFile {
	startTok := p.ts.LT(1)
	scripts := []*ast.Script{}
	for p.ts.LA(1) != lexer.EOF {
		s := p.parseScript()
		if s == nil {
			// Hard failure — sync to next LBRACK or EOF and try again.
			for p.ts.LA(1) != lexer.LBRACK && p.ts.LA(1) != lexer.EOF {
				p.ts.Consume()
			}
			continue
		}
		scripts = append(scripts, s)
	}
	stopTok := p.ts.LT(1) // EOF token
	return &ast.ScriptFile{
		SrcLoc:  spanOf(startTok, stopTok),
		Scripts: scripts,
	}
}

// parseScript parses one script. Grammar:
//
//	script
//	    : LBRACK trigger=identifier COMMA name=identifier MUL? RBRACK
//	      ((LPAREN parameterList? RPAREN) (LPAREN typeList? RPAREN)?)?
//	      statement*
//	    ;
//
// Mirrors TS AstBuilder.visitScript.
func (p *Parser) parseScript() *ast.Script {
	if p.ts.LA(1) != lexer.LBRACK {
		p.reportError(p.ts.LT(1), "expected LBRACK (script header) but found %s", p.ts.LA(1))
		return nil
	}
	startTok := p.ts.LT(1)
	p.ts.Consume() // LBRACK

	trigger := p.parseIdentifier()
	if trigger == nil {
		return nil
	}
	if _, ok := p.consumeIf(lexer.COMMA); !ok {
		p.reportError(p.ts.LT(1), "expected COMMA after script trigger but found %s", p.ts.LA(1))
		return nil
	}
	// The name is ONE identifier: the jar's grammar is `'[' identifier ','
	// identifier '*'? ']'` (tools/compilerdiff/atn/parser.atn, rule script).
	// The later TypeScript compiler reads `identifier+` and joins the words
	// with a space (a subject like `[opheld1,dragon leather]`, refused by
	// the checker for most triggers); in the jar the second word is a syntax
	// error — RUN, testdata/vectors245.2 r-hdr2-*: `[proc,a b]` is "extraneous
	// input 'b' expecting {']', '*'}" at the `b`.
	name := p.parseIdentifier()
	if name == nil {
		return nil
	}
	_, isStar := p.consumeIf(lexer.MUL)
	if _, ok := p.consumeIf(lexer.RBRACK); !ok {
		p.reportError(p.ts.LT(1), "expected RBRACK to close script header but found %s", p.ts.LA(1))
		return nil
	}

	var parameters []*ast.Parameter
	var returnTokens []*ast.Token

	// Optional `(parameterList?) (typeList?)?` block — both lists are
	// LPAREN-delimited; second LPAREN only exists when first one was
	// present (per grammar).
	//
	// A `(` after the header may as well open the script's first statement,
	// an expression in parentheses. The jar this pin runs parses with ANTLR
	// on (the ATN of its generated RuneScriptParser, dumped)
	//
	//	script    : '[' identifier ',' identifier '*'? ']'
	//	            ('(' parameterList? ')' ('(' typeList? ')')?)? statement* ;
	//	parameter : (IDENTIFIER | TYPE_ARRAY) '$' advancedIdentifier ;
	//	typeList  : IDENTIFIER (',' IDENTIFIER)* ;
	//
	// and ANTLR looks ahead until one reading is left:
	//
	//   - a parameter list is `()` or begins `type $`; anything else after
	//     the `(` leaves only the statement — `[proc,t](foo);` is a script
	//     without parameters whose first statement is `(foo);`;
	//   - a type list is `()` or begins with an IDENTIFIER followed by `,`
	//     or `)` (both readings of `()(foo);` survive to the end, and ANTLR
	//     takes the first alternative, the list); `[proc,t]()(5);` and
	//     `[proc,t]()(tostring(1));` are statements.
	//
	// RUN against the jar (testdata/vectors245.2 n-hdr-02, -04, -11, -13):
	// the three examples with `;` are a script whose first statement is the
	// parenthesis — `(foo);` is "'foo' could not be resolved to a symbol.",
	// the other two compile — and `[proc,t](int)` followed by `mes("a");`
	// is "missing ';' at 'mes'" on line 2. goscape took a `(` followed by a
	// type token for a parameter list and a second `(` followed by an
	// IDENTIFIER for a type list.
	p.headerOpen = p.headerOpen[:0]
	p.headerParen(lexer.IDENTIFIER, lexer.TYPE_ARRAY)
	la2, la3 := p.ts.LA(2), p.ts.LA(3)
	isParamList := p.ts.LA(1) == lexer.LPAREN &&
		(la2 == lexer.RPAREN || (la2 == lexer.IDENTIFIER || la2 == lexer.TYPE_ARRAY) && la3 == lexer.DOLLAR)
	if isParamList {
		p.ts.Consume() // LPAREN
		parameters = p.parseParameterList()
		if parameters == nil {
			return nil
		}
		if _, ok := p.consumeIf(lexer.RPAREN); !ok {
			p.reportError(p.ts.LT(1), "expected RPAREN to close parameter list but found %s", p.ts.LA(1))
			return nil
		}
		// The second LPAREN starts the type list only when a type list can
		// follow it (see above): `()`, or an IDENTIFIER and then `,` or `)`.
		// Anything else and the parenthesis opens the body's first
		// statement. RUN, the jar this pin runs: `[proc,t]()(intarray)` and
		// `[proc,t]()(null)` followed by `return(null);` are "missing ';' at
		// 'return'" on the next line — the `(intarray)` was read as an
		// expression statement (testdata/vectors245.2 t-intarray-ret,
		// t-null-ret).
		p.headerParen(lexer.IDENTIFIER)
		la2, la3 = p.ts.LA(2), p.ts.LA(3)
		isTypeList := p.ts.LA(1) == lexer.LPAREN &&
			(la2 == lexer.RPAREN || la2 == lexer.IDENTIFIER && (la3 == lexer.COMMA || la3 == lexer.RPAREN))
		if isTypeList {
			p.ts.Consume() // LPAREN (typeList)
			returnTokens = p.parseTypeList()
			if returnTokens == nil {
				return nil
			}
			if _, ok := p.consumeIf(lexer.RPAREN); !ok {
				p.reportError(p.ts.LT(1), "expected RPAREN to close type list but found %s", p.ts.LA(1))
				return nil
			}
		}
	}

	statements := []ast.Statement{}
	p.listAfter = p.ts.Before(p.ts.LT(1)).Index
	// statement* — consume until next LBRACK (next script) or EOF.
	for p.ts.LA(1) != lexer.LBRACK && p.ts.LA(1) != lexer.EOF {
		start := p.ts.Index()
		st := p.parseStatement()
		if st == nil {
			// parseStatement either already reported and synced, or hit
			// a hard error; sync and retry.
			p.syncToStatement(start)
			continue
		}
		statements = append(statements, st)
	}

	stopTok := p.ts.LT(1)
	return &ast.Script{
		SrcLoc:       spanOf(startTok, stopTok),
		Trigger:      trigger,
		Name:         name,
		IsStar:       isStar,
		Parameters:   parameters,
		ReturnTokens: returnTokens,
		Statements:   statements,
	}
}

// headerParen notes, for a `(` that may open a list of the script header
// (first: the list's first token types) or the script's first statement, the
// tokens at which the jar's parser is still looking ahead to tell the two
// apart. An error there is "no viable alternative", and such a report comes
// after every lexer error of the file (flushErrors):
//
//   - the token after the `(`: a list goes on with `)` or a type, a statement
//     with an expression;
//   - the token after `( type`: a parameter list goes on with `$`, a type
//     list with `,` or `)`, a statement with `)`, `(` or `*`. A `*` there is
//     the statement's, whatever follows it.
//
// One token further the choice is made, and an error is the chosen reading's
// own. RUN (testdata/vectors245.2 r-hdrnv-*), each source with a `?` three
// lines below: `[proc,a](foo = 1);`, `[proc,a](= 1);`, `[proc,a]()(foo = 1);`
// report the `?` first and then "no viable alternative at input '(foo ='";
// `[proc,a](1 = 1);`, `[proc,a](foo) = 1;`, `[proc,a](foo * 1);`,
// `[proc,a]()(foo, = 1);`, `[proc,a]()(intarray = 1);` report their
// mismatched token first.
func (p *Parser) headerParen(first ...lexer.TokenType) {
	if p.ts.LA(1) != lexer.LPAREN {
		return
	}
	p.headerOpen = append(p.headerOpen, p.ts.LT(2).Index)
	if slices.Contains(first, p.ts.LA(2)) && p.ts.LA(3) != lexer.MUL {
		p.headerOpen = append(p.headerOpen, p.ts.LT(3).Index)
	}
}

// parseParameterList parses zero-or-more `parameter (COMMA parameter)*`
// inside the LPAREN/RPAREN — caller already consumed the LPAREN.
// Returns a non-nil possibly-empty slice when LPAREN-RPAREN matched.
func (p *Parser) parseParameterList() []*ast.Parameter {
	out := []*ast.Parameter{}
	if p.ts.LA(1) == lexer.RPAREN {
		return out
	}
	first := p.parseParameter()
	if first == nil {
		return nil
	}
	out = append(out, first)
	for p.ts.LA(1) == lexer.COMMA {
		p.ts.Consume() // COMMA
		nxt := p.parseParameter()
		if nxt == nil {
			return nil
		}
		out = append(out, nxt)
	}
	return out
}

// parseParameter parses `(IDENTIFIER | TYPE_ARRAY) DOLLAR advancedIdentifier`.
// Mirrors TS AstBuilder.visitParameter.
func (p *Parser) parseParameter() *ast.Parameter {
	if la := p.ts.LA(1); la != lexer.IDENTIFIER && la != lexer.TYPE_ARRAY {
		p.reportError(p.ts.LT(1), "expected type (IDENTIFIER or TYPE_ARRAY) in parameter but found %s", la)
		return nil
	}
	typeTok := p.consume()
	if _, ok := p.consumeIf(lexer.DOLLAR); !ok {
		p.reportError(p.ts.LT(1), "expected DOLLAR after parameter type but found %s", p.ts.LA(1))
		return nil
	}
	name := p.parseAdvancedIdentifier()
	if name == nil {
		return nil
	}
	return &ast.Parameter{
		SrcLoc: lexer.NodeSourceLocation{
			Name:      typeTok.Source.Name,
			Line:      typeTok.Source.Line,
			Column:    typeTok.Source.Column,
			EndLine:   name.SrcLoc.EndLine,
			EndColumn: name.SrcLoc.EndColumn,
		},
		TypeToken: &ast.Token{SrcLoc: typeTok.Source, Text: typeTok.Text},
		Name:      name,
	}
}

// parseTypeList parses `IDENTIFIER (COMMA IDENTIFIER)*` inside
// LPAREN/RPAREN — caller already consumed the LPAREN. Returns a
// non-nil possibly-empty slice.
func (p *Parser) parseTypeList() []*ast.Token {
	out := []*ast.Token{}
	if p.ts.LA(1) == lexer.RPAREN {
		return out
	}
	if p.ts.LA(1) != lexer.IDENTIFIER {
		p.reportError(p.ts.LT(1), "expected IDENTIFIER in type list but found %s", p.ts.LA(1))
		return nil
	}
	first := p.consume()
	out = append(out, &ast.Token{SrcLoc: first.Source, Text: first.Text})
	for p.ts.LA(1) == lexer.COMMA {
		p.ts.Consume() // COMMA
		if p.ts.LA(1) != lexer.IDENTIFIER {
			p.reportError(p.ts.LT(1), "expected IDENTIFIER after COMMA in type list but found %s", p.ts.LA(1))
			return nil
		}
		nxt := p.consume()
		out = append(out, &ast.Token{SrcLoc: nxt.Source, Text: nxt.Text})
	}
	return out
}

// parseIdentifier parses the `identifier` rule from the grammar:
//
//	identifier
//	    : IDENTIFIER | HEX_LITERAL | BOOLEAN_LITERAL | NULL_LITERAL
//	    | COORD_LITERAL | MAPZONE_LITERAL | TYPE_ARRAY | SWITCH_TYPE
//	    | DEF_TYPE | DEFAULT
//	    ;
//
// All ten token types contribute their .Text to the resulting Identifier.
func (p *Parser) parseIdentifier() *ast.Identifier {
	if !isIdentifierStart(p.ts.LA(1)) {
		p.reportError(p.ts.LT(1), "expected identifier but found %s", p.ts.LA(1))
		return nil
	}
	tok := p.consume()
	return &ast.Identifier{SrcLoc: tok.Source, Text: tok.Text}
}

// parseAdvancedIdentifier parses the `advancedIdentifier` rule:
//
//	advancedIdentifier
//	    : identifier
//	    | IF | ELSE | WHILE | RETURN | CALC
//	    ;
//
// Same as parseIdentifier plus the extra keyword tokens.
func (p *Parser) parseAdvancedIdentifier() *ast.Identifier {
	if !isAdvancedIdentifierStart(p.ts.LA(1)) {
		p.reportError(p.ts.LT(1), "expected (advanced) identifier but found %s", p.ts.LA(1))
		return nil
	}
	tok := p.consume()
	return &ast.Identifier{SrcLoc: tok.Source, Text: tok.Text}
}

// isIdentifierStart reports whether the given token type is a valid
// first token for the `identifier` production.
func isIdentifierStart(tt lexer.TokenType) bool {
	switch tt {
	case lexer.IDENTIFIER,
		lexer.HEX_LITERAL,
		lexer.BOOLEAN_LITERAL,
		lexer.NULL_LITERAL,
		lexer.COORD_LITERAL,
		lexer.MAPZONE_LITERAL,
		lexer.TYPE_ARRAY,
		lexer.SWITCH_TYPE,
		lexer.DEF_TYPE,
		lexer.DEFAULT:
		return true
	}
	return false
}

// isAdvancedIdentifierStart reports whether the given token type is a
// valid first token for `advancedIdentifier`.
func isAdvancedIdentifierStart(tt lexer.TokenType) bool {
	if isIdentifierStart(tt) {
		return true
	}
	switch tt {
	// No INTEGER_LITERAL: a number is no name after `$`, `%` or `^` in the
	// grammar of the jar this pin runs (the later TypeScript grammar added
	// it). RUN: `def_int $5 = 5;` is the syntax error "no viable alternative
	// at input 'def_int $5'" at the 5, `%5 = 1;` and `[proc,t](int $5)`
	// likewise (testdata/vectors245.2 e-l-tok-29, e-l-id-08, e-l-id-param);
	// goscape compiled the first and the last.
	case lexer.IF, lexer.ELSE, lexer.WHILE, lexer.RETURN, lexer.CALC:
		return true
	}
	return false
}
