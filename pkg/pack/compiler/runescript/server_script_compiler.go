// pkg/pack/compiler/runescript/server_script_compiler.go
package runescript

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"sync"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/lexer"
	"github.com/zsrv/goscape/pkg/pack/compiler/parser"
	"github.com/zsrv/goscape/pkg/pack/compiler/pointer"
	"github.com/zsrv/goscape/pkg/pack/compiler/semantics"
	"github.com/zsrv/goscape/pkg/pack/compiler/symbol"
	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// ServerScriptCompiler is the goscape port of TS ScriptCompiler +
// ServerScriptCompiler (single struct, no inheritance). Mirrors TS
// src/runescript/ServerScriptCompiler.ts.
//
// Setup() installs default type checkers + server triggers + script var
// types + dynamic command handlers + sym loaders; Run(ext) orchestrates
// parse → analyze → codegen → check-pointers → write.
type ServerScriptCompiler struct {
	SourcePaths  []string
	ExcludePaths []string

	TypeManager     *typ.TypeManager
	Triggers        *trigger.TriggerManager
	RootTable       *symbol.SymbolTable
	DynHandlers     map[string]semantics.DynamicCommandHandler
	SymbolLoaders   []symbol.SymbolLoader
	CompilerSymbols map[string]*CompilerTypeInfo
	Mapper          *SymbolMapper
	CommandPointers map[string]*pointer.PointerHolder
	Features        semantics.StrictFeatureLevel

	// NAI-211-D-PHASE-DIAGNOSTICS-FRESH: each phase allocates its own
	// *diagnostics.Diagnostics; the pre-NAI-211 shared accumulator
	// (`DiagHandler *diagnostics.Diagnostics`) is retired. This field
	// holds the user-pluggable Handler that receives the per-phase
	// Diagnostics via HandleParse / HandleTypeChecking /
	// HandleCodeGeneration / HandlePointerChecking. Nil defaults to
	// NopHandler{} in Run().
	Handler diagnostics.Handler

	BinaryWriter *BinaryScriptWriter
	Writer       BinaryOutput
}

// Types satisfies symbol.CompilerContext: returns the underlying TypeManager
// so symbol loaders (T10/T11) can perform type lookups during Load().
func (c *ServerScriptCompiler) Types() *typ.TypeManager {
	return c.TypeManager
}

// InternalError is a panic raised inside the compile pipeline, returned by
// Run as an error. Value is what was thrown; Stack is where.
type InternalError struct {
	Value any
	Stack []byte
}

func (e *InternalError) Error() string { return fmt.Sprintf("compiler: %v", e.Value) }

// Compile-time assertion that *ServerScriptCompiler satisfies the loader
// callback contract.
var _ symbol.CompilerContext = (*ServerScriptCompiler)(nil)

// Run executes the compile pipeline. Mirrors TS ScriptCompiler.run + compile
// L220-265: loadSymbols → parse → analyze → codegen → checkPointers → write,
// followed by Writer.Close() if the sink implements io.Closer
// (TS L221-223 `'close' in this.scriptWriter`).
//
// NAI-210-D-EMPTYPOINTERS-RETURNS-FALSE: TS checkPointers L388-406 returns
// false when commandPointers is empty, which halts the pipeline before
// write(). This is TS-faithful but produces no output when CommandPointers
// is empty.
//
// A panic anywhere in the pipeline comes back as an *InternalError. The
// panics in this compiler stand for TS `throw new Error(...)` — the server
// writer's "Not supported." for a long constant, "Unsupported local variable
// type", a missing script id — and a throw from CompileServerScript reaches
// packAll's caller, which reports it and carries on or exits 1 (Build.ts,
// app.ts, DevThread.ts). A Go panic would instead take down the process,
// which for the in-process rebuild is the game server.
func (c *ServerScriptCompiler) Run(ext string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &InternalError{Value: r, Stack: debug.Stack()}
		}
	}()

	if c.Handler == nil {
		c.Handler = diagnostics.NopHandler{}
	}

	if err := c.loadSymbols(); err != nil {
		return err
	}

	files, parseDiag, err := c.parsePhase(ext)
	if err != nil {
		return err
	}
	c.Handler.HandleParse(parseDiag)
	if parseDiag.HasErrors() {
		return fmt.Errorf("parse: diagnostics reported errors")
	}

	if err := c.analyzePhase(files); err != nil {
		return err
	}

	scripts, err := c.codegenPhase(files)
	if err != nil {
		return err
	}

	halt, err := c.checkPointersPhase(scripts)
	if err != nil {
		return err
	}
	if halt {
		return nil // NAI-210-D-EMPTYPOINTERS-RETURNS-FALSE early-return
	}

	c.writePhase(scripts)

	if closer, ok := c.Writer.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// loadSymbols invokes every registered SymbolLoader against the root table.
