package lexer

import "unicode/utf8"

// nextString is the modeString dispatch. Per spec §5.6 and
// RuneScriptLexer.g4:80-87.
//
// Algorithm:
//   - `"` → QUOTE_CLOSE (depth--, popMode)
//   - `<` → try STRING_P_TAG, STRING_CLOSE_TAG, STRING_TAG,
//     STRING_PARTIAL_TAG; fall through to STRING_EXPR_START
//     (T10 pushes modeDefault).
//   - else → STRING_TEXT run (escapes + non-special chars)
//
// T10 wires interpolation (STRING_EXPR_START pushes modeDefault) and
// the GT semantic action (depth>0 → STRING_EXPR_END + popMode).
// T11 wires error recovery for unterminated strings.
func (lx *Lexer) nextString() Token {
	c := lx.input[lx.pos]

	if c == '"' {
		return lx.consumeQuoteClose()
	}

	if c == '<' {
		if n := matchStringPTag(lx.input, lx.pos); n > 0 {
			return lx.emitStringMode(STRING_P_TAG, n)
		}
		if n := matchStringCloseTag(lx.input, lx.pos); n > 0 {
			return lx.emitStringMode(STRING_CLOSE_TAG, n)
		}
		if n := matchStringTag(lx.input, lx.pos); n > 0 {
			return lx.emitStringMode(STRING_TAG, n)
		}
		if n := matchStringPartialTag(lx.input, lx.pos); n > 0 {
			return lx.emitStringMode(STRING_PARTIAL_TAG, n)
		}
		return lx.consumeStringExprStart()
	}

	return lx.consumeStringText()
}

// consumeQuoteClose emits QUOTE_CLOSE, decrements depth, pops mode.
func (lx *Lexer) consumeQuoteClose() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	lx.advance(1)
	lx.depth--
	lx.popMode()
	return lx.makeToken(QUOTE_CLOSE, start, start, `"`, startLn, startCol+1, startLn, startCol+1)
}

// emitStringMode advances n bytes and emits the given TokenType as a
// String-mode token (default channel).
func (lx *Lexer) emitStringMode(tt TokenType, n int) Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	for range n {
		lx.advance(1)
	}
	stop := lx.pos - 1
	endLn, endCol := lx.lineColAt(stop)
	return lx.makeToken(tt, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
}

// consumeStringExprStart emits STRING_EXPR_START and pushes modeDefault
// (.g4:86). The inner expression is then lexed with DEFAULT-mode rules;
// the closing `>` retypes to STRING_EXPR_END via consumeGt's depth-check
// and pops back to modeString.
func (lx *Lexer) consumeStringExprStart() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	lx.advance(1)
	lx.pushMode(modeDefault)
	return lx.makeToken(STRING_EXPR_START, start, start, "<", startLn, startCol+1, startLn, startCol+1)
}

