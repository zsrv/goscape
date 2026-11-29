// pkg/pack/compiler/runescript/symbol_mapper.go
package runescript

import (
	"fmt"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
	"github.com/zsrv/goscape/pkg/pack/compiler/writer"
)

// SymbolMapper maps compiler symbols to their numeric runtime IDs. Implements
// writer.IdProvider. Mirrors TS src/runescript/SymbolMapper.ts.
//
// Three internal tables:
//   - commands: indexed by stripped command name (".foo" → "foo")
//   - scripts:  indexed by full TS-style key "[trigger,name]"
//   - symbols:  any other symbol.Symbol (Basic/Local/Constant)
//
// NAI-209-D-SYMMAPPER-DIAG-CTOR: TS reads (symbol as any).context?.diagnostics
// on the fly; goscape symbols carry no context field, so diagnostics is
// constructor-injected. Diagnostics may be nil for tests that don't need to
// observe duplicate/missing reports.
type SymbolMapper struct {
	diags    *diagnostics.Diagnostics
	commands map[string]int
	scripts  map[string]int
	symbols  map[symbol.Symbol]int
}

// NewSymbolMapper returns a fresh SymbolMapper. diags may be nil.
func NewSymbolMapper(diags *diagnostics.Diagnostics) *SymbolMapper {
	return &SymbolMapper{
		diags:    diags,
		commands: map[string]int{},
		scripts:  map[string]int{},
		symbols:  map[symbol.Symbol]int{},
	}
}

// Compile-time assertion that SymbolMapper satisfies writer.IdProvider.
var _ writer.IdProvider = (*SymbolMapper)(nil)

// PutSymbol assigns id to s. If s is already mapped, reports a duplicate
// diagnostic (when diags is non-nil) and leaves the first mapping intact.
// Mirrors TS SymbolMapper.putSymbol L32-40.
func (m *SymbolMapper) PutSymbol(id int, s symbol.Symbol) {
	if _, dup := m.symbols[s]; dup {
		m.report("Duplicate symbol: %s.", s.SymbolName())
		return
	}
	m.symbols[s] = id
}

// PutCommand maps name → id. It reports false, and keeps the first mapping,
// when the name has an id already: the jar's SymbolMapper.putCommand ends the
// compile there (`error("Duplicate command: $name")`), which is the caller's
// to do (LoadSpecialSymbols).
func (m *SymbolMapper) PutCommand(id int, name string) bool {
	if _, dup := m.commands[name]; dup {
		return false
	}
	m.commands[name] = id
	return true
}

// PutScript maps a "[ident,name]"-shaped key → id. It reports false, and
// keeps the first mapping, when the name has an id already (the jar:
// `error("Duplicate script: $name")`, see PutCommand).
func (m *SymbolMapper) PutScript(id int, name string) bool {
	if _, dup := m.scripts[name]; dup {
		return false
	}
	m.scripts[name] = id
	return true
}

// Get returns the runtime ID for s. A script or a command that has none ends
// the compile the way the jar's SymbolMapper.get ends it (SymbolMapper.kt:
// `scripts[name] ?: error("Unable to find id for $symbol")`): with
//
//	java.lang.IllegalStateException: Unable to find id for ServerScriptSymbol(trigger=PROC, name=b, parameters=…, returns=…)
//
// thrown out of the writer — no diagnostic, exit status 1. RUN (testdata
// vectors r-noid-*): a script whose header does not begin its line has no id
// (Engine-TS numbers the header LINES, tools/pack/PackFile.ts:250-289); so
// has a command engine.rs2 declares and commands.sym does not number.
// goscape reported nothing and left the script out of script.dat (a script
// naming it got the id -1), and for the command panicked in words of its own.
func (m *SymbolMapper) Get(s symbol.Symbol) int {
	switch ss := s.(type) {
	case *symbol.ServerScriptSymbol:
		return m.getScript(&ss.ScriptSymbolFields)
	case *symbol.ClientScriptSymbol:
		return m.getScript(&ss.ScriptSymbolFields)
	}
	id, ok := m.symbols[s]
	if !ok {
		panic(fmt.Sprintf("SymbolMapper: unable to find id for %q.", s.SymbolName()))
	}
	return id
}

func (m *SymbolMapper) getScript(s *symbol.ScriptSymbolFields) int {
	if s.Trigger == trigger.CommandTrigger {
		// Trim everything up to and including the first dot (TS substring).
		key := s.Name
		if _, after, ok0 := strings.Cut(s.Name, "."); ok0 {
			key = after
		}
		if id, ok := m.commands[key]; ok {
			return id
		}
	} else if id, ok := m.scripts["["+s.Trigger.Identifier+","+s.Name+"]"]; ok {
		return id
	}
	panic("java.lang.IllegalStateException: Unable to find id for " + kotlinScriptSymbol(s))
}

// kotlinScriptSymbol prints a script symbol as the jar's data class
// ServerScriptSymbol prints itself. A trigger is an enum constant, named as
// its identifier in upper case; the command trigger is a plain object.
func kotlinScriptSymbol(s *symbol.ScriptSymbolFields) string {
	trig := "me.filby.neptune.runescript.compiler.trigger.CommandTrigger@*"
	if s.Trigger != trigger.CommandTrigger {
		trig = strings.ToUpper(s.Trigger.Identifier)
	}
	return fmt.Sprintf("ServerScriptSymbol(trigger=%s, name=%s, parameters=%s, returns=%s)",
		trig, s.Name, typ.KotlinString(s.Parameters), typ.KotlinString(s.Returns))
}

func (m *SymbolMapper) report(msg string, args ...any) {
	if m.diags == nil {
		return
	}
	m.diags.Report(diagnostics.NewDiagnostic(
		lexer.NodeSourceLocation{}, // no source location in writer phase
		diagnostics.DiagnosticError,
		msg,
		args...,
	))
}
