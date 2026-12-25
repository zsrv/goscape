package lexer

import (
	"strings"
	"unicode/utf8"
)

// nextDefault is the DEFAULT-mode token dispatcher. Returns the next
// token (possibly hidden-channel). EOF when pos >= len(input).
//
// Algorithm: longest-match-then-declaration-order. Routes by first-char
// equivalence class to candidate rules, then materializes longest-match
// where the class admits multiple rules. See spec §5.5 for full
// dispatch table.
//
// This file lands incrementally:
//
//	T5  — whitespace, line comment, block comment (this commit)
//	T6  — symbols (single+multi char) + CHAR_LITERAL
//	T7  — identifier + keyword + suffix-keyword (§5.5.2)
//	T8  — numeric-or-identifier dispatch (§5.5.1)
//	T10 — String-mode wiring + GT semantic action (depth>0 → STRING_EXPR_END + popMode)
//	T11 — error recovery (unterminated comment, etc.)
func (lx *Lexer) nextDefault() Token {
	c := lx.input[lx.pos]

	// Whitespace run (.g4:75)
	if isWhitespace(c) {
		return lx.consumeWhitespace()
	}

	// Comments (.g4:59-60)
	if c == '/' && lx.pos+1 < len(lx.input) {
		next := lx.input[lx.pos+1]
		if next == '/' {
			return lx.consumeLineComment()
		}
		// `/*` without a `*/` behind it is no comment: BLOCK_COMMENT : '/*'
		// .*? '*/' does not match, and the reference's lexer makes the two
		// characters a DIV and a MUL and lexes on (RUN: the parser then
		// reports the `/`; goscape used to swallow the rest of the file as
		// an "unterminated block comment").
		if next == '*' && strings.Contains(lx.input[lx.pos+2:], "*/") {
			return lx.consumeBlockComment()
		}
	}

	// CHAR_LITERAL (.g4:55)
	if c == '\'' {
		return lx.consumeCharLiteral()
	}

	// QUOTE_OPEN — String mode entry (.g4:73). T9 wires the body;
	// for T6, just emit the token and push mode.
	if c == '"' {
		return lx.consumeQuoteOpen()
	}

	// Symbols with multi-char extensions (longest-match within family)
	if c == '>' {
		return lx.consumeGt()
	}
	if c == '<' {
		return lx.consumeLt()
	}
	if c == '.' {
		// .% (DOTMOD, line 21) or . (single-char IDENTIFIER — handled in T7).
		if lx.pos+1 < len(lx.input) && lx.input[lx.pos+1] == '%' {
			start := lx.pos
			startLn, startCol := lx.line, lx.col
			lx.advance(2)
			return lx.makeToken(DOTMOD, start, lx.pos-1, ".%", startLn, startCol+1, lx.line, lx.col)
		}
		// fall through to identifier path below
	}

	// COLON — special-case because it's in identifier class AND has its
	// own token. Longest-match: ':' followed by an id-class char starts
	// an IDENTIFIER run (.g4:74 beats :10 when the run is longer).
	// Bare ':' falls to singleCharSymbol and emits COLON.
	if c == ':' {
		if lx.pos+1 < len(lx.input) && isIdentChar(lx.input[lx.pos+1]) {
			// Fall through to identifier dispatch below.
		} else {
			start := lx.pos
			startLn, startCol := lx.line, lx.col
			lx.advance(1)
			return lx.makeToken(COLON, start, start, ":", startLn, startCol+1, startLn, startCol+1)
		}
	}

	// Single-char symbols (no id-class overlap)
	if tt, ok := singleCharSymbol(c); ok {
		start := lx.pos
		startLn, startCol := lx.line, lx.col
		lx.advance(1)
		return lx.makeToken(tt, start, start, string(c), startLn, startCol+1, startLn, startCol+1)
	}

	// PLUS / MINUS — special-case because they're in identifier class
	// AND have their own token. For T6: if standalone (no id-class
	// follow), emit single-char. T7+ extends with id-path routing.
	if c == '+' {
		if lx.pos+1 < len(lx.input) && isIdentChar(lx.input[lx.pos+1]) {
			// Fall through to identifier dispatch — T7 lands the code.
		} else {
			start := lx.pos
			startLn, startCol := lx.line, lx.col
			lx.advance(1)
			return lx.makeToken(PLUS, start, start, "+", startLn, startCol+1, startLn, startCol+1)
		}
	}
	if c == '-' {
		// If followed by digit → INTEGER_LITERAL with leading `-` (T8).
		// Otherwise MINUS.
		if lx.pos+1 < len(lx.input) && isDigit(lx.input[lx.pos+1]) {
			// Fall through to numeric dispatch — T8 lands the code.
		} else {
			start := lx.pos
			startLn, startCol := lx.line, lx.col
			lx.advance(1)
			return lx.makeToken(MINUS, start, start, "-", startLn, startCol+1, startLn, startCol+1)
		}
	}

	// Numeric-or-identifier dispatch (.g4 INTEGER/HEX/BIN/COORD/MAPZONE
	// + IDENTIFIER overlap on digit start). Per §5.5.1 worked-example
	// table: tentatively try each numeric candidate + identifier, pick
	// longest then declaration order.
	//
	// Also catches the `-`+digit fall-through from the MINUS branch above
	// (that branch does not return when pos+1 is a digit).
	if isDigit(c) || (c == '-' && lx.pos+1 < len(lx.input) && isDigit(lx.input[lx.pos+1])) {
		return lx.consumeNumericOrIdentifier()
	}

	// Identifier-class dispatch (.g4 IDENTIFIER charclass [a-zA-Z0-9_+.:]).
	// Per §5.5 steps 4-8: digit starts route to numeric dispatch above;
	// letter/_ starts route to identifier-or-keyword here. Symbol-class
	// chars (+ . :) are id-class too; the prior checks already routed them.
	if isLetterOrUnderscore(c) || c == '+' || c == '.' || c == ':' {
		return lx.consumeIdentifierOrKeyword()
	}

	// NAI-203-D-LEXER-ERROR-RECOVERY: hand-coded recovery for
	// unrecognized characters. Antlr4ng's DefaultErrorStrategy.recover
	// would synthesize an error token and skip one char; we do the
	// same but emit through the SyntaxError listener path. The byte
	// is consumed; lex restarts from the next byte. If at EOF after
	// consumption, emit EOF.
	startLn, startCol := lx.line, lx.col
	r, size := utf8.DecodeRuneInString(lx.input[lx.pos:])
	lx.reportError(startLn, startCol+1, "unrecognized character: "+string(r))
	lx.advance(size)
	if lx.pos >= len(lx.input) {
		return lx.makeToken(EOF, lx.pos, lx.pos-1, "", lx.line, lx.col+1, lx.line, lx.col+1)
	}
	return lx.NextToken()
}