// consumeStringText emits one STRING_TEXT token per call. The token is
// EITHER a single StringEscapeSequence (`\\`, `\"`, or `\<` — 2 source
// chars) OR a run of non-special chars (stopping at `\`, `"`, `<`, or
// newline). This split mirrors TS RuneScript 0.9.4's pre-ef6636e
// STRING_TEXT grammar:
//
//	STRING_TEXT : StringEscapeSequence | ~('\\' | '"' | '<' | '\r' | '\n')+ ;
//
// (Alternation, not repetition over union — each escape is its own
// token.) NAI-221: required for byte-identical script.dat output
// against Server225_2's pinned @lostcityrs/runescript@0.9.4. Upstream
// TS 0.9.6 changes the grammar to repetition and fuses escapes with
// adjacent runs into one token; if Server225_2 ever upgrades, this
// split can be reverted.
//
// A backslash that begins no escape is the lexer's error (see below); it
// never reaches the parser.
//
// NAI-203-D-LEXER-ERROR-RECOVERY: if a non-escape run is interrupted by
// a newline, fires SyntaxError and force-pops to modeDefault so
// subsequent tokens don't all parse as String-mode garbage.
func (lx *Lexer) consumeStringText() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col

	// Branch A: a backslash. With `\\`, `\"` or `\<` it is a
	// StringEscapeSequence, emitted as its own 2-char token (NAI-221 split).
	if isStringEscapeAt(lx.input, lx.pos) {
		lx.advance(2)
		stop := lx.pos - 1
		endLn, endCol := lx.lineColAt(stop)
		return lx.makeToken(STRING_TEXT, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
	}
	// Any other backslash matches no rule of the String mode. The jar this
	// pin runs lexes with ANTLR on (the ATN of its RuneScriptLexer, dumped)
	//
	//	STRING_TEXT : StringEscapeSequence | ~["\\<\n\r]+ ;
	//	StringEscapeSequence : '\\' ["\\<] ;
	//
	// and ANTLR reports it where it stands ("token recognition error at:
	// '\b'"), drops the backslash and the character after it — a newline
	// too — and lexes on inside the string. RUN (testdata/vectors245.2
	// n-str-00, -06, -08, o-str-07, -13): `mes("a\b\c");` is two such
	// errors, at 2:7 and 2:9; `mes("a\'b");` is one — `\'` is an escape of a
	// char literal, not of a string; in `mes("a\);` the first error is the
	// `\)` at 2:7, before the line end the string then runs into; and a
	// string whose line ends in a backslash goes on on the next line.
	//
	// goscape took any `\x` as a text token and left it to the parser, which
	// accepted `\'`, reported the others after the lexer's own errors, cut a
	// character of several bytes in two — and on a backslash at the line end
	// its lexer did not advance at all: it looped, allocating tokens, until
	// the process ran out of memory.
	if lx.input[lx.pos] == '\\' {
		// the backslash and the one character after it, if there is one
		_, size := utf8.DecodeRuneInString(lx.input[lx.pos+1:])
		lx.reportError(lx.line, lx.col+1, "invalid escape in string: unsupported escape sequence: "+lx.input[lx.pos:lx.pos+1+size])
		lx.advance(1 + size)
		return lx.NextToken()
	}

	// A line end inside a string: no rule of the jar's String mode matches a
	// '\r' or a '\n', so its lexer reports "token recognition error at:
	// '\n'", drops that ONE character and goes on IN STRING MODE — the string
	// continues on the next line, up to the next `"`. RUN (testdata/vectors245.2
	// r-strnl-*): `mes("abc⏎def"); def_int $x = 99999999999;` has no parser
	// error, so the tree builder runs and the compile ends in the literal's
	// NumberFormatException. goscape left the string at the line end, lexed
	// the rest as code and rejected the source for the parser errors that
	// follow.
	if c := lx.input[lx.pos]; c == '\r' || c == '\n' {
		lx.reportError(lx.line, lx.col+1, "unterminated string literal")
		lx.advance(1)
		return lx.NextToken()
	}

	// Branch B: run of non-special chars. Stops at the next escape
	// (`\`), quote, expression-start `<`, or newline.
	hitNewline := false
	for lx.pos < len(lx.input) {
		c := lx.input[lx.pos]
		if c == '\\' || c == '"' || c == '<' {
			break
		}
		if c == '\r' || c == '\n' {
			hitNewline = true
			break
		}
		lx.advance(1)
	}
	stop := lx.pos - 1
	endLn, endCol := lx.lineColAt(stop)
	tok := lx.makeToken(STRING_TEXT, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
	// a run that stops at a line end: the line end is the next call's
	_ = hitNewline
	return tok
}

// matchStringTag — `'<' Tag ('=' ~('<' | '>')+)? '>'`.
func matchStringTag(input string, pos int) int {
	if pos >= len(input) || input[pos] != '<' {
		return 0
	}
	p := pos + 1
	tagLen := matchTag(input, p)
	if tagLen == 0 {
		return 0
	}
	p += tagLen
	if p < len(input) && input[p] == '=' {
		p++
		valStart := p
		for p < len(input) && input[p] != '<' && input[p] != '>' {
			p++
		}
		if p == valStart {
			return 0
		}
	}
	if p >= len(input) || input[p] != '>' {
		return 0
	}
	return (p + 1) - pos
}

// matchStringCloseTag — `'</' Tag '>'`.
func matchStringCloseTag(input string, pos int) int {
	if pos+1 >= len(input) || input[pos] != '<' || input[pos+1] != '/' {
		return 0
	}
	p := pos + 2
	tagLen := matchTag(input, p)
	if tagLen == 0 {
		return 0
	}
	p += tagLen
	if p >= len(input) || input[p] != '>' {
		return 0
	}
	return (p + 1) - pos
}

// matchStringPartialTag — `'<' Tag '='` (no closing >).
func matchStringPartialTag(input string, pos int) int {
	if pos >= len(input) || input[pos] != '<' {
		return 0
	}
	p := pos + 1
	tagLen := matchTag(input, p)
	if tagLen == 0 {
		return 0
	}
	p += tagLen
	if p >= len(input) || input[p] != '=' {
		return 0
	}
	return (p + 1) - pos
}

// matchStringPTag — `'<p,' ~('<' | '>')+ '>'`.
func matchStringPTag(input string, pos int) int {
	if pos+2 >= len(input) || input[pos] != '<' || input[pos+1] != 'p' || input[pos+2] != ',' {
		return 0
	}
	p := pos + 3
	valStart := p
	for p < len(input) && input[p] != '<' && input[p] != '>' {
		p++
	}
	if p == valStart {
		return 0
	}
	if p >= len(input) || input[p] != '>' {
		return 0
	}
	return (p + 1) - pos
}

// matchTag — .g4 Tag fragment: 'br' | 'col' | 'str' | 'shad' | 'u' |
// 'img' | 'gt' | 'lt'. Returns matched length or 0.
func matchTag(input string, pos int) int {
	tags := []string{"shad", "col", "str", "img", "br", "gt", "lt", "u"}
	for _, tag := range tags {
		if pos+len(tag) <= len(input) && input[pos:pos+len(tag)] == tag {
			return len(tag)
		}
	}
	return 0
}

// isStringEscapeAt reports whether input[pos:] begins a StringEscapeSequence
// of the grammar: a backslash and then a backslash, a double quote or `<`.
func isStringEscapeAt(input string, pos int) bool {
	if pos+1 >= len(input) || input[pos] != '\\' {
		return false
	}
	switch input[pos+1] {
	case '\\', '"', '<':
		return true
	}
	return false
}
