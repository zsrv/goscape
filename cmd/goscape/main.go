package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/drone/envsubst"
	"go.yaml.in/yaml/v2"

	"github.com/goscape/goscape-services/pkg/admin"
	"github.com/goscape/goscape-services/pkg/dskit/flagext"
	"github.com/goscape/goscape-services/pkg/util/build"
	"github.com/goscape/goscape-services/pkg/util/log"
	"github.com/zsrv/goscape/cmd/goscape/app"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// options are the flags that are about this run and not about the server, so
// that the configuration does not have them.
type options struct {
	version bool // print the version
	verify  bool // check the configuration
	health  bool // ask the running server whether it is ready
}

// run is main, and returns the exit code.
func run(args []string, stdout, stderr io.Writer) int {
	config, opts, err := loadConfig(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "failed to parse config: %v\n", err)
		return 1
	}

	if opts.version {
		fmt.Fprintln(stdout, "goscape", build.String())
		return 0
	}
	if opts.health {
		ctx, cancel := context.WithTimeout(context.Background(), healthTimeout)
		defer cancel()
		if err := admin.Check(ctx, config.Admin.Listen); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		fmt.Fprintln(stdout, "ready")
		return 0
	}

	// The world logs during its tick: what takes the log must not stop it.
	logs, err := log.NewQueue(stdout, config.LogFormat)
	if err != nil {
		fmt.Fprintf(stderr, "failed to create logger: %v\n", err)
		return 1
	}
	defer logs.Close(logTimeout)
	config.LogOutput = logs
	logger, err := log.NewLogger(slog.Level(config.LogLevel), config.LogFormat, logs, log.WithSourceFormat(config.LogSource))
	if err != nil {
		fmt.Fprintf(stderr, "failed to create logger: %v\n", err)
		return 1
	}

	isValid := configIsValid(logger, config)
	if opts.verify {
		if !isValid {
			return 1
		}
		return 0
	}
	if !isValid {
		// A configuration that is refused here would fail later otherwise,
		// with half of the modules running.
		logger.Error("configuration invalid; refusing to start")
		return 1
	}

	g, err := app.New(logger, *config)
	if err != nil {
		logger.Error("error initializing goscape", "err", err)
		return 1
	}

	logger.Info("starting goscape", "target", config.Target, "version", build.Version, "revision", build.Revision)

	if err := g.Run(); err != nil {
		logger.Error("error running goscape", "err", err)
		return 1
	}
	return 0
}

// logTimeout is how long the end of the program waits for the rest of its log.
const logTimeout = 5 * time.Second

// healthTimeout is for the whole of --health. What asks (Docker, for one) has a
// limit of its own, usually a longer one.
const healthTimeout = 5 * time.Second

// configIsValid runs hard validation and warns the user for suspect
// configurations. Only Validate errors make the config invalid — CheckConfig
// warnings are logged but never fail verification (a warning that fails
// --config.verify would be a contradiction: warnings describe configs that
// can still boot, just suspiciously).
func configIsValid(logger *slog.Logger, config *app.Config) bool {
	if err := config.Validate(); err != nil {
		logger.Error("configuration invalid", "err", err)
		return false
	}
	if warnings := config.CheckConfig(); len(warnings) > 0 {
		for _, w := range warnings {
			output := []any{"msg", w.Message}
			if w.Explain != "" {
				output = append(output, "explain", w.Explain)
			}
			logger.Warn("configuration warnings exist", output...)
		}
	}
	return true
}

// loadConfig returns the configuration: the defaults, then the file, then the
// command line. With options.version there is none, so that `goscape --version`
// needs no file.
func loadConfig(args []string, stderr io.Writer) (*app.Config, options, error) {
	const (
		configFileOption      = "config.file"
		configExpandEnvOption = "config.expand-env"
		configVerifyOption    = "config.verify"
		healthOption          = "health"
		versionOption         = "version"
	)

	var (
		configFile      string
		configExpandEnv bool
		opts            options
	)

	// The command line goes on top of the file, and says which file that is:
	// so it is read twice, here for these flags alone. Parse stops at the
	// first flag it does not know, so it is tried again from each argument on.
	pre := flag.NewFlagSet("", flag.ContinueOnError)
	pre.SetOutput(io.Discard)
	pre.StringVar(&configFile, configFileOption, "", "")
	pre.BoolVar(&configExpandEnv, configExpandEnvOption, false, "")
	pre.BoolVar(&opts.verify, configVerifyOption, false, "")
	pre.BoolVar(&opts.health, healthOption, false, "")
	pre.BoolVar(&opts.version, versionOption, false, "")
	for rest := args; len(rest) > 0; rest = rest[1:] {
		_ = pre.Parse(rest)
	}

	if opts.version {
		return nil, opts, nil
	}

	// load config defaults and register flags
	config := &app.Config{}
	fs := flag.NewFlagSet("goscape", flag.ContinueOnError)
	fs.SetOutput(stderr)
	config.RegisterFlagsAndApplyDefaults(fs)

	// overlay with config file if provided
	if configFile != "" {
		buf, err := os.ReadFile(configFile)
		if err != nil {
			return nil, opts, fmt.Errorf("failed to read configFile %s: %w", configFile, err)
		}

		if configExpandEnv {
			s, err := envsubst.EvalEnv(string(buf))
			if err != nil {
				return nil, opts, fmt.Errorf("failed to expand env vars from configFile %s: %w", configFile, err)
			}
			buf = []byte(s)
		}

		err = yaml.UnmarshalStrict(buf, config)
		if err != nil {
			return nil, opts, fmt.Errorf("failed to parse configFile %s: %w", configFile, err)
		}
	}

	// overlay with cli
	flagext.IgnoredFlag(fs, configFileOption, "Configuration file to load")
	flagext.IgnoredBoolFlag(fs, configExpandEnvOption, "Replace ${VAR} in the config file with the environment variable VAR")
	flagext.IgnoredBoolFlag(fs, configVerifyOption, "Verify configuration and exit")
	flagext.IgnoredBoolFlag(fs, healthOption, "Ask the server that runs with this configuration, at admin.listen, whether it is ready, and exit: with 0 if it is, with 1 if not")
	flagext.IgnoredBoolFlag(fs, versionOption, "Print version information and exit")
	if err := fs.Parse(args); err != nil {
		return nil, opts, err
	}
	if fs.NArg() > 0 {
		// Flags after it would be ignored without a word.
		return nil, opts, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	return config, opts, nil
}
