// pkg/pack/compiler/runescript/macro.go
package runescript

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// The macro pass of the reference compiler (@lostcityrs/runescript 0.9.7,
// MacroProcessor), ported statement for statement — it is a text
// preprocessor with its own idea of where comments, strings and char
// literals are, and what it does with a text follows from the order of its
// tests, not from the script grammar.
//
// Definitions are read from every file of the source tree whose name ends in
// `.macro` (parseMacroFile):
//
//	#define name, parameter, parameter
//	body
//	#enddef
//
// and every source file is run through expand before it is lexed: outside
// comments, strings and char literals, `#name` — with `(arguments)` after it
// for a macro that has parameters, and a `;` after that if there is one —
// is replaced by the macro's body, its parameters replaced by the arguments
// (applyMacroArgs), the macros used in it expanded in turn, on ONE line.
//
// The lexer, the parser and everything after them see the expanded text
// only: a diagnostic's line and column, and the lines a compiled script's
// line table holds, are positions in it. The default diagnostics handler
// prints a diagnostic that lies inside an expansion at the place of the
// `#name` in the file, followed by a NOTE naming the macro
// (macroSpans.lookup); a position after an expansion stays the expanded
// text's — on the line of a use it is shifted by what the use became, and
// below a use written over several lines it is that many lines short.
//
// Positions are the processor's: lines are counted at '\n', a column is
// 1-based and counts UTF-16 code units, and in a file a '\r' does not count.

// A macro is one definition.
type macro struct {
	name string
	// body is the lines between `#define` and `#enddef`, joined by '\n'.
	body string
	// file and line are where the `#define` is.
	file string
	line int
	args []string
	// index numbers the macros of a compile, for macroSet.
	index int
}

// A macroSet is a set of a compile's macros, a bit for each.
type macroSet []uint64

// add returns the set with m in it.
func (s macroSet) add(m *macro) macroSet {
	if grow := m.index/64 + 1 - len(s); grow > 0 {
		s = append(s, make(macroSet, grow)...)
	}
	s[m.index/64] |= 1 << (m.index % 64)
	return s
}

// union returns the set with the macros of t in it.
func (s macroSet) union(t macroSet) macroSet {
	if grow := len(t) - len(s); grow > 0 {
		s = append(s, make(macroSet, grow)...)
	}
	for i, bits := range t {
		s[i] |= bits
	}
	return s
}

func (s macroSet) remove(m *macro) { s[m.index/64] &^= 1 << (m.index % 64) }

func (s macroSet) has(m *macro) bool {
	return m.index/64 < len(s) && s[m.index/64]&(1<<(m.index%64)) != 0
}

// meets reports whether the two sets have a macro in common.
func (s macroSet) meets(t macroSet) bool {
	for i := range min(len(s), len(t)) {
		if s[i]&t[i] != 0 {
			return true
		}
	}
	return false
}

// macroTable is the macros of a compile, by name.
type macroTable struct {
	macros map[string]*macro
}

func newMacroTable() *macroTable {
	return &macroTable{macros: map[string]*macro{}}
}

// reportMacro reports an ERROR of the macro pass at file:line:column.
func reportMacro(d *diagnostics.Diagnostics, file string, line, column int, msg string, args ...any) {
	d.Report(diagnostics.NewDiagnostic(
		lexer.NodeSourceLocation{Name: file, Line: line, Column: column, EndLine: line, EndColumn: column},
		diagnostics.DiagnosticError, msg, args...))
}

// isJSSpace reports whether r is white space to a JavaScript regular
// expression's \s and to String.prototype.trim: the WhiteSpace and
// LineTerminator code points.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func jsTrimStart(s string) string { return strings.TrimLeftFunc(s, isJSSpace) }
func jsTrimEnd(s string) string   { return strings.TrimRightFunc(s, isJSSpace) }
func jsTrim(s string) string      { return strings.TrimFunc(s, isJSSpace) }