// isWhitespace mirrors .g4 WHITESPACE charclass: [ \t\n\r].
func isWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// consumeQuoteOpen emits QUOTE_OPEN, increments depth, pushes
// modeString. The String-mode body is wired in T9.
func (lx *Lexer) consumeQuoteOpen() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	lx.advance(1)
	lx.depth++
	lx.pushMode(modeString)
	return lx.makeToken(QUOTE_OPEN, start, start, `"`, startLn, startCol+1, startLn, startCol+1)
}

// consumeGt handles `>` — GTE if followed by `=`, otherwise GT. Per
// .g4:31 semantic action: if depth > 0, retype to STRING_EXPR_END and
// popMode (closing an interpolation expression inside a string).
func (lx *Lexer) consumeGt() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	if lx.pos+1 < len(lx.input) && lx.input[lx.pos+1] == '=' {
		lx.advance(2)
		return lx.makeToken(GTE, start, start+1, ">=", startLn, startCol+1, startLn, startCol+2)
	}
	lx.advance(1)
	// .g4:31 semantic action: if depth > 0, retype to STRING_EXPR_END
	// and popMode (we're closing an interpolation expression that's
	// inside a string).
	if lx.depth > 0 {
		lx.popMode()
		return lx.makeToken(STRING_EXPR_END, start, start, ">", startLn, startCol+1, startLn, startCol+1)
	}
	return lx.makeToken(GT, start, start, ">", startLn, startCol+1, startLn, startCol+1)
}

// consumeLt handles `<` — LTE if followed by `=`, otherwise LT. In
// DEFAULT mode the bare `<` is NOT STRING_EXPR_START (that lives in
// String mode only).
func (lx *Lexer) consumeLt() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	if lx.pos+1 < len(lx.input) && lx.input[lx.pos+1] == '=' {
		lx.advance(2)
		return lx.makeToken(LTE, start, start+1, "<=", startLn, startCol+1, startLn, startCol+2)
	}
	lx.advance(1)
	return lx.makeToken(LT, start, start, "<", startLn, startCol+1, startLn, startCol+1)
}

