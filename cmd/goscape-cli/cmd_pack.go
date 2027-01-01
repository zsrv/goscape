package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/goscape/goscape-services/pkg/util/log"
	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/packall"
)

// registerVerifyFlags adds the three build-verification flags to fs and
// returns a func that reads them back as a pack.Verify once fs is parsed.
//
// They are Engine-TS's build.verify / build.verifyFolder / build.verifyPack
// (data/config/world.json; BUILD_VERIFY / BUILD_VERIFY_FOLDER /
// BUILD_VERIFY_PACK in a legacy .env) with TS's defaults, all true
// (src/util/WorldConfig.ts:138-140 @ 1d25566c).
func registerVerifyFlags(fs *flag.FlagSet) func() pack.Verify {
	verify := fs.Bool("verify", true,
		"Engine-TS build.verify (BUILD_VERIFY). Fail the pack when a packed archive (title, config, interface, "+
			"textures, wordenc, sounds) does not match the checksum pinned for the reference content, or when a "+
			"transmitted config (flo, idk, loc, npc, obj, seq, spotanim, varp, varbit) and its pack/<type>.pack "+
			"disagree. Content other than the pinned reference tree needs --verify=false; new transmitted configs "+
			"are then given the next free id.")
	verifyFolder := fs.Bool("verify-folder", true,
		"Engine-TS build.verifyFolder (BUILD_VERIFY_FOLDER). Fail the pack when a script is not inside a "+
			"\"scripts\" directory, a config not inside a \"configs\" directory or an interface not inside an "+
			"\"interfaces\" directory.")
	verifyPack := fs.Bool("verify-pack", true,
		"Engine-TS build.verifyPack (BUILD_VERIFY_PACK). Fail the pack when pack/texture.pack names a texture "+
			"with no .png under textures/.")
	return func() pack.Verify {
		return pack.VerifySettings(*verify, *verifyFolder, *verifyPack)
	}
}

// runPack implements the `pack` verb: parses flags, calls
// packall.Build, returns an exit code.
//
// stderr receives both flag-parse error output and slog logger
// output. stdout is unused — pack has no human-readable success
// output beyond the logger.
//
// Exit codes:
//
//	0 — success (or `-h`/`--help` print)
//	1 — logger init failed or packall.Build returned an error. A failed
//	    build verification is one of those: Engine-TS's tools/pack/Build.ts
//	    prints the error and exits 1.
//	2 — flag parse error
func runPack(args []string, stdout, stderr io.Writer) int {
	_ = stdout // unused
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(stderr)

	srcDir := fs.String("src-dir", "data/src",
		"Source content directory.")
	outDir := fs.String("out-dir", "data/pack",
		"Output directory.")
	dataPackDir := fs.String("datapack-dir", "",
		"Entity-type cache directory (default: --out-dir).")
	rawDir := fs.String("raw-dir", "data/raw",
		"Engine-owned raw blobs directory (contains wordenc Jagfile).")
	verify := registerVerifyFlags(fs)

	var logLevel slog.Level = slog.LevelInfo
	fs.TextVar(&logLevel, "log.level", logLevel,
		"Log severity (debug|info|warn|error).")
	logFormat := fs.String("log.format", "text",
		"Log format (text|json).")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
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

	logger.Info("packing",
		"src_dir", *srcDir,
		"out_dir", *outDir,
		"datapack_dir", dpd,
	)
	if _, err := packall.Build(*srcDir, *outDir, dpd, *rawDir, verify()); err != nil {
		if errors.Is(err, pack.ErrVerify) {
			logger.Error("pack failed: build verification", "err", err,
				"hint", "the content did not pass Engine-TS's build verification, which is on by default and "+
					"pinned to the reference content tree; see --verify, --verify-folder and --verify-pack")
			return 1
		}
		logger.Error("pack failed", "err", err)
		return 1
	}
	logger.Info("pack succeeded")
	return 0
}