// splitLines is String.prototype.split(/\r?\n/).
func splitLines(text string) []string {
	lines := strings.Split(text, "\n")
	for i := range len(lines) - 1 {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// stripMacroLineComment is MacroProcessor.stripLineComment: the line without
// its `//` comment and without trailing white space. A `//` inside a string
// or a char literal is no comment, a backslash hides the character after it
// — and the line's last character is never looked at.
func stripMacroLineComment(line string) string {
	inString, inChar := false, false
	for i := 0; i < len(line)-1; i++ {
		c := line[i]
		switch {
		case c == '\\':
			i++
		case inString:
			if c == '"' {
				inString = false
			}
		case inChar:
			if c == '\'' {
				inChar = false
			}
		case c == '"':
			inString = true
		case c == '\'':
			inChar = true
		case c == '/' && line[i+1] == '/':
			return jsTrimEnd(line[:i])
		}
	}
	return jsTrimEnd(line)
}

// isEnddef is MacroProcessor.ENDDEF_RE, /^\s*#enddef\b/.
func isEnddef(line string) bool {
	rest, ok := strings.CutPrefix(jsTrimStart(line), "#enddef")
	return ok && (rest == "" || !isWordChar(rest[0]))
}

func isWordChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_'
}

// matchDefine is MacroProcessor.DEFINE_RE,
// /^\s*#define\s+([a-zA-Z0-9_+.:]+)\s*,(.*)$/: the name and what follows the
// comma. The comma is not optional, and `.` matches no line terminator —
// a line that has a '\r' (or U+2028, U+2029) after the comma is no
// definition.
func matchDefine(line string) (name, params string, ok bool) {
	rest, ok := strings.CutPrefix(jsTrimStart(line), "#define")
	if !ok {
		return "", "", false
	}
	after := jsTrimStart(rest)
	if len(after) == len(rest) {
		return "", "", false
	}
	end := 0
	for end < len(after) && isMacroNameChar(after[end]) {
		end++
	}
	if end == 0 {
		return "", "", false
	}
	params, ok = strings.CutPrefix(jsTrimStart(after[end:]), ",")
	if !ok || strings.ContainsAny(params, "\r\n  ") {
		return "", "", false
	}
	return after[:end], params, true
}

// parseMacroFile is MacroProcessor.parseMacroFile: it adds the definitions
// of the file at path to table and reports what is wrong with them.
//
// A definition starts at a line `#define name, parameters` and ends at the
// next line that starts with `#enddef`; both are looked for in the line
// without its `//` comment. Everything between is the body, comments
// included, and nothing in it is looked at — a `#define` there is text.
// Outside a definition every other line is skipped without a word. The
// first definition of a name is the one that counts.
func parseMacroFile(path string, table *macroTable, d *diagnostics.Diagnostics) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	lines := splitLines(string(content))
	inDefine, name, params, defineLine := false, "", "", 0
	var body []string
	for i, line := range lines {
		stripped := stripMacroLineComment(line)
		if inDefine {
			if !isEnddef(stripped) {
				body = append(body, line)
				continue
			}
			if _, defined := table.macros[name]; defined {
				reportMacro(d, path, defineLine, 1, "Macro '%s' is already defined.", name)
			} else {
				var args []string
				for arg := range strings.SplitSeq(jsTrim(params), ",") {
					if arg = jsTrim(arg); arg != "" {
						args = append(args, arg)
					}
				}
				table.macros[name] = &macro{name: name, body: strings.Join(body, "\n"), file: path, line: defineLine, args: args, index: len(table.macros)}
			}
			inDefine, body = false, nil
			continue
		}
		if isEnddef(stripped) {
			reportMacro(d, path, i+1, 1, "Encountered #enddef without a matching #define.")
			continue
		}
		if n, p, ok := matchDefine(stripped); ok {
			inDefine, name, params, defineLine, body = true, n, p, i+1, nil
		}
	}
	if inDefine {
		reportMacro(d, path, defineLine, 1, "Macro '%s' is missing a closing #enddef.", name)
	}
	return nil
}

// A macroSpan is where, in a file's expanded text, the expansion of one
// `#name` of the file lies, and where that `#name` is in the file.
type macroSpan struct {
	startLine, startColumn, endLine, endColumn int
	callSiteLine, callSiteColumn               int
	argValues                                  []string
	macro                                      *macro
}

