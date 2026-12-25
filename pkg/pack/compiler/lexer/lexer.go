package lexer

// Lexer scans RuneScript source bytes into a token stream. Mirrors
// antlr4ng's Lexer surface enough that the NAI-204 parser can plug
// in CommonTokenStream-equivalent consumption.
//
// One source = one Lexer = one goroutine. Lexer is NOT goroutine-safe.
// Callers that need parallel lex (e.g. compile farm) construct one
// Lexer per source goroutine.
type Lexer struct {
	input      string
	sourceName string

	pos  int // current byte offset (next unread)
	line int // 1-based line of pos
	col  int // 0-based column of pos (antlr convention)

	depth int // string-interpolation nesting (.g4 @members)
	modes []mode

	listeners  []ErrorListener
	tokenIndex int // 0-based; next-emitted token's Index

	// errorAt holds, for each error reported, the number of tokens emitted
	// before it: the index of the token the lexer was reading for.
	errorAt []LexError
	// madeEmpty: the token made last had no text (and was not EOF).
	madeEmpty bool

	// lineColAt's scan so far: the next offset to read and the line and
	// column counted up to it. lcLine 0 means no scan yet.
	lcNext, lcLine, lcCol int
}

// mode is the lexer-mode enum. The stack is owned by Lexer and starts
// with modeDefault at the bottom.
type mode int

const (
	modeDefault mode = iota
	modeString
)

// NewLexer constructs a Lexer for the given source string. sourceName
// is attached to every emitted Token's Source.Name (and to
// ErrorListener.SyntaxError calls) — typically the file path. Pass
// "<source>" for in-memory inputs to mirror TS ScriptParser convention.
func NewLexer(input, sourceName string) *Lexer {
	return NewLexerAt(input, sourceName, 1, 0)
}

// NewLexerAt constructs a Lexer with the position counters initialised to
// (lineBase, colBase). All emitted tokens are reported as if the input
// started at that position — used for sub-expression re-parsers
// (TS AstBuilder lineOffset/columnOffset) so the parsed AST's sources map
// back to the host call site instead of (1, 1) within the re-parsed string.
//
// lineBase is 1-based; colBase is 0-based to match the lexer's internal
// convention (callers convert col → col+1 before makeToken). To mirror the
// TS pattern from src/compiler/semantics/TypeChecking.ts parseConstantExpression
// (HEAD b8c3388), pass (callSite.Line, callSite.Column-1).
func NewLexerAt(input, sourceName string, lineBase, colBase int) *Lexer {
	return &Lexer{
		input:      input,
		sourceName: sourceName,
		line:       lineBase,
		col:        colBase,
		modes:      []mode{modeDefault},
	}
}

// AddErrorListener registers l to receive SyntaxError callbacks. Order
// of registration is preserved across multiple listeners.
func (lx *Lexer) AddErrorListener(l ErrorListener) {
	lx.listeners = append(lx.listeners, l)
}

// RemoveErrorListeners drops all registered listeners. Mirrors TS
// `lexer.removeErrorListeners()` pattern from ScriptParser.invokeParser.
func (lx *Lexer) RemoveErrorListeners() {
	lx.listeners = nil
}

// currentMode returns the top of the mode stack.
func (lx *Lexer) currentMode() mode {
	return lx.modes[len(lx.modes)-1]
}

// pushMode pushes m on top of the mode stack.
func (lx *Lexer) pushMode(m mode) {
	lx.modes = append(lx.modes, m)
}

// popMode pops the top mode. The bottom modeDefault is never popped on
// well-formed inputs; error recovery may force-pop on unterminated
// strings (see NAI-203-D-LEXER-ERROR-RECOVERY).
func (lx *Lexer) popMode() {
	lx.modes = lx.modes[:len(lx.modes)-1]
}

// reportError fires SyntaxError on every registered listener. line and
// column are 1-based (callers convert from internal 0-based col).
func (lx *Lexer) reportError(line, column int, msg string) {
	at := lx.tokenIndex
	if lx.madeEmpty {
		// reported right after an empty token made on the way (the text of a
		// string that ends at once): the reference's lexer makes no such
		// token, and reports while reading for the one in its place
		at--
	}
	lx.errorAt = append(lx.errorAt, LexError{Line: line, Column: column, TokenIndex: at})
	for _, l := range lx.listeners {
		l.SyntaxError(lx.sourceName, line, column, msg)
	}
}

// LexError is where the lexer reported an error: the position, and the index
// (Token.Index) of the token it was on its way to when it did — the token
// whose reading makes the reference's lexer, which reads on demand, report
// it.
type LexError struct {
	Line, Column int
	TokenIndex   int
}

// Errors returns the errors reported so far, in the order reported.
func (lx *Lexer) Errors() []LexError { return lx.errorAt }

// NextToken returns the next token. At EOF, returns EOF repeatedly —
// callers don't need to test pos themselves.
//
// Dispatch chooses between modeDefault (lexer_default.go:nextDefault)
// and modeString (lexer_string.go:nextString) based on the mode stack
// top. The two dispatch functions are responsible for advancing pos
// and (where applicable) line/col.
//
// NAI-203-D-LEXER-ERROR-RECOVERY: EOF inside modeString fires
// SyntaxError once and resets the mode stack to modeDefault before
// emitting EOF.
func (lx *Lexer) NextToken() Token {
	lx.madeEmpty = false
	if lx.pos >= len(lx.input) {
		if lx.currentMode() == modeString {
			// NAI-203-D-LEXER-ERROR-RECOVERY: EOF inside string. Fire
			// SyntaxError once, drop mode stack to modeDefault.
			lx.reportError(lx.line, lx.col+1, "unterminated string literal at EOF")
			lx.modes = []mode{modeDefault}
			lx.depth = 0
		}
		return lx.makeToken(EOF, lx.pos, lx.pos-1, "", lx.line, lx.col+1, lx.line, lx.col+1)
	}
	switch lx.currentMode() {
	case modeDefault:
		return lx.nextDefault()
	case modeString:
		return lx.nextString()
	default:
		panic("lexer: unknown mode")
	}
}

// makeToken constructs a Token with all bookkeeping fields filled and
// advances tokenIndex. start/stop are byte offsets into input; startLn,
// startCol are 1-based start position; endLn/endCol are 1-based end
// (inclusive — pointing at the LAST consumed character). For zero-text
// tokens (EOF), stop = start - 1.
//
// Internal callers convert from 0-based col (lexer state) to 1-based
// before calling makeToken.
func (lx *Lexer) makeToken(tt TokenType, start, stop int, text string, startLn, startCol, endLn, endCol int) Token {
	tok := Token{
		Type:    tt,
		Channel: ChannelDefault,
		Text:    text,
		Start:   start,
		Stop:    stop,
		Index:   lx.tokenIndex,
		Source: NodeSourceLocation{
			Name:      lx.sourceName,
			Line:      startLn,
			Column:    startCol,
			EndLine:   endLn,
			EndColumn: endCol,
		},
	}
	lx.tokenIndex++
	lx.madeEmpty = text == "" && tt != EOF
	return tok
}