// singleCharSymbol maps an unambiguous single-byte symbol char to its
// TokenType. Returns ok=false for chars that belong to multi-char
// families (>, <, ., +, -) or to other dispatch paths.
func singleCharSymbol(c byte) (TokenType, bool) {
	switch c {
	case '(':
		return LPAREN, true
	case ')':
		return RPAREN, true
	case ';':
		return SEMICOLON, true
	case ',':
		return COMMA, true
	case '[':
		return LBRACK, true
	case ']':
		return RBRACK, true
	case '{':
		return LBRACE, true
	case '}':
		return RBRACE, true
	case '*':
		return MUL, true
	case '/':
		return DIV, true
	case '%':
		return MOD, true
	case '&':
		return AND, true
	case '|':
		return OR, true
	case '=':
		return EQ, true
	case '!':
		return EXCL, true
	case '$':
		return DOLLAR, true
	case '^':
		return CARET, true
	case '~':
		return TILDE, true
	case '@':
		return AT, true
	}
	return 0, false
}

// consumeCharLiteral handles `'X'` where X is one character other than a
// quote, a backslash or a line end, or one of the escapes \\ and \':
//
//	CHAR_LITERAL : '\'' (CharEscapeSequence | ~['\\\r\n]) '\'' ;
//
// Anything else after the opening quote is no token at all in the reference
// — a char literal is the only rule that starts with a quote — but a lexer
// error at the quote ("token recognition error at: …"), after which ANTLR's
// lexer goes on behind the character it could not take: two quotes in a row
// are both lost, `'ab'` loses `'ab` and meets the closing quote as the start
// of another error. goscape used to make a CHAR_LITERAL token of the broken
// text and leave it to the parser, which put the parser's errors where the
// reference has none (RUN: a def_char initialized with two quotes and a
// letter, fixture vector m2-03728).
func (lx *Lexer) consumeCharLiteral() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	rest := lx.input[start:]
	// n: the length of a well-formed literal, or 0; bad: the offset of the
	// character the rule cannot take
	n, bad := 0, 1
	switch {
	case len(rest) < 2:
	case rest[1] == '\\':
		bad = 2
		if len(rest) > 2 && (rest[2] == '\\' || rest[2] == '\'') {
			if bad = 3; len(rest) > 3 && rest[3] == '\'' {
				n = 4
			}
		}
	case rest[1] == '\'' || rest[1] == '\r' || rest[1] == '\n':
	default:
		// one character, of however many bytes (`'é'` is a char literal in
		// the reference: RUN, it compiles to PUSH_CONSTANT_INT 233)
		_, size := utf8.DecodeRuneInString(rest[1:])
		if bad = 1 + size; len(rest) > bad && rest[bad] == '\'' {
			n = bad + 1
		}
	}
	if n > 0 {
		lx.advance(n)
		stop := lx.pos - 1
		endLn, endCol := lx.lineColAt(stop)
		return lx.makeToken(CHAR_LITERAL, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
	}
	lx.reportError(startLn, startCol+1, "unterminated char literal")
	if bad < len(rest) {
		_, size := utf8.DecodeRuneInString(rest[bad:])
		bad += size
	}
	lx.advance(min(bad, len(rest)))
	return lx.NextToken()
}

// isDigit mirrors .g4 fragment Digit: [0-9].
func isDigit(c byte) bool {
	return c >= '0' && c <= '9'
}

// isLetterOrUnderscore returns true for the id-class start chars
// [a-zA-Z_].
func isLetterOrUnderscore(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

// consumeIdentifierOrKeyword implements §5.5.2 of the spec. Consumes
// the maximal IDENTIFIER run, then classifies:
//  1. Exact-match keyword/literal (declaration order line 37-56 in .g4
//     wins ties over IDENTIFIER line 74).
//  2. Suffix-pattern keyword (TYPE_ARRAY / DEF_TYPE / SWITCH_TYPE,
//     lines 44-46).
//  3. Else IDENTIFIER.
func (lx *Lexer) consumeIdentifierOrKeyword() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	for lx.pos < len(lx.input) && isIdentChar(lx.input[lx.pos]) {
		lx.advance(1)
	}
	stop := lx.pos - 1
	endLn, endCol := lx.lineColAt(stop)
	text := lx.input[start:lx.pos]

	tt := classifyIdentifierRun(text)
	return lx.makeToken(tt, start, stop, text, startLn, startCol+1, endLn, endCol+1)
}