// The reference puts no bound on what an expansion costs: macros that use
// macros can make a text, or a number of expansions, that doubles with every
// macro, and the reference goes on until V8 gives up in one of its ways.
// goscape gives up where V8 does, with V8's words, wherever that is a fixed
// place — and counts a text it will not need instead of making it:
//
//   - a string longer than V8 makes one: the join that would make it throws
//     RangeError "Invalid string length" (RUN: 26 macros, each using the
//     next twice, the last a 16-character comment — the throw after a
//     minute and a half);
//   - a text of more code points than V8 lets an array be pushed to, which
//     is how the reference's lexer is given its input: RangeError "Invalid
//     array length" (RUN: macros that expand to 2^27 characters of comment
//     compile, to one more throw; and so does V8's Array.prototype.push on
//     its own). This holds for a file without macros as well;
//   - macros nested deeper than V8's stack: RangeError "Maximum call stack
//     size exceeded". This place is not fixed: the stack holds more levels
//     once V8 has compiled the function. goscape's is the one of a fresh
//     process (RUN: a chain of macros each using the next compiles at 2314
//     deep and throws at 2315, under Engine-TS's pack step on node with the
//     default stack size; in a process that had compiled 90 sources with
//     macros before, 3001 deep compiles and 4001 deep throws).
//
// Where V8 has no fixed place, goscape's bounds are its own:
//
//   - DEVIATION: one file may take macroMaxWork expansions that are not
//     repeats. A repeat — the same macro with the same arguments, expanded
//     before without a diagnostic — is not made again here (the reference
//     makes it again, each time), so a text that is made of repeats is
//     expanded however long the reference would be at it, with the
//     reference's result; what is left are the files that make ever new
//     arguments, or diagnostics without end, on which the reference does
//     not come back;
//   - DEVIATION: a macro's body with its arguments in place may be
//     macroMaxBody long: that text is read, not only made;
//   - DEVIATION: a file that uses macros may be macroMaxTokens tokens after
//     expansion (parsePhase). The reference's parser is killed for its
//     memory by some five million tokens (RUN: 2^19 `mes("a");` made by
//     macros compile in ten seconds, 2^20 end in "JavaScript heap out of
//     memory"), and goscape's would be by fewer. A source file of the
//     reference content has some twenty thousand.
const (
	// macroMaxString is the longest string V8 makes, in UTF-16 code units
	// (String::kMaxLength on a 64-bit build, 2^29 - 24).
	macroMaxString = 1<<29 - 24
	// maxSourcePoints is the longest array V8 lets push fill, 2^27: the
	// most code points a source text may have.
	maxSourcePoints = 1 << 27
	// macroMaxDepth is how deep macros nest before V8's stack is full.
	macroMaxDepth = 2314

	errMacroString = "Invalid string length"
	errSourceArray = "Invalid array length"
	errMacroStack  = "Maximum call stack size exceeded"

	// macroMaxWork is how many expansions one file may take, the repeats
	// not counted.
	macroMaxWork = 1 << 20
	// macroMaxBody is how long, in UTF-16 code units, a macro's body with
	// its arguments in place may be.
	macroMaxBody = 1 << 24
	// macroMaxTokens is how many tokens a file that uses macros may be.
	macroMaxTokens = 1 << 21
	// macroMemoText is how much is kept for repeats, in bytes.
	macroMemoText = 64 << 20
)

// macroExpander expands the uses of macros in the files of one compile.
type macroExpander struct {
	table *macroTable
	// d takes the diagnostics of the file being expanded.
	d *diagnostics.Diagnostics

	// stack is the macros being expanded, outermost first.
	stack   []string
	onStack macroSet
	// work is the expansions made for the file so far, repeats not counted.
	work int
	// memo holds what a macro with given arguments expanded to, when that
	// took no diagnostic; memoText is the size of what is kept in it.
	memo     map[string]*macroExpansion
	memoText int
}

func newMacroExpander(table *macroTable) *macroExpander {
	return &macroExpander{table: table, memo: map[string]*macroExpansion{}}
}

// A macroExpansion is what a text — a file, or a macro's body with its
// arguments in place — expanded to.
type macroExpansion struct {
	// text is the expanded text; it is not kept (long) once it has more
	// than maxSourcePoints code points — the compile ends then, and how is
	// a matter of the text's length alone.
	text string
	long bool
	// units is the expanded text's length in UTF-16 code units, points in
	// code points.
	units, points int
	// spans is where a file's expansions are.
	spans []macroSpan
	// uses is the macros expanded in a body, at any depth, and depth how
	// deep they nest.
	uses  macroSet
	depth int
}

