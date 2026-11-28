// pkg/pack/compiler/runescript/macro.go
package runescript

import (
	"strings"
	"unicode/utf8"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
)

// expandMacros is the reference's macro pass over one source file, for a
// tree that defines no macros: it returns the text the lexer is given and
// reports every `#name` it comes across.
//
// The reference (@lostcityrs/runescript, ScriptCompiler.parse) runs every
// source through MacroProcessor.expandSourceWithMap before parsing it. With
// no macro defined — the reference content has no .macro file — what is left
// of that pass, and what this function mirrors statement for statement, is:
//
//   - a source without a `#` is returned untouched;
//   - otherwise the text is walked with the processor's own idea of where
//     comments, strings and char literals are (it is not the lexer's: a
//     string runs to the next unescaped `"` over line ends, and inside one a
//     `<` starts an expression that only a `>` ends, quotes or not);
//   - outside those, `#` followed by a name ([0-9A-Za-z_+.:]+) is reported
//     as "Macro 'name' is not defined." — an ERROR, not a syntax error —
//     at the `#`, and stays in the text, where the lexer then stumbles on it;
//   - outside those, the `\r` of a `\r\n` is dropped.
//
// The position is the processor's: lines are counted at '\n', a column is
// 1-based and counts UTF-16 code units, and a '\r' does not count.
//
// Macro definitions (.macro files, `#define name, args … #enddef`) and their
// expansion are not ported; see macroFileUnsupported.
func expandMacros(source, file string, d *diagnostics.Diagnostics) string {
	if !strings.Contains(source, "#") {
		return source
	}
	var out strings.Builder
	out.Grow(len(source))
	line, column := 1, 1
	// advance moves the reported position over the character at source[i:]
	// and returns its width in bytes.
	advance := func(i int) int {
		r, size := utf8.DecodeRuneInString(source[i:])
		switch {
		case r == '\n':
			line++
			column = 1
		case r == '\r':
		case r > 0xFFFF:
			column += 2
		default:
			column++
		}
		return size
	}
	// take copies the character at source[i:] and returns the index after it.
	take := func(i int) int {
		size := advance(i)
		out.WriteString(source[i : i+size])
		return i + size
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
			if c == '\n' {
				inLineComment = false
			}
			i = take(i)
		case inBlockComment:
			if c == '*' && at(i+1) == '/' {
				inBlockComment = false
				i = take(take(i))
			} else {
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
				i = take(i)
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
				i = take(i)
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
			i = take(take(i))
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
			i += advance(i) // dropped
		case c == '#':
			end := i + 1
			for end < len(source) && isMacroNameChar(source[end]) {
				end++
			}
			if end == i+1 {
				i = take(i)
				break
			}
			d.Report(diagnostics.NewDiagnostic(
				lexer.NodeSourceLocation{Name: file, Line: line, Column: column, EndLine: line, EndColumn: column},
				diagnostics.DiagnosticError, "Macro '%s' is not defined.", source[i+1:end]))
			for i < end {
				i = take(i)
			}
		default:
			i = take(i)
		}
	}
	return out.String()
}

func isMacroNameChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '+' || c == '.' || c == ':'
}

// macroFileUnsupported is the error a .macro file in the source tree gets.
//
// DEVIATION: the reference reads the macros a .macro file defines
// (MacroProcessor.parseMacroFile) and expands their uses in every source;
// goscape has not ported that. Rather than compile such a tree differently —
// a use would be reported as an undefined macro, a definition's own errors
// not at all — the compile is refused, naming the file. Neither pinned
// reference content has a .macro file.
func macroFileUnsupported(path string) diagnostics.Diagnostic {
	return diagnostics.NewDiagnostic(
		lexer.NodeSourceLocation{Name: path, Line: 1, Column: 1, EndLine: 1, EndColumn: 1},
		diagnostics.DiagnosticError, "Macro files are not supported by goscape's compiler: macros are neither read nor expanded.")
}