// classifyIdentifierRun applies §5.5.2 disambiguation. Pure function on
// the matched text — no Lexer state.
func classifyIdentifierRun(text string) TokenType {
	switch text {
	case "if":
		return IF
	case "else":
		return ELSE
	case "while":
		return WHILE
	case "case":
		return CASE
	case "default":
		return DEFAULT
	case "return":
		return RETURN
	case "calc":
		return CALC
	case "true", "false":
		return BOOLEAN_LITERAL
	case "null":
		return NULL_LITERAL
	}

	// TYPE_ARRAY (`IDENTIFIER 'array'`) is declared before DEF_TYPE and
	// SWITCH_TYPE in the grammar of the bundled runescript 0.9.7
	// (RuneScriptLexer.g4: TYPE_ARRAY, DEF_TYPE, SWITCH_TYPE in that order),
	// and of two rules matching the same text the earlier wins:
	// `def_intarray`, `def_array` and `switch_intarray` are TYPE_ARRAY
	// tokens, not a declaration or a switch (RUN: `def_intarray $v;` is
	// "missing ';' at '$'").
	if isTypeArrayText(text) {
		return TYPE_ARRAY
	}
	if strings.HasPrefix(text, "def_") && len(text) > 4 {
		return DEF_TYPE
	}
	if strings.HasPrefix(text, "switch_") && len(text) > 7 {
		return SWITCH_TYPE
	}

	return IDENTIFIER
}

// isTypeArrayText reports whether a whole identifier-class run matches
// TYPE_ARRAY: at least one identifier character and then `array`.
func isTypeArrayText(text string) bool {
	return len(text) > 5 && strings.HasSuffix(text, "array")
}

// isIdentChar mirrors .g4 IDENTIFIER charclass: [a-zA-Z0-9_+.:].
func isIdentChar(c byte) bool {
	return (c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') ||
		c == '_' || c == '+' || c == '.' || c == ':'
}

// consumeNumericOrIdentifier implements §5.5.1 of the spec. Tentatively
// matches every candidate (TYPE_ARRAY, INTEGER, HEX, BIN, COORD, MAPZONE,
// IDENTIFIER) at lx.pos, picks the longest, breaks ties by .g4 declaration order
// (TokenType comparison, lower value = earlier declaration = wins).
//
// Precondition: lx.input[lx.pos] is [0-9] OR `-` followed by [0-9].
func (lx *Lexer) consumeNumericOrIdentifier() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col

	// IDENTIFIER candidate — maximal id-class run starting at pos.
	// `-` is NOT in id class, so if pos starts with `-`, IDENTIFIER
	// candidate length is zero.
	identLen := 0
	if lx.input[lx.pos] != '-' {
		idEnd := lx.pos
		for idEnd < len(lx.input) && isIdentChar(lx.input[idEnd]) {
			idEnd++
		}
		identLen = idEnd - lx.pos
	}

	// a digit-led run ending in `array` is a TYPE_ARRAY too (`5array`), the
	// rule being declared before the literals (by reading the grammar; the
	// sources run do not tell the two tokens apart)
	typeArrayLen := 0
	if isTypeArrayText(lx.input[lx.pos : lx.pos+identLen]) {
		typeArrayLen = identLen
	}

	hexLen := matchHex(lx.input, lx.pos)
	binLen := matchBin(lx.input, lx.pos)
	coordLen := matchCoord(lx.input, lx.pos)
	mapzoneLen := matchMapzone(lx.input, lx.pos)
	integerLen := matchInteger(lx.input, lx.pos)

	type cand struct {
		tt     TokenType
		length int
	}
	// Listed in .g4 declaration order; tie-breaking prefers the first
	// entry with the winning length (lower TokenType value = earlier decl).
	candidates := []cand{
		{TYPE_ARRAY, typeArrayLen},
		{INTEGER_LITERAL, integerLen},
		{HEX_LITERAL, hexLen},
		{BIN_LITERAL, binLen},
		{COORD_LITERAL, coordLen},
		{MAPZONE_LITERAL, mapzoneLen},
		{IDENTIFIER, identLen},
	}
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.length > best.length || (c.length == best.length && c.tt < best.tt) {
			best = c
		}
	}

	for i := 0; i < best.length; i++ {
		lx.advance(1)
	}
	stop := lx.pos - 1
	endLn, endCol := lx.lineColAt(stop)
	return lx.makeToken(best.tt, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
}

