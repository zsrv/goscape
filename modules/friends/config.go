package friends

import (
	"flag"
	"fmt"
	"net"
	"time"

	"github.com/zsrv/goscape/pkg/util/log"
)

// Config holds the friends-server module's runtime configuration.
type Config struct {
	LogLevel                *log.Level    `yaml:"log_level"` // optional per-module override; nil = inherit global
	GRPCListenAddress       string        `yaml:"grpc_listen_address"`
	Profile                 string        `yaml:"profile"`
	GRPCListenPort          int           `yaml:"grpc_listen_port"`
	WorldPlayerLimit        int           `yaml:"world_player_limit"`
	Enable                  bool          `yaml:"enable"`
	GracefulShutdownTimeout time.Duration `yaml:"graceful_shutdown_timeout"`

	// Listener, when non-nil, is served instead of binding
	// GRPCListenAddress:GRPCListenPort, and GRPCListenPort is ignored.
	// Set by embedders running friends on an in-memory transport.
	Listener net.Listener `yaml:"-"`

	// InternalToken is the shared secret of the top-level internal_grpc
	// section (pkg/grpcauth), copied here by the app root. When set, the
	// friends server asks every caller for it. Empty = no check, as before
	// the section existed.
	InternalToken string `yaml:"-"`
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.GRPCListenAddress, "friends.grpc-listen-address", "127.0.0.1", "Friends server gRPC listen address.")
	f.IntVar(&c.GRPCListenPort, "friends.grpc-listen-port", 2005, "Friends server gRPC listen port.")
	f.IntVar(&c.WorldPlayerLimit, "friends.world-player-limit", 2000, "Per-world player slot cap.")
	f.StringVar(&c.Profile, "friends.profile", "main", "The single profile this friends server serves (TS FriendServer @2e3bcf43 binds to Environment.NODE_PROFILE, default 'main'; mismatched WORLD_CONNECTs are rejected).")
	f.BoolVar(&c.Enable, "friends.enable", false, "Whether to run the friends module.")
	f.DurationVar(&c.GracefulShutdownTimeout, "friends.graceful-shutdown-timeout", defaultGracefulStopBound, "Bounds how long GracefulStop waits for open streams to close (after Friends.running's closeAll) before shutdown forces a hard Stop.")
}

// Validate enforces runtime invariants (docs/PORTING.md Arc 18 CFG-1 mirror).
// When the module is disabled it short-circuits.
func (c *Config) Validate() error {
	if !c.Enable {
		return nil
	}
	// An injected listener makes GRPCListenPort meaningless — skip the
	// range check rather than force embedders to set a fake port.
	if c.Listener == nil && (c.GRPCListenPort < 1 || c.GRPCListenPort > 65535) {
		return fmt.Errorf("friends: GRPCListenPort must be in [1, 65535], got %d", c.GRPCListenPort)
	}
	if c.WorldPlayerLimit < 1 {
		return fmt.Errorf("friends: WorldPlayerLimit must be >= 1, got %d", c.WorldPlayerLimit)
	}
	if c.Profile == "" {
		return fmt.Errorf("friends: Profile must be non-empty when friends.enable=true")
	}
	// newGRPCServer coerces a non-positive grace to defaultGracefulStopBound
	// rather than wiring shutdown to time.After(0). Reject it here so an
	// operator who writes graceful_shutdown_timeout: 0s gets a clear error
	// instead of a silent 5s fallback (an omitted key keeps the default).
	if c.GracefulShutdownTimeout <= 0 {
		return fmt.Errorf("friends: GracefulShutdownTimeout must be > 0, got %s", c.GracefulShutdownTimeout)
	}
	return nil
}
