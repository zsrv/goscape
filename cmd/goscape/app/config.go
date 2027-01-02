package app

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/goscape/goscape-services/modules/account"
	"github.com/goscape/goscape-services/modules/developer"
	"github.com/goscape/goscape-services/modules/feed"
	"github.com/goscape/goscape-services/modules/friends"
	"github.com/goscape/goscape-services/modules/hiscore"
	"github.com/goscape/goscape-services/modules/login"
	packetcapturemodule "github.com/goscape/goscape-services/modules/packetcapture"
	"github.com/goscape/goscape-services/modules/playerdata"
	telemetrymodule "github.com/goscape/goscape-services/modules/telemetry"
	"github.com/goscape/goscape-services/modules/website"
	"github.com/goscape/goscape-services/pkg/admin"
	"github.com/goscape/goscape-services/pkg/gamedb"
	"github.com/goscape/goscape-services/pkg/grpcauth"
	"github.com/goscape/goscape-services/pkg/util/log"
	"github.com/zsrv/goscape/modules/ondemand"
	"github.com/zsrv/goscape/modules/world"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
)

type Config struct {
	Target    string           `yaml:"target,omitempty"`
	LogFormat string           `yaml:"log_format,omitempty"`
	LogLevel  log.Level        `yaml:"log_level,omitempty"`  // global log level, default for modules too
	LogSource log.SourceFormat `yaml:"log_source,omitempty"` // how the `source` attribute is rendered
	LogOutput io.Writer        `yaml:"-"`                    // where the modules log to, set by the program; nil is stdout

	// Admin is the optional supervisor HTTP listener (GET /healthz, GET
	// /readyz). Empty admin.listen — the default — binds nothing.
	Admin admin.Config `yaml:"admin,omitempty"`

	// ShutdownDelay is how long to wait between SIGTERM and actually
	// stopping the modules. During that window /readyz and the gRPC health
	// service report not-ready, so an orchestrator has time to take this
	// pod out of its Service endpoints before it stops serving. 0 (the
	// default) stops immediately, exactly as before.
	ShutdownDelay time.Duration `yaml:"shutdown_delay,omitempty"`

	Database gamedb.Config `yaml:"database,omitempty"`

	// InternalGRPC is the shared secret the game services present to each
	// other over gRPC (pkg/grpcauth). It is one top-level value, not a key
	// per module, because it only works when every service holds the same
	// one. The init functions hand it to the modules that listen or dial.
	InternalGRPC grpcauth.Config `yaml:"internal_grpc,omitempty"`

	OnDemand   ondemand.Config   `yaml:"ondemand,omitempty"`
	Friends    friends.Config    `yaml:"friends,omitempty"`
	Login      login.Config      `yaml:"login,omitempty"`
	World      world.Config      `yaml:"world,omitempty"`
	Account    account.Config    `yaml:"account,omitempty"`
	Hiscore    hiscore.Config    `yaml:"hiscore,omitempty"`
	Feed       feed.Config       `yaml:"feed,omitempty"`
	PlayerData playerdata.Config `yaml:"playerdata,omitempty"`
	Website    website.Config    `yaml:"website,omitempty"`
	Developer  developer.Config  `yaml:"developer,omitempty"`

	// Telemetry and PacketCapture are user-invisible modules: they are never
	// a --target, they run whenever their own `enabled:` is true, and both
	// default to off.
	Telemetry     telemetrymodule.Config     `yaml:"telemetry,omitempty"`
	PacketCapture packetcapturemodule.Config `yaml:"packetcapture,omitempty"`
}

