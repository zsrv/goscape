// pkg/pack/compiler/run_server_compiler.go
package compiler

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
)

// RunServerCompiler is the goscape equivalent of TS runServerCompiler's
// final CompileServerScript({symbols}) call (Compiler.ts:337-376).
//
// It chains:
//  1. BuildSymbols(srcDir, dataPackDir) — assembles the 33-key
//     symbol-category dict (NAI-202; "varbit" joined at rev-254).
//  2. ToCompilerTypeInfo per entry — bridges NAI-200 dual-map shape
//     into NAI-210 single-map shape (NAI-212 T1).
//  3. runescript.Compile(cfg) — drives parse → analyze → codegen →
//     pointer-check → write (NAI-210).
//
// srcDir: directory containing scripts/ and pack/ subdirs.
// outDir: directory under which <outDir>/server/script.{dat,idx} land.
// dataPackDir: cache directory with the 8 .dat/.idx pairs BuildSymbols
// reads (InvType, Component, VarP, VarBit, VarN, VarS, Param, DbTableType).
// In practice callers pass outDir for dataPackDir (i.e. read back the
// cache PackConfigs just wrote).
//
// NAI-212-D-EXPLICIT-SOURCEPATHS: TS CompileServerScript defaults
// sourcePaths to "../content/scripts". goscape parameterizes srcDir
// so it cannot rely on a CWD-relative default; SourcePaths is passed
// explicitly. Permanent deviation.
//
// It returns the configs the scripts use as values, for the packer to know
// which models can appear in the game without being on the map.
func RunServerCompiler(srcDir, outDir, dataPackDir string) ([]runescript.Reference, error) {
	loaders, err := loadConfigs(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("RunServerCompiler: %w", err)
	}
	return runServerCompilerCore(srcDir, outDir, loaders)
}

// runServerCompilerCore is the testable seam under RunServerCompiler,
// mirroring buildSymbolsCore precedent. Takes pre-loaded *configLoaders
// so unit tests can pass synthetic in-memory configs without writing
// binary cache fixtures.
func runServerCompilerCore(srcDir, outDir string, loaders *configLoaders) ([]runescript.Reference, error) {
	bridged, err := bridgedSymbolsCore(srcDir, loaders)
	if err != nil {
		return nil, fmt.Errorf("RunServerCompiler: %w", err)
	}

	serverOut := filepath.Join(outDir, "server")
	cfg := runescript.Config{
		SourcePaths: []string{filepath.Join(srcDir, "scripts")},
		Symbols:     bridged,
		// Features is left at its zero value: every pointer-checker feature
		// on, as at the rev-274 pin, where Compiler.ts calls
		// CompileServerScript with no feature overrides and the bundled
		// compiler is @lostcityrs/runescript 0.9.8. That release contains
		// both features goscape used to switch off here to mimic 0.9.4
		// (rev ≤ 245.2): the overlay-aware if_button/inv_button
		// p_active_player rule (RuneScriptTS fe0ae0a) and static label
		// argument pointer checking (50c9bb1) — its published bundle carries
		// `overlayInterfaces` and `staticLabelArgsByCall`. With them off,
		// goscape accepted scripts the pinned compiler rejects.
		Writer: runescript.WriterConfig{
			Jag: &runescript.JagWriterConfig{Output: serverOut},
		},
	}
	var printed bytes.Buffer
	cfg.Handler = &diagnostics.BaseDiagnosticsHandler{Out: io.MultiWriter(os.Stdout, &printed)}
	references, err := runescript.Compile(cfg)
	if err != nil {
		return nil, newScriptErrors(err, printed.String(), srcDir)
	}
	return references, nil
}

// ScriptErrors is a compile of the scripts that failed. The diagnostics
// themselves, with the source lines they point at, have been printed by then.
type ScriptErrors struct {
	Err error
	// Lines are the errors as Engine-TS's packer reports them, each
	// "<file>:<line>:<column>: <message>" with the file as srcDir names it.
	Lines []string
}

func (e *ScriptErrors) Error() string { return "RunServerCompiler: " + e.Err.Error() }
func (e *ScriptErrors) Unwrap() error { return e.Err }

var diagnosticLine = regexp.MustCompile(`^(.+:\d+:\d+): ([A-Z_]+): (.*)$`)

// newScriptErrors picks the errors out of what the compiler printed, as TS
// Compiler.ts compileScripts does (@fba2f4a3): everything but the warnings.
func newScriptErrors(err error, printed, srcDir string) *ScriptErrors {
	e := &ScriptErrors{Err: err}
	abs, absErr := filepath.Abs(srcDir)
	for line := range strings.Lines(printed) {
		m := diagnosticLine.FindStringSubmatch(strings.TrimRight(line, "\r\n"))
		if m == nil || m[2] == "WARNING" {
			continue
		}
		at := m[1]
		if absErr == nil {
			at = strings.Replace(at, abs, srcDir, 1)
		}
		e.Lines = append(e.Lines, at+": "+m[3])
	}
	if len(e.Lines) == 0 {
		e.Lines = []string{"Script compiler failed", err.Error()}
	}
	return e
}