// utf16Len is the length of s as a JavaScript string.
func utf16Len(s string) int {
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

// expandFile expands the uses of macros in a source file: the text the lexer
// is given, and where its expansions are.
func (x *macroExpander) expandFile(source, file string, d *diagnostics.Diagnostics) (string, []macroSpan) {
	x.d, x.work = d, 0
	e := x.expand(source, file, false)
	if e.points > maxSourcePoints {
		panic(errSourceArray)
	}
	return e.text, e.spans
}

// expandUse expands one use of m: its body with the arguments in place, the
// macros used in that expanded in turn.
func (x *macroExpander) expandUse(m *macro, values []string, file string) *macroExpansion {
	var key strings.Builder
	key.WriteString(m.name)
	for _, v := range values {
		fmt.Fprintf(&key, "\x00%d\x00%s", len(v), v)
	}
	if e, ok := x.memo[key.String()]; ok && !x.onStack.meets(e.uses) {
		if len(x.stack)+1+e.depth > macroMaxDepth {
			panic(errMacroStack)
		}
		return e
	}
	if len(x.stack) >= macroMaxDepth {
		panic(errMacroStack)
	}
	if x.work++; x.work > macroMaxWork {
		panic(fmt.Sprintf("%s: expanding its macros takes more than %d expansions", file, macroMaxWork))
	}
	applied, units := applyMacroArgs(m.body, m.args, values)
	if units > macroMaxString {
		panic(errMacroString)
	}
	if units > macroMaxBody {
		panic(fmt.Sprintf("%s:%d: the body of macro '%s' with its arguments in place is longer than %d characters", m.file, m.line, m.name, macroMaxBody))
	}
	diagnosed := len(x.d.List())
	x.stack = append(x.stack, m.name)
	x.onStack = x.onStack.add(m)
	e := x.expand(applied, m.file, true)
	x.stack = x.stack[:len(x.stack)-1]
	x.onStack.remove(m)
	if size := len(e.text) + 8*len(e.uses); len(x.d.List()) == diagnosed && x.memoText+size <= macroMemoText {
		x.memo[key.String()] = e
		x.memoText += size
	}
	return e
}

// expand is MacroProcessor.expandSourceInternal: the text of source with
// every use of a macro expanded, and — for a file — where the expansions
// are. file is the name diagnostics are reported under; nested says the
// text is a macro's body (its arguments already in place) rather than a
// file.
//
// What the walk does with a character depends on where it is:
//
//   - a file without a `#` is returned untouched;
//   - a `//` comment runs to the line's end, a `/* */` comment to its `*/`;
//     a string runs to the next `"` that no backslash hides, over line ends,
//     and inside one a `<` starts an expression that only a `>` ends, quotes
//     or not; a char literal runs to the next unhidden `'`. Nothing in any
//     of them is a use;
//   - outside those, the '\r' of a "\r\n" is dropped, and `#` followed by a
//     name ([0-9A-Za-z_+.:]+) is a use;
//   - in a body, a line end becomes a space and a `//` comment is dropped
//     (inside a string's `<…>` a line end stays one).
//
// A use that cannot be expanded — no such macro, a macro being expanded
// already, an argument list that is not closed, arguments for a macro that
// takes none or none for one that takes some — is reported at the `#` and
// stays in the text, where the lexer then stumbles on it. A wrong number of
// arguments is reported and the use expanded all the same, the missing
// arguments empty and the surplus ones dropped.
func (x *macroExpander) expand(source, file string, nested bool) *macroExpansion {
	e := &macroExpansion{}
	if !nested && !strings.Contains(source, "#") {
		e.text, e.points = source, utf8.RuneCountInString(source)
		return e
	}
	var out strings.Builder
	out.Grow(len(source))
	// outLine:outColumn is where the next character of out goes,
	// line:column where source[i] is; both count UTF-16 code units.
	outLine, outColumn := 1, 1
	line, column := 1, 1
	// emit puts s, units code units and points code points long, at the end
	// of out.
	emit := func(s string, units, points int) {
		e.units += units
		e.points += points
		if e.long {
			return
		}
		if e.points > maxSourcePoints {
			// the text is counted from here on, not made
			e.long = true
			out.Reset()
			return
		}
		out.WriteString(s)
		if nested {
			return
		}
		if at := strings.LastIndexByte(s, '\n'); at >= 0 {
			outLine += strings.Count(s, "\n")
			outColumn = 1 + utf16Len(s[at+1:])
		} else {
			outColumn += units
		}
	}
	lineEnd := "\n"
	if nested {
		lineEnd = " "
	}
	// advance moves line:column over the character at source[i:] and returns
	// its width in bytes and in UTF-16 code units.
	advance := func(i int) (size, units int) {
		r, size := utf8.DecodeRuneInString(source[i:])
		units = 1
		switch {
		case r == '\n':
			line++
			column = 1
		case r == '\r':
		case r > 0xFFFF:
			column += 2
			units = 2
		default:
			column++
		}
		return size, units
	}
	// take copies the character at source[i:] and returns the index after it.
	take := func(i int) int {
		size, units := advance(i)
		emit(source[i:i+size], units, 1)
		return i + size
	}
	// skip moves over the character at source[i:] without copying it.
	skip := func(i int) int {
		size, _ := advance(i)
		return i + size
	}
	// takeTo and skipTo do the same for source[i:end].
	skipTo := func(i, end int) int {
		for i < end {
			i = skip(i)
		}
		return end
	}
	takeTo := func(i, end int) int {
		emit(source[i:end], utf16Len(source[i:end]), utf8.RuneCountInString(source[i:end]))
		return skipTo(i, end)
	}
	at := func(i int) byte {
		if i < len(source) {
			return source[i]
		}
		return 0
	}
	var inLineComment, inBlockComment, inString, inStringExpr, inChar bool
	for i := 0; i < len(source); {
		c := source[i]
		switch {
		case inLineComment:
			switch {
			case c == '\n':
				emit(lineEnd, 1, 1)
				inLineComment = false
				i = skip(i)
			case nested:
				i = skip(i)
			default:
				i = take(i)
			}
		case inBlockComment:
			switch {
			case c == '*' && at(i+1) == '/':
				inBlockComment = false
				i = take(take(i))
			case c == '\n':
				emit(lineEnd, 1, 1)
				i = skip(i)
			default:
				i = take(i)
			}
		case inString:
			switch {
			case inStringExpr:
				if c == '>' {
					inStringExpr = false
				}
				i = take(i)
			case c == '<':
				inStringExpr = true
				i = take(i)
			case c == '\n':
				emit(lineEnd, 1, 1)
				i = skip(i)
			case c == '\\' && i+1 < len(source):
				i = take(take(i))
			default:
				if c == '"' {
					inString = false
				}
				i = take(i)
			}
		case inChar:
			switch {
			case c == '\n':
				emit(lineEnd, 1, 1)
				i = skip(i)
			case c == '\\' && i+1 < len(source):
				i = take(take(i))
			default:
				if c == '\'' {
					inChar = false
				}
				i = take(i)
			}
		case c == '/' && at(i+1) == '/':
			inLineComment = true
			if nested {
				i = skip(skip(i))
			} else {
				i = take(take(i))
			}
		case c == '/' && at(i+1) == '*':
			inBlockComment = true
			i = take(take(i))
		case c == '"':
			inString = true
			i = take(i)
		case c == '\'':
			inChar = true
			i = take(i)
		case c == '\r' && at(i+1) == '\n':
			i = skip(i)
		case c == '\n':
			emit(lineEnd, 1, 1)
			i = skip(i)
		case c == '#':
			useLine, useColumn := line, column
			report := func(msg string, args ...any) { reportMacro(x.d, file, useLine, useColumn, msg, args...) }
			nameEnd := i + 1
			for nameEnd < len(source) && isMacroNameChar(source[nameEnd]) {
				nameEnd++
			}
			if nameEnd == i+1 {
				i = take(i)
				break
			}
			name := source[i+1 : nameEnd]
			m := x.table.macros[name]
			if m == nil {
				report("Macro '%s' is not defined.", name)
				i = takeTo(i, nameEnd)
				break
			}
			if x.onStack.has(m) {
				report("Macro expansion is cyclic: %s", strings.Join(append(slices.Clone(x.stack), name), " -> "))
				i = takeTo(i, nameEnd)
				break
			}
			var args []string
			end, hasArgs := nameEnd, false
			if open := skipMacroSpace(source, nameEnd); at(open) == '(' {
				list, after, ok := parseMacroCallArguments(source, open)
				if !ok {
					report("Macro '%s' is missing a closing ')'.", name)
					i = takeTo(i, open+1)
					break
				}
				hasArgs, args, end = true, list, after
			}
			if len(m.args) > 0 && !hasArgs {
				report("Macro '%s' requires %d argument(s).", name, len(m.args))
				i = takeTo(i, end)
				break
			}
			if len(m.args) == 0 && hasArgs {
				report("Macro '%s' does not take arguments.", name)
				i = takeTo(i, end)
				break
			}
			values := make([]string, len(m.args))
			copy(values, args)
			if len(m.args) > 0 && len(args) != len(m.args) {
				report("Macro '%s' expects %d argument(s) but got %d.", name, len(m.args), len(args))
			}
			if semi := skipMacroSpace(source, end); at(semi) == ';' {
				end = semi + 1
			}
			use := x.expandUse(m, values, file)
			if nested {
				// what a repeat of this body depends on
				e.uses = e.uses.union(use.uses).add(m)
				e.depth = max(e.depth, 1+use.depth)
			}
			span := macroSpan{startLine: outLine, startColumn: outColumn, callSiteLine: useLine, callSiteColumn: useColumn, argValues: values, macro: m}
			emit(use.text, use.units, use.points)
			span.endLine, span.endColumn = outLine, max(span.startColumn, outColumn-1)
			if !nested && !e.long {
				e.spans = append(e.spans, span)
			}
			i = skipTo(i, end)
		default:
			i = take(i)
		}
	}
	// the reference joins the pieces here
	if e.units > macroMaxString {
		panic(errMacroString)
	}
	if !e.long {
		e.text = out.String()
	}
	return e
}

func isMacroNameChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '+' || c == '.' || c == ':'
}