func NewDefaultConfig() *Config {
	defaultConfig := &Config{}
	defaultFS := flag.NewFlagSet("", flag.PanicOnError)
	defaultConfig.RegisterFlagsAndApplyDefaults(defaultFS)
	return defaultConfig
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	c.Target = SingleBinary

	// Global settings

	f.StringVar(&c.Target, "target", SingleBinary, "Target module: ondemand, world, login, friends, account, hiscore, feed, playerdata, website, developer, or all. Dependencies are pulled in (world pulls in login and friends; ondemand pulls in world), and each module still runs only if its <module>.enable is true.")
	f.TextVar(&c.LogLevel, "log.level", log.Level(slog.LevelInfo), "Only log messages with the given severity or above. Valid levels: [trace, debug, info, warn, error]")
	f.StringVar(&c.LogFormat, "log.format", "text", "Output log messages in the given format. Valid formats: [text, json]")
	f.TextVar(&c.LogSource, "log.source", log.SourceRelative, "Render the source attribute as a path. relative (default): module-root-relative, e.g. modules/world/file.go:42 (clickable from the repo root). short: filename only. full: the compiler's path.")
	f.DurationVar(&c.ShutdownDelay, "shutdown-delay", 0, "How long to wait between SIGTERM and shutdown. After receiving SIGTERM, /readyz and the gRPC health service report not-ready/NOT_SERVING.")

	// Everything else

	c.Admin.RegisterFlagsAndApplyDefaults(f)
	c.Database.RegisterFlagsAndApplyDefaults(f)
	c.OnDemand.RegisterFlagsAndApplyDefaults(f)
	c.Friends.RegisterFlagsAndApplyDefaults(f)
	c.Login.RegisterFlagsAndApplyDefaults(f)
	c.World.RegisterFlagsAndApplyDefaults(f)
	c.Account.RegisterFlagsAndApplyDefaults(f)
	c.Hiscore.RegisterFlagsAndApplyDefaults(f)
	c.Feed.RegisterFlagsAndApplyDefaults(f)
	c.PlayerData.RegisterFlagsAndApplyDefaults(f)
	c.Website.RegisterFlagsAndApplyDefaults(f)
	c.Developer.RegisterFlagsAndApplyDefaults(f)
	c.Telemetry.RegisterFlagsAndApplyDefaults(f)
	packetcapturemodule.RegisterFlagsAndApplyDefaults(&c.PacketCapture, f)
}

// ReadYAML puts what a configuration file says over what c has. What the file
// does not say stays, and so does what it names without a value ("world:"). A
// key that there is none of is an error, and so is a second document, which
// would go unread.
func (c *Config) ReadYAML(text []byte) error {
	l, err := yaml.NewLoader(bytes.NewReader(text), yaml.WithKnownFields())
	if err != nil {
		return err
	}
	switch err := l.Load(c); {
	case errors.Is(err, io.EOF): // nothing but comments
		return nil
	case err != nil:
		return err
	}
	var more yaml.Node
	switch err := l.Load(&more); {
	case errors.Is(err, io.EOF):
		return nil
	case err != nil:
		return err
	}
	return fmt.Errorf("line %d: a second document begins, and only one is read", more.Line)
}