// Mirrors TS ScriptCompiler.loadSymbols L229-233.
func (c *ServerScriptCompiler) loadSymbols() error {
	for _, l := range c.SymbolLoaders {
		if err := l.Load(c.RootTable, c); err != nil {
			return err
		}
	}
	return nil
}

// parsePhase walks SourcePaths recursively, parses every file with the given
// extension, and returns the resulting ScriptFile nodes. Mirrors TS
// ScriptCompiler.parse L270-337. Of the macro pass, what a tree without
// macro definitions goes through is ported (expandMacros); definitions and
// expansion are not.
func (c *ServerScriptCompiler) parsePhase(ext string) ([]*ast.ScriptFile, *diagnostics.Diagnostics, error) {
	type parsed struct {
		path string
		p    *parser.Parser
		node *ast.ScriptFile
		// macros are the macro pass's errors, reported before the file is
		// parsed; diags the syntax errors.
		macros, diags []diagnostics.Diagnostic
	}
	var all []*parsed
	var unsupported []diagnostics.Diagnostic
	for _, sourcePath := range c.SourcePaths {
		paths, err := walkTopDown(sourcePath)
		if err != nil && !os.IsNotExist(err) {
			return nil, &diagnostics.Diagnostics{}, err
		}
		for _, path := range paths {
			if strings.HasSuffix(path, ".macro") {
				unsupported = append(unsupported, macroFileUnsupported(path))
			}
			if !strings.HasSuffix(path, "."+ext) {
				continue
			}
			content, rerr := os.ReadFile(path)
			if rerr != nil {
				return nil, &diagnostics.Diagnostics{}, rerr
			}
			macros := &diagnostics.Diagnostics{}
			p := parser.NewScriptFileParser(expandMacros(string(content), path, macros), path)
			fd := &diagnostics.Diagnostics{}
			p.AddErrorListener(diagnostics.NewParserErrorListener(path, fd))
			all = append(all, &parsed{path: path, p: p, node: p.ParseScriptFile(), macros: macros.List(), diags: fd.List()})
		}
	}

	// Every file is then held to the reference's grammar (see
	// orderSyntaxErrors) — the files goscape's own parser found nothing wrong
	// with too, so that whether a file has a syntax error at all is the
	// grammar's verdict and not the hand-written parser's. The files are
	// independent; the check runs on all processors.
	var wg sync.WaitGroup
	work := make(chan *parsed)
	for range min(runtime.GOMAXPROCS(0), len(all)) {
		wg.Go(func() {
			for f := range work {
				f.diags = orderSyntaxErrors(f.p, f.path, f.diags)
			}
		})
	}
	for _, f := range all {
		work <- f
	}
	close(work)
	wg.Wait()

	// A literal the reference's tree builder throws on ends the compile —
	// at the first file, in order, whose tree is built: one without a parser
	// syntax error. (The reference parses and builds file by file and the
	// Error leaves CompileServerScript before any diagnostic is printed.)
	for _, f := range all {
		if text := f.p.BuilderThrow(); text != "" && !f.p.HasParserSyntaxError() {
			panic(text)
		}
	}

	d := &diagnostics.Diagnostics{}
	for _, diag := range unsupported {
		d.Report(diag)
	}
	var files []*ast.ScriptFile
	for _, f := range all {
		for _, diag := range slices.Concat(f.macros, f.diags) {
			d.Report(diag)
		}
		if f.node != nil && len(f.diags) == 0 {
			files = append(files, f.node)
		}
	}
	return files, d, nil
}