// skipMacroSpace is MacroProcessor.skipInlineWhitespace: the index of the
// first character at or after i that is no space, tab or line end.
func skipMacroSpace(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return i
}

// parseMacroCallArguments is MacroProcessor.parseCallArguments: the
// arguments of the list that opens at s[open] (a `(`), each without the
// white space around it, and the index after the list's `)`; ok is false
// for a list that is not closed.
//
// Arguments are divided at the commas outside every parenthesis, string and
// char literal; a comment is left out. Here a string ends at its next
// unhidden `"` — the `<…>` expressions of expand are not known. `()` is no
// argument; `(a,)` is two.
func parseMacroCallArguments(s string, open int) (args []string, end int, ok bool) {
	i := open + 1
	depth := 1
	var current strings.Builder
	inString, inChar := false, false
	for i < len(s) {
		c := s[i]
		switch {
		case inString || inChar:
			current.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				// the hidden character whole, as its last byte is no
				// quote either way
				_, size := utf8.DecodeRuneInString(s[i+1:])
				current.WriteString(s[i+1 : i+1+size])
				i += 1 + size
				continue
			}
			if inString && c == '"' {
				inString = false
			} else if inChar && c == '\'' {
				inChar = false
			}
			i++
		case c == '"':
			inString = true
			current.WriteByte(c)
			i++
		case c == '\'':
			inChar = true
			current.WriteByte(c)
			i++
		case c == '(':
			depth++
			current.WriteByte(c)
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			i += 2
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			i += 2
			for i < len(s) {
				if s[i] == '*' && i+1 < len(s) && s[i+1] == '/' {
					i += 2
					break
				}
				i++
			}
		case c == ')':
			depth--
			if depth == 0 {
				if last := jsTrim(current.String()); last != "" || len(args) > 0 {
					args = append(args, last)
				}
				return args, i + 1, true
			}
			current.WriteByte(c)
			i++
		case c == ',' && depth == 1:
			args = append(args, jsTrim(current.String()))
			current.Reset()
			i++
		default:
			current.WriteByte(c)
			i++
		}
	}
	return nil, 0, false
}