// matchHex returns the byte-length of a HEX_LITERAL starting at pos, or
// 0 if none. Pattern: 0[xX][0-9a-fA-F]+.
func matchHex(input string, pos int) int {
	if pos+1 >= len(input) || input[pos] != '0' {
		return 0
	}
	if input[pos+1] != 'x' && input[pos+1] != 'X' {
		return 0
	}
	end := pos + 2
	for end < len(input) && isHexDigit(input[end]) {
		end++
	}
	if end == pos+2 {
		// No hex digits after the prefix — not a valid HEX_LITERAL.
		return 0
	}
	return end - pos
}

// matchBin returns the byte-length of a BIN_LITERAL starting at pos, or
// 0 if none. Pattern: 0[bB][01]+.
func matchBin(input string, pos int) int {
	if pos+1 >= len(input) || input[pos] != '0' {
		return 0
	}
	if input[pos+1] != 'b' && input[pos+1] != 'B' {
		return 0
	}
	end := pos + 2
	for end < len(input) && (input[end] == '0' || input[end] == '1') {
		end++
	}
	if end == pos+2 {
		// No binary digits after the prefix — not a valid BIN_LITERAL.
		return 0
	}
	return end - pos
}

// matchInteger returns the byte-length of an INTEGER_LITERAL starting at
// pos, or 0 if none. Pattern: -? [0-9]+.
func matchInteger(input string, pos int) int {
	p := pos
	if p < len(input) && input[p] == '-' {
		p++
	}
	digitStart := p
	for p < len(input) && isDigit(input[p]) {
		p++
	}
	if p == digitStart {
		// No digits — not a valid INTEGER_LITERAL.
		return 0
	}
	return p - pos
}

// matchCoord returns the byte-length of a COORD_LITERAL (5-group
// digit run separated by underscores) starting at pos, or 0 if none.
func matchCoord(input string, pos int) int {
	return matchUnderscoreGroups(input, pos, 5)
}

// matchMapzone returns the byte-length of a MAPZONE_LITERAL (3-group
// digit run) starting at pos, or 0 if none.
func matchMapzone(input string, pos int) int {
	return matchUnderscoreGroups(input, pos, 3)
}

// matchUnderscoreGroups returns the byte-length of exactly n digit-groups
// separated by underscores, or 0 if the input at pos doesn't match.
// Each group must contain at least one digit.
func matchUnderscoreGroups(input string, pos int, n int) int {
	p := pos
	for i := range n {
		groupStart := p
		for p < len(input) && isDigit(input[p]) {
			p++
		}
		if p == groupStart {
			// Empty digit group — no match.
			return 0
		}
		if i < n-1 {
			// Expect underscore separator between groups.
			if p >= len(input) || input[p] != '_' {
				return 0
			}
			p++
		}
	}
	return p - pos
}

