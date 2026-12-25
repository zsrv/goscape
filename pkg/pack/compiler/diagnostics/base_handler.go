// pkg/pack/compiler/diagnostics/base_handler.go
package diagnostics

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// BaseDiagnosticsHandler is the default user-facing Handler implementation.
// Mirrors TS BaseDiagnosticsHandler (RuneScriptTS
// src/compiler/diagnostics/DiagnosticsHandler.ts L47-147): prints each
// diagnostic as "<path>:<line>:<col>: <TYPE>: <message>", followed (in T2)
// by the source line and a caret pointer.
//
// NAI-211-D-NO-PROCESS-EXIT: TS L143-145 calls process.exit(1) when there
// are errors; goscape returns errors up through ServerScriptCompiler.Run
// instead, so this handler is print-only. See spec §"Error Handling".
//
// A diagnostic that lies inside a macro's expansion is printed at the place
// of the macro's use, followed by a NOTE naming the macro and the place in
// its file the text came from (TS L52-56, L84-90, L112-141): see
// SetMacroLookup.
type BaseDiagnosticsHandler struct {
	// Out is the destination writer. When nil, defaults to os.Stdout
	// at handler-call time (mirrors TS console.log which goes to stdout).
	Out io.Writer

	// macroLookup, when set, tells where a position lies in a macro's
	// expansion (TS BaseDiagnosticsHandler.macroLookup).
	macroLookup MacroLookup
}

// A MacroExpansion says of a position in a file's expanded text which use
// of a macro it came from: where the use is in the file, and the macro's
// name and the place in the macro's file. Mirrors the value of TS
// MacroLookup (DiagnosticsHandler.ts L28-45).
type MacroExpansion struct {
	CallSiteLine, CallSiteColumn int
	Name, File                   string
	Line, Column                 int
}

// MacroLookup returns the expansion the position line:column of the file
// name lies in, or nil.
type MacroLookup func(name string, line, column int) *MacroExpansion

// MacroLookupSetter is the handler the compiler tells where the macro
// expansions of a compile are — in the reference, the handlers that are a
// BaseDiagnosticsHandler (ScriptCompiler.attachMacroLookup).
type MacroLookupSetter interface {
	SetMacroLookup(MacroLookup)
}

// SetMacroLookup sets, or with nil removes, the macro lookup. Mirrors TS
// BaseDiagnosticsHandler.setMacroLookup.
func (h *BaseDiagnosticsHandler) SetMacroLookup(lookup MacroLookup) { h.macroLookup = lookup }

// HandleParse dispatches a parse-phase Diagnostics through handleShared.
func (h *BaseDiagnosticsHandler) HandleParse(d *Diagnostics) { h.handleShared(d) }

// HandleTypeChecking dispatches an analyze-phase Diagnostics.
func (h *BaseDiagnosticsHandler) HandleTypeChecking(d *Diagnostics) { h.handleShared(d) }

// HandleCodeGeneration dispatches a codegen-phase Diagnostics.
func (h *BaseDiagnosticsHandler) HandleCodeGeneration(d *Diagnostics) { h.handleShared(d) }

// HandlePointerChecking dispatches a pointer-checking-phase Diagnostics.
func (h *BaseDiagnosticsHandler) HandlePointerChecking(d *Diagnostics) { h.handleShared(d) }

// handleShared prints every diagnostic in d to h.Out (or os.Stdout when
// h.Out is nil). Mirrors TS handleShared L74-146. Edge-case handling
// (file-missing, line out-of-bounds) lands in T3.
func (h *BaseDiagnosticsHandler) handleShared(d *Diagnostics) {
	out := h.Out
	if out == nil {
		out = os.Stdout
	}
	// Per-call file-line cache (mirrors TS L75 `const fileLines = new Map()`).
	fileLines := map[string][]string{}
	// linesOf lazily loads a file's lines; nil for a file that cannot be
	// read.
	linesOf := func(name string) []string {
		absPath, err := filepath.Abs(name)
		if err != nil {
			return nil
		}
		lines, ok := fileLines[absPath]
		if !ok {
			if b, rerr := os.ReadFile(absPath); rerr == nil {
				lines = strings.Split(string(b), "\n")
				// Mirrors TS split(/\r?\n/) — also drop trailing \r from each line.
				for i, ln := range lines {
					lines[i] = strings.TrimSuffix(ln, "\r")
				}
			}
			fileLines[absPath] = lines // nil: negative-cache
		}
		return lines
	}
	// excerpt prints the line and a caret under the column.
	excerpt := func(line string, column int) {
		lineNoTabs := strings.ReplaceAll(line, "\t", "    ")
		tabCount := strings.Count(line, "\t")
		caretOffset := max(tabCount*3+(max(column, 1)-1), 0)
		fmt.Fprintf(out, "    > %s\n", lineNoTabs)
		fmt.Fprintf(out, "    > %s^\n", strings.Repeat(" ", caretOffset))
	}

	for _, diag := range d.List() {
		loc := diag.SourceLocation
		line, column := loc.Line, loc.Column
		// A position inside a macro's expansion is printed as the place of
		// the use (TS L84-90).
		var expansion *MacroExpansion
		if h.macroLookup != nil {
			if expansion = h.macroLookup(loc.Name, line, column); expansion != nil {
				line, column = expansion.CallSiteLine, expansion.CallSiteColumn
			}
		}
		msg := fmt.Sprintf(diag.Message, diag.MessageArgs...)
		fmt.Fprintf(out, "%s:%d:%d: %s: %s\n", loc.Name, line, column, diag.Type, msg)

		if lines := linesOf(loc.Name); line-1 >= 0 && line-1 < len(lines) {
			excerpt(lines[line-1], column)
		}

		// TS L112-141: where in the macro's file the text came from.
		if expansion != nil {
			originColumn := max(1, expansion.Column)
			fmt.Fprintf(out, "%s:%d:%d: NOTE: expanded from macro '%s'\n", expansion.File, expansion.Line, originColumn, expansion.Name)
			if lines := linesOf(expansion.File); expansion.Line-1 >= 0 && expansion.Line-1 < len(lines) && lines[expansion.Line-1] != "" {
				excerpt(lines[expansion.Line-1], originColumn)
			}
		}
	}
}
