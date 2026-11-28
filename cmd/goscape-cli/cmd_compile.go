package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
	"github.com/zsrv/goscape/pkg/util/log"
)

// runCompile implements the `compile` verb: the script-compile step of
// `pack`, on its own. For the same tree and the same packed config data it
// writes the script.dat / script.idx the pack writes:
//
//   - it compiles <src-dir>/scripts, as the pack does (at this pin TS runs
//     `java -jar RuneScriptCompiler.jar` with no arguments, PackAll.ts:49-57
//     @3c16994c; the jar's neptune.toml names the scripts directory as its
//     one source). A path may be given to compile less: one file or one
//     sub-directory. Whatever is walked, a script's source name is recorded
//     relative to <src-dir>/scripts, so its bytes are the ones the pack
//     writes for it;
//   - it first brings pack/script.pack up to date (pack.RegenScriptPack; TS
//     regenScriptPack, run by revalidatePack before every compile,
//     tools/pack/PackFile.ts:178-189 @3c16994c). The compiler takes script
//     ids from that file, and a script that has none ends the compile, here
//     as in the jar (RUN: "java.lang.IllegalStateException: Unable to find id
//     for ServerScriptSymbol(…)", exit 1) — a script whose header does not
//     begin its line, which Engine-TS does not number;
//   - the symbols (compiler.LoadCompilerSymbols), the feature flags
//     (compiler.ServerCompileFeatures — without them the reference content
//     does not pass the pointer checker), pointer checking (on) and the
//     writer (script.dat + script.idx under <out-dir>/server) are the
//     pack's;
//   - --datapack-dir defaults to --out-dir, as for `pack`.
//
// With --check nothing is written, the script index included: the compile
// uses the index as it would be written (pack.ScriptIndex).
//
// stderr receives both flag-parse error output and slog logger
// output. stdout is unused — compile has no human-readable success
// output beyond the logger.
//
// Exit codes:
//
//	0 — success (or `-h`/`--help` print)
//	1 — symbol load failed, compile failed, logger init failed, or
//	    temp-dir creation failed
//	2 — flag parse error or more than one positional argument
func runCompile(args []string, stdout, stderr io.Writer) int {
	_ = stdout // unused
	fs := flag.NewFlagSet("compile", flag.ContinueOnError)
	fs.SetOutput(stderr)

	srcDir := fs.String("src-dir", "data/src",
		"Source content directory.")
	dataPackDir := fs.String("datapack-dir", "",
		"Entity-type cache directory (default: --out-dir).")
	check := fs.Bool("check", false,
		"Diagnostics-only mode; write nothing.")
	outDir := fs.String("out-dir", "data/pack",
		"Output directory (not written to when --check is set).")

	var logLevel slog.Level = slog.LevelInfo
	fs.TextVar(&logLevel, "log.level", logLevel,
		"Log severity (debug|info|warn|error).")
	logFormat := fs.String("log.format", "text",
		"Log format (text|json).")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: goscape-cli compile [flags] [path]")
		fmt.Fprintln(fs.Output(), "  path: a .rs2 file or a directory to compile instead of <src-dir>/scripts.")
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	scriptsDir := filepath.Join(*srcDir, "scripts")
	path := scriptsDir
	switch rest := fs.Args(); len(rest) {
	case 0:
	case 1:
		path = rest[0]
	default:
		fmt.Fprintln(stderr, "compile: expected at most one source path")
		return 2
	}

	logger, err := log.NewLogger(logLevel, *logFormat, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "failed to create logger: %v\n", err)
		return 1
	}

	dpd := *dataPackDir
	if dpd == "" {
		dpd = *outDir
	}

	writerOut := filepath.Join(*outDir, "server")
	if *check {
		tmp, err := os.MkdirTemp("", "goscape-cli-compile-*")
		if err != nil {
			logger.Error("failed to create temp dir", "err", err)
			return 1
		}
		defer os.RemoveAll(tmp)
		writerOut = tmp
	} else if err := pack.RegenScriptPack(*srcDir, pack.NoVerify()); err != nil {
		logger.Error("script index update failed", "err", err)
		return 1
	}

	logger.Info("loading compiler symbols",
		"src_dir", *srcDir,
		"datapack_dir", dpd,
	)
	symbols, err := compiler.LoadCompilerSymbols(*srcDir, dpd)
	if err != nil {
		logger.Error("load symbols failed", "err", err)
		return 1
	}

	logger.Info("compiling",
		"path", path,
		"check", *check,
		"writer_out", writerOut,
	)
	cfg := runescript.Config{
		SourcePaths: []string{path},
		SourceRoots: []string{scriptsDir},
		Symbols:     symbols,
		Features:    compiler.ServerCompileFeatures(),
		Writer: runescript.WriterConfig{
			Jag: &runescript.JagWriterConfig{Output: writerOut},
		},
	}
	if *check {
		// the index as a compile would leave it, kept in memory (the symbol
		// loader read the file as it is on disk). Engine-TS reads a name back
		// up to an `=` and gives an empty name no symbol
		// (tools/pack/NameMap.ts:19-34, CompilerSymbols.ts:252-261).
		index, err := pack.ScriptIndex(*srcDir, pack.NoVerify())
		if err != nil {
			logger.Error("script index update failed", "err", err)
			return 1
		}
		// a path outside <src-dir>/scripts is not in that index: its headers
		// are numbered after it, by the same rule (a comment-stripped line
		// that starts with `[`, up to its first `]`)
		if extra, err := headerLines(path, scriptsDir); err != nil {
			logger.Error("script index update failed", "err", err)
			return 1
		} else if len(extra) > 0 {
			have := map[string]bool{}
			next := 0
			for id, name := range index {
				have[name] = true
				next = max(next, id+1)
			}
			for _, name := range extra {
				if !have[name] {
					have[name] = true
					index[next] = name
					next++
				}
			}
		}
		scripts := &runescript.CompilerTypeInfo{Map: map[string]string{}}
		for id, name := range index {
			if name, _, _ = strings.Cut(name, "="); name != "" {
				scripts.Map[strconv.Itoa(id)] = name
			}
		}
		symbols["runescript"] = scripts
	}
	if err := runescript.Compile(cfg); err != nil {
		logger.Error("compile failed", "err", err)
		return 1
	}
	logger.Info("compile succeeded")
	return 0
}

// headerLines returns the script header lines of the .rs2 files at path —
// a file or a directory — as Engine-TS's index reads them, or nothing when
// path lies inside scriptsDir (whose files the index already covers).
func headerLines(path, scriptsDir string) ([]string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(scriptsDir)
	if err != nil {
		return nil, err
	}
	if abs == root || strings.HasPrefix(abs, root+string(filepath.Separator)) {
		return nil, nil
	}
	var names []string
	err = filepath.WalkDir(abs, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(p) != ".rs2" {
			return err
		}
		lines, err := pack.LoadFileFull(p)
		if err != nil {
			return err
		}
		for _, line := range lines {
			if strings.HasPrefix(line, "[") {
				names = append(names, line[:strings.Index(line, "]")+1])
			}
		}
		return nil
	})
	return names, err
}