// isHexDigit returns true for [0-9a-fA-F].
func isHexDigit(c byte) bool {
	return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// consumeWhitespace consumes [ \t\n\r]+ from pos and emits one
// WHITESPACE token on the hidden channel.
func (lx *Lexer) consumeWhitespace() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	for lx.pos < len(lx.input) && isWhitespace(lx.input[lx.pos]) {
		lx.advance(1)
	}
	stop := lx.pos - 1
	endLn, endCol := lx.lineColAt(stop)
	t := lx.makeToken(WHITESPACE, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
	t.Channel = ChannelHidden
	return t
}

// consumeLineComment consumes // ... (\n | EOF) and emits one
// LINE_COMMENT token on the hidden channel. The trailing line feed is
// INCLUDED in Text per .g4 rule `'//' .*? ('\n' | EOF)`. A carriage return
// does not end the comment: one that is not followed by a line feed leaves
// the rest of its line inside it, as in the reference.
func (lx *Lexer) consumeLineComment() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	// Consume `//`
	lx.advance(2)
	// Consume to first line terminator inclusive or to EOF
	for lx.pos < len(lx.input) {
		c := lx.input[lx.pos]
		lx.advance(1)
		if c == '\n' {
			break
		}
	}
	stop := lx.pos - 1
	endLn, endCol := lx.lineColAt(stop)
	t := lx.makeToken(LINE_COMMENT, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
	t.Channel = ChannelHidden
	return t
}

// consumeBlockComment consumes /* ... */ (non-greedy) and emits one
// BLOCK_COMMENT token on the hidden channel. Unterminated comment
// (EOF before */) emits SyntaxError and emits the partial range
// (NAI-203-D-LEXER-ERROR-RECOVERY — formalized in T11).
func (lx *Lexer) consumeBlockComment() Token {
	start := lx.pos
	startLn, startCol := lx.line, lx.col
	// Consume `/*`
	lx.advance(2)
	// Scan for `*/`
	closed := false
	for lx.pos+1 < len(lx.input) {
		if lx.input[lx.pos] == '*' && lx.input[lx.pos+1] == '/' {
			lx.advance(2)
			closed = true
			break
		}
		lx.advance(1)
	}
	if !closed {
		// NAI-203-D-LEXER-ERROR-RECOVERY: consume the tail to EOF,
		// emit SyntaxError, and emit the partial BLOCK_COMMENT on
		// hidden channel.
		for lx.pos < len(lx.input) {
			lx.advance(1)
		}
		lx.reportError(startLn, startCol+1, "unterminated block comment")
	}
	stop := lx.pos - 1
	endLn, endCol := lx.lineColAt(stop)
	t := lx.makeToken(BLOCK_COMMENT, start, stop, lx.input[start:lx.pos], startLn, startCol+1, endLn, endCol+1)
	t.Channel = ChannelHidden
	return t
}

// advance consumes n bytes from input, updating pos/line/col. A line feed
// starts a line (line++ / col=0) and nothing else does: the reference's
// ANTLR lexer counts lines on '\n' alone, so a carriage return — before a
// line feed or on its own — is one more column of the line it is on (RUN:
// "[proc,t]\rdef_int $x = \"a\";" reports at 1:23; goscape used to start a
// line at a bare '\r' and said 2:14). Every other character advances col by
// 1 whatever its width: a tab is one column, and so is a character of
// several UTF-8 bytes — the reference's lexer reads code points, so its
// columns count them
// (RUN against the bundled runescript 0.9.7: in `mes("é");foo(1);` and in
// `mes("😀");foo(1);` the unknown `foo` is reported at column 10). The
// bytes that continue a character (10xxxxxx) therefore add nothing; col
// used to count every byte.
func (lx *Lexer) advance(n int) {
	for i := 0; i < n && lx.pos < len(lx.input); i++ {
		c := lx.input[lx.pos]
		switch {
		case c == '\n':
			lx.line++
			lx.col = 0
			lx.pos++
		default:
			if !isUTF8Continuation(c) {
				lx.col++
			}
			lx.pos++
		}
	}
}

// isUTF8Continuation reports whether c is a byte that continues a UTF-8
// sequence rather than starting a character.
func isUTF8Continuation(c byte) bool {
	return c&0xC0 == 0x80
}

// lineColAt returns the 1-based line and (effectively 0-based-then-
// adjusted) column of byte offset `at`. Used to compute the end line and end
// column of a token.
//
// It is asked about every token, in source order, so the scan is kept and
// taken up where the last call left it (lcNext, lcLine, lcCol); an offset
// before that point starts over. A scan from the start per token made lexing
// quadratic in the file's length — four fifths of a compile of the reference
// content's engine.rs2.
func (lx *Lexer) lineColAt(at int) (line, col int) {
	if at < 0 {
		return 1, 0
	}
	if lx.lcLine == 0 || at < lx.lcNext-1 {
		lx.lcNext, lx.lcLine, lx.lcCol = 0, 1, 0
	}
	i, line, col := lx.lcNext, lx.lcLine, lx.lcCol
	for ; i <= at && i < len(lx.input); i++ {
		c := lx.input[i]
		switch c {
		case '\n':
			line++
			col = 0
		default:
			if !isUTF8Continuation(c) {
				col++
			}
		}
	}
	lx.lcNext, lx.lcLine, lx.lcCol = i, line, col
	if col > 0 {
		col--
	}
	return line, col
}