// applyMacroArgs is MacroProcessor.applyArgs: body with every name
// ([0-9A-Za-z_+.:]+, read as far as it goes) that is a parameter replaced
// by its value, and the length of that in UTF-16 code units. Names in
// comments, strings and char literals stay; of two parameters of one name
// the later counts.
//
// A text longer than macroMaxBody is not made: what is returned of it is its
// beginning, and its whole length.
func applyMacroArgs(body string, params, values []string) (text string, units int) {
	if len(params) == 0 {
		return body, utf16Len(body)
	}
	value := make(map[string]string, len(params))
	for i, p := range params {
		value[p] = values[i]
	}
	var out strings.Builder
	out.Grow(len(body))
	put := func(s string) {
		units += utf16Len(s)
		if units <= macroMaxBody {
			out.WriteString(s)
		}
	}
	at := func(i int) byte {
		if i < len(body) {
			return body[i]
		}
		return 0
	}
	// hidden is the end of the backslash at i and the character after it.
	hidden := func(i int) int {
		_, size := utf8.DecodeRuneInString(body[i+1:])
		return i + 1 + size
	}
	var inLineComment, inBlockComment, inString, inStringExpr, inChar bool
	for i := 0; i < len(body); {
		c := body[i]
		end := i + 1
		switch {
		case inLineComment:
			if c == '\n' {
				inLineComment = false
			}
		case inBlockComment:
			if c == '*' && at(i+1) == '/' {
				inBlockComment = false
				end = i + 2
			}
		case inString:
			switch {
			case inStringExpr:
				if c == '>' {
					inStringExpr = false
				}
			case c == '<':
				inStringExpr = true
			case c == '\\' && i+1 < len(body):
				end = hidden(i)
			case c == '"':
				inString = false
			}
		case inChar:
			switch {
			case c == '\\' && i+1 < len(body):
				end = hidden(i)
			case c == '\'':
				inChar = false
			}
		case c == '/' && at(i+1) == '/':
			inLineComment = true
			end = i + 2
		case c == '/' && at(i+1) == '*':
			inBlockComment = true
			end = i + 2
		case c == '"':
			inString = true
		case c == '\'':
			inChar = true
		case isMacroNameChar(c):
			for end < len(body) && isMacroNameChar(body[end]) {
				end++
			}
			if v, ok := value[body[i:end]]; ok {
				put(v)
				i = end
				continue
			}
		default:
			// one character, whole
			_, size := utf8.DecodeRuneInString(body[i:])
			end = i + size
		}
		put(body[i:end])
		i = end
	}
	return out.String(), units
}