// orderSyntaxErrors puts a file's syntax errors — the lexer's and the
// hand-written parser's — in the order they are reported in: the one the
// reference prints first, first; the rest by position.
//
// Where the reference's first error is follows from its grammar, not from how
// goscape's parser happens to read a broken file: Parser.FirstSyntaxError
// works it out (the first token the grammar cannot take, or a lexer error
// the reference's on-demand lexer reports before its parser gets that far).
// If none of goscape's own errors is at that position one is added there —
// the two parsers part somewhere before it, or goscape's found nothing wrong
// with a file the grammar does not take. The wording of every syntax
// error, and which ones follow the first, stay goscape's own: the
// reference's are ANTLR's token names and error recovery.
func orderSyntaxErrors(p *parser.Parser, path string, list []diagnostics.Diagnostic) []diagnostics.Diagnostic {
	slices.SortStableFunc(list, func(a, b diagnostics.Diagnostic) int {
		return cmp.Or(cmp.Compare(a.SourceLocation.Line, b.SourceLocation.Line), cmp.Compare(a.SourceLocation.Column, b.SourceLocation.Column))
	})
	line, column, ok := p.FirstSyntaxError()
	if !ok {
		return list
	}
	at := slices.IndexFunc(list, func(diag diagnostics.Diagnostic) bool {
		return diag.SourceLocation.Line == line && diag.SourceLocation.Column == column
	})
	if at < 0 {
		first := diagnostics.Diagnostic{
			Type:           diagnostics.DiagnosticSyntaxError,
			SourceLocation: lexer.NodeSourceLocation{Name: path, Line: line, Column: column},
			Message:        "%s",
			MessageArgs:    []any{"unexpected input"},
		}
		return append([]diagnostics.Diagnostic{first}, list...)
	}
	first := list[at]
	return append([]diagnostics.Diagnostic{first}, slices.Delete(list, at, at+1)...)
}

// walkTopDown lists every non-directory under root, depth first — the
// runescript compiler's own walk (@lostcityrs/runescript 0.9.6,
// ScriptCompiler.walkTopDown):
//
//	for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
//	    const p = path.join(dir, entry.name);
//	    if (entry.isDirectory()) files = files.concat(this.walkTopDown(p));
//	    else files.push(p);
//	}
//
// readdirSync lists what root POINTS at, so a source root that is a symbolic
// link to a directory is walked like the directory itself. A symbolic link
// found INSIDE the tree is a Dirent that is not a directory: it is listed as a
// file and its target is not entered (the caller then keeps it only if its
// name carries the script extension).
//
// goscape used filepath.Walk, which lstat()s the root: given a symlinked
// scripts directory it visited nothing, and the pack "succeeded" with an
// empty script.dat.
//
// Entries are visited in name order (os.ReadDir sorts), as filepath.Walk did;
// readdirSync's order is the file system's.
//
// A root that is a file rather than a directory is returned as the single
// path: `goscape-cli compile <file.rs2>` hands the compiler one script. (The
// TS tool is only ever given directories; readdirSync would throw.)
func walkTopDown(root string) ([]string, error) {
	if info, err := os.Stat(root); err == nil && !info.IsDir() {
		return []string{root}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if entry.IsDir() {
			sub, err := walkTopDown(path)
			if err != nil {
				return nil, err
			}
			files = append(files, sub...)
			continue
		}
		files = append(files, path)
	}
	return files, nil
}

// analyzePhase drives ScriptRegistration then registerSecondaryCommands then
// TypeChecker over every parsed file. Mirrors TS ScriptCompiler.analyze
// L343-382.
func (c *ServerScriptCompiler) analyzePhase(files []*ast.ScriptFile) error {
	d := &diagnostics.Diagnostics{}
	reg := semantics.NewScriptRegistration(c.TypeManager, c.Triggers, c.RootTable, d, c.Features)
	for _, f := range files {
		reg.Visit(f)
	}

	c.registerSecondaryCommands()

	tc := semantics.NewTypeChecker(c.TypeManager, c.Triggers, c.RootTable, c.DynHandlers, d, c.Features)
	for _, f := range files {
		tc.Visit(f)
	}

	c.Handler.HandleTypeChecking(d)
	if d.HasErrors() {
		return fmt.Errorf("analyze: diagnostics reported errors")
	}
	return nil
}

// registerSecondaryCommands inserts alias ServerScriptSymbols for every
// "." -prefixed entry in CommandPointers whose unprefixed base name already
// resolves to a registered ServerScriptSymbol. Mirrors TS
// ScriptCompiler.registerSecondaryCommands L384-412.
func (c *ServerScriptCompiler) registerSecondaryCommands() {
	if len(c.CommandPointers) < 1 {
		return
	}
	commandType := symbol.SymbolTypeServerScript(trigger.CommandTrigger)
	for name := range c.CommandPointers {
		if !strings.HasPrefix(name, ".") {
			continue
		}
		baseName := name[1:]
		if baseName == "" {
			continue
		}
		baseSym := c.RootTable.Find(commandType, baseName)
		if baseSym == nil {
			continue
		}
		base, ok := baseSym.(*symbol.ServerScriptSymbol)
		if !ok {
			continue
		}
		if c.RootTable.Find(commandType, name) != nil {
			continue
		}
		alias := &symbol.ServerScriptSymbol{
			Trigger:    trigger.CommandTrigger,
			Name:       name,
			Parameters: base.Parameters,
			Returns:    base.Returns,
		}
		c.RootTable.Insert(commandType, alias)
	}
}

