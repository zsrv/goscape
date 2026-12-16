// pkg/pack/compiler/runescript/server_script_compiler.go
package runescript

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/ast"
	"github.com/zsrv/goscape/pkg/pack/compiler/codegen"
	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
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
// compiler Engine-TS runs at this pin is RuneScriptCompiler.jar, a child
// process (tools/pack/PackAll.ts:50-57 @3c16994c): when it dies — the
// writer's `IllegalStateException: Not supported.` for a long constant, a
// missing script id — packAll's catch rethrows "Failed to compile scripts."
// in the dev-mode worker and swallows it elsewhere, and the engine keeps
// running. goscape compiles in-process, where the same failure is a Go panic
// that would take down the process, which for the in-process rebuild is the
// game server.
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

	if err := c.writePhase(scripts); err != nil {
		return err
	}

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
// extension, and returns the resulting ScriptFile nodes. Mirrors the jar's
// ScriptCompiler.parse (RuneScriptKt). It has no macro pass — that came with
// the later TypeScript compiler: a `.macro` file is a file like any other that
// is no `.rs2`, and a `#` outside a string is the lexer's error (RUN:
// TestParsePhase_NoMacros, testdata/vectors245.2 r-hash-*).
func (c *ServerScriptCompiler) parsePhase(ext string) ([]*ast.ScriptFile, *diagnostics.Diagnostics, error) {
	d := &diagnostics.Diagnostics{}
	var files []*ast.ScriptFile
	for _, sourcePath := range c.SourcePaths {
		paths, err := walkTopDown(sourcePath)
		if err != nil && !os.IsNotExist(err) {
			return nil, d, err
		}
		for _, path := range paths {
			if !strings.HasSuffix(path, "."+ext) {
				continue
			}
			content, rerr := os.ReadFile(path)
			if rerr != nil {
				return nil, d, rerr
			}
			p := parser.NewScriptFileParser(string(content), path)
			// A file's syntax errors are reported in source order. The
			// reference's lexer runs on demand, a token ahead of its parser,
			// so its errors come interleaved by position; goscape's lexer
			// has read the whole file before the parser starts, which would
			// put every lexer error first (`mes("<5");`: the reference
			// reports the misplaced quote at column 8, then the line end at
			// column 11). over the sources with syntax errors in the
			// literal fixture the first error is at the reference's position
			// this way; the later ones and the wording are goscape's own.
			fd := &diagnostics.Diagnostics{}
			p.AddErrorListener(diagnostics.NewParserErrorListener(path, fd))
			node := p.ParseScriptFile()
			// the parser hands the file's errors over in the jar's order
			// (Parser.flushErrors)
			for _, diag := range fd.List() {
				d.Report(diag)
			}
			if node != nil {
				files = append(files, node)
			}
		}
	}
	return files, d, nil
}

// walkTopDown lists the files under a compiler source root the way the
// script compiler Engine-TS runs at this pin does. That compiler is
// RuneScriptCompiler.jar (tools/pack/PackAll.ts:49-57 @3c16994c), and its
// walk FOLLOWS symbolic links. RUN on the jar, one-file trees:
//
//   - a source root that is a symbolic link to a directory is compiled like
//     the directory;
//   - a symbolic link to a directory INSIDE the tree is entered too, and a
//     symbolic link to a script file is compiled;
//   - a link that leads back into the tree is walked level after level until
//     the operating system refuses the path, each pass meeting the same
//     scripts again: "[proc,v] is already defined", exit 1.
//
// goscape used filepath.Walk, which lstat()s: given a symlinked scripts
// directory it visited nothing, and the pack "succeeded" with an empty
// script.dat; a linked directory inside the tree was skipped.
//
// Here every entry is os.Stat'ed, so links are followed, and a looping link
// ends the same way as in the jar — the path grows until Stat fails, and the
// scripts met twice are reported as redefinitions.
//
// Entries are visited in name order (os.ReadDir sorts), as filepath.Walk did.
//
// A root that is a file rather than a directory is returned as the single
// path: `goscape-cli compile <file.rs2>` hands the compiler one script.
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
		// os.Stat, not the Dirent: a link to a directory is a directory.
		if info, err := os.Stat(path); err == nil && info.IsDir() {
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
//
// A script the writer cannot encode — at this pin, one with a boolean switch
// case key (BinaryScriptWriter.resolveSwitchKey) — ends the build with an
// error, as it ends RuneScriptCompiler.jar with an uncaught exception and
// exit status 1.
//
// DEVIATION (failed write leaves the pack alone). The jar's writer is closed
// on the way out of that exception, and the close writes what it has: with
// the bad script first, script.dat and script.idx are left EMPTY (0 bytes);
// with scripts written before it, script.dat holds only those. Either way
// the previous pack is destroyed and tools/pack/PackAll.ts:50-57 carries on
// (it rethrows only in the dev-mode worker). goscape returns before
// Writer.Close, so nothing is written and the existing pack stays as it
// was.
func (c *ServerScriptCompiler) writePhase(scripts []*codegen.RuneScript) error {
	for _, s := range scripts {
		if c.isExcluded(s.SourceName) {
			continue
		}
		if err := c.writeScript(s); err != nil {
			return err
		}
	}
	return nil
}

// writeScript writes one script, turning the writer's
// *UnsupportedCaseKeyError panic into an error that names the script. Any
// other panic is an internal error and is passed on.
func (c *ServerScriptCompiler) writeScript(s *codegen.RuneScript) (err error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		keyErr, ok := r.(*UnsupportedCaseKeyError)
		if !ok {
			panic(r)
		}
		keyErr.Script, keyErr.Source = s.FullName, s.SourceName
		err = keyErr
	}()
	c.BinaryWriter.Write(s)
	return nil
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