// mapMacroFlatIndex is MacroProcessor.mapFlatIndexToLineCol: the line and
// column, both 1-based, of the character of text that is index characters
// (UTF-16 code units, a line end counting one) from its start; ok is false
// for an index past the end.
func mapMacroFlatIndex(text string, index int) (line, column int, ok bool) {
	if index < 0 {
		return 0, 0, false
	}
	line, column = 1, 1
	flat := 0
	for i := 0; i < len(text); {
		if flat == index {
			return line, column, true
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == '\r' && i+1 < len(text) && text[i+1] == '\n':
			flat, line, column = flat+1, line+1, 1
			size = 2
		case r == '\n':
			flat, line, column = flat+1, line+1, 1
		case r > 0xFFFF:
			// two code units: the index may be the second one's
			if flat+1 == index {
				return line, column + 1, true
			}
			flat, column = flat+2, column+2
		default:
			flat, column = flat+1, column+1
		}
		i += size
	}
	if flat == index {
		return line, column, true
	}
	return 0, 0, false
}

// macroSpans is where the expansions are in the files of one compile, by
// the name a file's diagnostics carry.
type macroSpans map[string][]macroSpan

// lookup is the macro lookup ScriptCompiler.attachMacroLookup gives the
// default diagnostics handler: for a position in a file's expanded text
// that lies inside an expansion — the smallest one, of several — the place
// of the use in the file and the place in the macro's file it came from.
//
// That origin is the macro's `#define` line, column 1, unless the position
// is on the expansion's first line: then it is counted off into the body
// (the arguments in place, nothing expanded), as many characters as the
// position is into the expansion.
func (s macroSpans) lookup(name string, line, column int) *diagnostics.MacroExpansion {
	var best *macroSpan
	size := func(sp *macroSpan) int {
		return (sp.endLine-sp.startLine)*100000 + (sp.endColumn - sp.startColumn)
	}
	spans := s[name]
	for i := range spans {
		sp := &spans[i]
		if line < sp.startLine || line > sp.endLine ||
			line == sp.startLine && column < sp.startColumn ||
			line == sp.endLine && column > sp.endColumn {
			continue
		}
		if best == nil || size(sp) < size(best) {
			best = sp
		}
	}
	if best == nil {
		return nil
	}
	m := best.macro
	origin := &diagnostics.MacroExpansion{
		CallSiteLine: best.callSiteLine, CallSiteColumn: best.callSiteColumn,
		Name: m.name, File: m.file, Line: m.line, Column: 1,
	}
	if line == best.startLine {
		applied, _ := applyMacroArgs(m.body, m.args, best.argValues)
		if l, c, ok := mapMacroFlatIndex(applied, max(0, column-best.startColumn)); ok {
			origin.Line, origin.Column = m.line+l, c
		}
	}
	return origin
}