// codegenPhase runs a fresh CodeGenerator per file and gathers the emitted
// RuneScripts. Mirrors TS ScriptCompiler.codegen L418-446.
func (c *ServerScriptCompiler) codegenPhase(files []*ast.ScriptFile) ([]*codegen.RuneScript, error) {
	d := &diagnostics.Diagnostics{}
	var scripts []*codegen.RuneScript
	for _, f := range files {
		gen := codegen.NewCodeGenerator(c.RootTable, c.DynHandlers, d)
		gen.Visit(f)
		scripts = append(scripts, gen.Scripts()...)
	}
	c.Handler.HandleCodeGeneration(d)
	if d.HasErrors() {
		return nil, fmt.Errorf("codegen: diagnostics reported errors")
	}
	return scripts, nil
}

// checkPointersPhase reports whether the pipeline should halt before write
// and whether pointer-check diagnostics surfaced errors. Mirrors TS
// ScriptCompiler.checkPointers L388-406.
//
// Three outcomes distinguished for caller observability
// (NAI-211-D-NO-PROCESS-EXIT — Run() surfaces errors via return value
// rather than process.exit(1)):
//
//   - empty CommandPointers (NAI-210-D-EMPTYPOINTERS-RETURNS-FALSE):
//     halt=true, err=nil — TS-faithful deferral; pipeline returns nil.
//   - PointerChecker reported diagnostic errors: halt=true, err non-nil
//     so Run() surfaces them to the caller (smoke-pack / driver).
//   - no errors: halt=false, err=nil — pipeline proceeds to writePhase.
func (c *ServerScriptCompiler) checkPointersPhase(scripts []*codegen.RuneScript) (halt bool, err error) {
	// TS-faithful: NAI-210-D-EMPTYPOINTERS-RETURNS-FALSE early-returns
	// BEFORE allocating Diagnostics or dispatching the handler. The
	// pointer-checking Handler is NOT called on this path.
	if len(c.CommandPointers) < 1 {
		return true, nil
	}
	d := &diagnostics.Diagnostics{}
	checker := NewServerPointerChecker(d, scripts, c.CommandPointers, c.Features, c.collectOverlayInterfaces())
	checker.Run()
	c.Handler.HandlePointerChecking(d)
	if d.HasErrors() {
		return true, fmt.Errorf("check-pointers: diagnostics reported errors")
	}
	return false, nil
}

// collectOverlayInterfaces harvests the overlay-interface name list passed
// to ServerPointerChecker. Mirrors TS ServerScriptCompiler.createPointerChecker
// L237-241: reads the "overlayinterface" CompilerTypeInfo and returns the
// Map values (the symbol names). Returns nil when no overlay symbols are
// configured. Names are emitted in numeric-id-sorted order
// (NAI-210-D-LOADER-SORTED-ITERATION).
func (c *ServerScriptCompiler) collectOverlayInterfaces() []string {
	info, ok := c.CompilerSymbols["overlayinterface"]
	if !ok || info == nil {
		return nil
	}
	keys := sortedNumericKeys(info.Map)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, info.Map[k])
	}
	return out
}

// writePhase writes every emitted script through BinaryWriter, skipping any
// script whose source path is under an ExcludePaths entry. Mirrors TS
// ScriptCompiler.write L450-465.
func (c *ServerScriptCompiler) writePhase(scripts []*codegen.RuneScript) {
	for _, s := range scripts {
		if c.isExcluded(s.SourceName) {
			continue
		}
		c.BinaryWriter.Write(s)
	}
}

// isExcluded reports whether sourceName lives under any ExcludePaths entry.
func (c *ServerScriptCompiler) isExcluded(sourceName string) bool {
	abs, err := filepath.Abs(sourceName)
	if err != nil {
		return false
	}
	for _, excluded := range c.ExcludePaths {
		excludedClean := filepath.Clean(excluded)
		if abs == excludedClean {
			return true
		}
		if strings.HasPrefix(abs, excludedClean+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