// Validate fans out to each module's Validate, returning the first error.
//
// CFG-2 (Arc 18) fanned out world; arch-29.5 completes the fan-out —
// --config.verify used to green-light login/friends/ondemand configs that
// then failed at boot. World, Login, and Friends each short-circuit
// internally on !c.Enable; OnDemand.Validate does not (it only guards
// WsTokenProtection), so the call is gated here instead.
//
// Database, Login, Friends, OnDemand, Telemetry, and PacketCapture's own
// Validate errors already self-prefix ("database: ...", "login: ...",
// "friends: ...", "ondemand: ...", "telemetry: ...", "packetcapture: ..."),
// so they're returned unwrapped here to avoid a doubled prefix. World's
// Validate instead uses flag-style prefixes (e.g. "world.tcp-listen-port"),
// so it still needs the "world: " wrap added here.
//
// Telemetry goes through the module-level Validate, never the embedded
// Config.Validate: the module accepts an otlp-only shape (enabled with no
// Kafka brokers) that the embedded one reads as a missing broker list. See
// modules/telemetry.Validate.
//
// PacketCapture is validated through packetCaptureConfig so the brokers it
// inherits from telemetry are in place first — otherwise a capture that
// deliberately names no brokers of its own would fail here on the very
// value initPacketCapture is about to supply.
func (c *Config) Validate() error {
	if err := c.Database.Validate(); err != nil {
		return err
	}
	if err := c.InternalGRPC.Validate(); err != nil {
		return err
	}
	if err := c.Admin.Validate(); err != nil {
		return err
	}
	if err := c.World.Validate(); err != nil {
		return fmt.Errorf("world: %w", err)
	}
	if err := c.Login.Validate(); err != nil {
		return err
	}
	if err := c.Friends.Validate(); err != nil {
		return err
	}
	if c.OnDemand.Enable {
		if err := c.OnDemand.Validate(); err != nil {
			return err
		}
	}
	if err := c.Account.Validate(); err != nil {
		return err
	}
	if err := c.Hiscore.Validate(); err != nil {
		return err
	}
	if err := c.Feed.Validate(); err != nil {
		return err
	}
	if err := c.PlayerData.Validate(); err != nil {
		return err
	}
	if err := c.Website.Validate(); err != nil {
		return err
	}
	if err := c.Developer.Validate(); err != nil {
		return err
	}
	if err := telemetrymodule.Validate(&c.Telemetry); err != nil {
		return err
	}
	capture := c.packetCaptureConfig()
	if err := capture.Validate(); err != nil {
		return err
	}
	return nil
}

// packetCaptureConfig returns the packetcapture config with the values it
// borrows from its neighbours filled in: the revision, world ID and deployment
// profile it tags rows with, and the Kafka brokers it falls back to when it names none
// of its own. None is its own, so an operator
// enabling capture on a telemetry-exporting server flips one knob
// (packetcapture.enabled).
//
// The receiver is not mutated — c.PacketCapture stays the config as written,
// and both Validate and initPacketCapture read the resolved copy from here so
// the two cannot drift.
func (c *Config) packetCaptureConfig() packetcapturemodule.Config {
	cfg := c.PacketCapture
	cfg.Revision = revision.Expected
	cfg.WorldID = int32(c.World.NodeID)
	cfg.Profile = c.World.NodeProfile
	if len(cfg.Kafka.Brokers) == 0 {
		cfg.Kafka.Brokers = c.Telemetry.Kafka.Brokers
	}
	return cfg
}

// CheckConfig checks if config values are suspect and returns a bundled list
// of warnings and explanation. Unlike Validate, a non-empty result does not
// indicate an invalid configuration — the server can still start.
//
// arch-29.5: ondemand and world each carry their own copy of node_id,
// node_port/tcp_listen_port, and node_members (documented in their Config
// structs — cross-importing would break dskit module independence).
// Operators running both modules together must keep them in sync by hand;
// this only warns when they drift, since /rs2.cgi would otherwise silently
// advertise the wrong values to the Java applet.
func (c *Config) CheckConfig() []ConfigWarning {
	var warnings []ConfigWarning

	if c.World.Enable && c.OnDemand.Enable {
		if c.OnDemand.Port != c.World.TCPListenPort {
			warnings = append(warnings, ConfigWarning{
				Message: "ondemand.node_port does not match world.tcp_listen_port",
				Explain: "/rs2.cgi will advertise a game port the world is not listening on",
			})
		}
		if c.OnDemand.NodeID != c.World.NodeID {
			warnings = append(warnings, ConfigWarning{
				Message: "ondemand.node_id does not match world.node_id",
			})
		}
		if c.OnDemand.Members != c.World.NodeMembers {
			warnings = append(warnings, ConfigWarning{
				Message: "ondemand.node_members does not match world.node_members",
			})
		}
	}

	return warnings
}

// ConfigWarning bundles message and explanation strings in one structure.
type ConfigWarning struct {
	Message string
	Explain string
}