// pointerNameAliases maps the "_2"-suffixed names from pkg/script.Pointers
// to the dot-prefixed Representation strings used by pointer.ForName.
// NAI-212-D-POINTER-NAME-TRANSLATION.
var pointerNameAliases = map[string]string{
	"active_player2":   ".active_player",
	"active_npc2":      ".active_npc",
	"active_loc2":      ".active_loc",
	"active_obj2":      ".active_obj",
	"p_active_player2": ".p_active_player",
}

// translatePointerNameList rewrites each comma-separated name in s using
// pointerNameAliases. Names with no alias are preserved as-is.
func translatePointerNameList(s string) string {
	if s == "" {
		return s
	}
	parts := strings.Split(s, ",")
	for i, name := range parts {
		if alias, ok := pointerNameAliases[strings.TrimSpace(name)]; ok {
			parts[i] = alias
		}
	}
	return strings.Join(parts, ",")
}

// translateCommandPointerNames rewrites all pointer-name values in the
// six pointer maps of a command CompilerTypeInfo.
func translateCommandPointerNames(cmd *runescript.CompilerTypeInfo) {
	for k, v := range cmd.Require {
		cmd.Require[k] = translatePointerNameList(v)
	}
	for k, v := range cmd.Require2 {
		cmd.Require2[k] = translatePointerNameList(v)
	}
	for k, v := range cmd.Set {
		cmd.Set[k] = translatePointerNameList(v)
	}
	for k, v := range cmd.Set2 {
		cmd.Set2[k] = translatePointerNameList(v)
	}
	for k, v := range cmd.Corrupt {
		cmd.Corrupt[k] = translatePointerNameList(v)
	}
	for k, v := range cmd.Corrupt2 {
		cmd.Corrupt2[k] = translatePointerNameList(v)
	}
}

// LoadCompilerSymbols assembles the symbol map the runescript compiler
// needs to type-check and codegen. Identical to the prep stages
// RunServerCompiler runs before invoking runescript.Compile.
//
// srcDir: directory containing scripts/ and pack/ subdirs.
// dataPackDir: cache directory with the 8 .dat/.idx pairs (read back
// the cache PackConfigs writes).
//
// The NAI-212-D-POINTER-NAME-TRANSLATION translation is applied to the
// "command" entry so callers can invoke runescript.Compile directly
// with the returned map.
func LoadCompilerSymbols(srcDir, dataPackDir string) (map[string]*runescript.CompilerTypeInfo, error) {
	loaders, err := loadConfigs(dataPackDir)
	if err != nil {
		return nil, fmt.Errorf("LoadCompilerSymbols: %w", err)
	}
	bridged, err := bridgedSymbolsCore(srcDir, loaders)
	if err != nil {
		return nil, fmt.Errorf("LoadCompilerSymbols: %w", err)
	}
	return bridged, nil
}

// LoadSourceSymbols is LoadCompilerSymbols for a source tree that has no
// packed cache beside it: the symbols the pack/*.pack name tables, the
// constants and the engine's own tables give, with nothing of what the packed
// configs add (a variable's or a param's type, a table's columns, which
// inventories are protected). It is what the compiler fixture's cut of the
// reference tree is compiled with (testdata/literals*, tools/compilerdiff).
func LoadSourceSymbols(srcDir string) (map[string]*runescript.CompilerTypeInfo, error) {
	bridged, err := bridgedSymbolsCore(srcDir, emptyConfigLoaders())
	if err != nil {
		return nil, fmt.Errorf("LoadSourceSymbols: %w", err)
	}
	return bridged, nil
}

// bridgedSymbolsCore runs buildSymbolsCore and converts each entry into the
// runescript.CompilerTypeInfo shape runescript.Compile consumes, applying
// the NAI-212-D-POINTER-NAME-TRANSLATION rewrite to the "command" entry.
// Shared prep chain between LoadCompilerSymbols and runServerCompilerCore.
//
// NAI-212-D-POINTER-NAME-TRANSLATION: pkg/script.Pointers uses
// "active_player2" / "active_npc2" / "active_loc2" / "active_obj2" /
// "p_active_player2" naming (matching TS ScriptOpcodePointers.ts), but
// pkg/pack/compiler/pointer.ForName resolves by Representation
// (".active_player", ".active_npc", etc.) rather than by static-property
// name ("active_player2"). Translate the "_2" suffixed names in the
// bridged command TypeInfo's pointer maps so LoadSpecialSymbols can
// resolve them. Permanent deviation: the mismatch lives across two
// independently-ported packages; fixing it in pointer/type.go would
// require adding a secondary alias map there.
func bridgedSymbolsCore(srcDir string, loaders *configLoaders) (map[string]*runescript.CompilerTypeInfo, error) {
	symbols, err := buildSymbolsCore(srcDir, loaders)
	if err != nil {
		return nil, err
	}
	bridged := make(map[string]*runescript.CompilerTypeInfo, len(symbols))
	for k, v := range symbols {
		bridged[k] = ToCompilerTypeInfo(v)
	}
	if cmd, ok := bridged["command"]; ok {
		translateCommandPointerNames(cmd)
	}
	return bridged, nil
}
