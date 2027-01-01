package login

import (
	"flag"
	"fmt"
	"net"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/zsrv/goscape/pkg/util/log"
)

const (
	AuthModeLocal   = "local"
	AuthModeAccount = "account"
)

type Config struct {
	LogLevel             *log.Level `yaml:"log_level"` // optional per-module override; nil = inherit global
	GRPCListenAddress    string     `yaml:"grpc_listen_address"`
	SavePath             string     `yaml:"save_path"`
	GRPCListenPort       int        `yaml:"grpc_listen_port"`
	BCryptCost           int        `yaml:"bcrypt_cost"`
	AutoRegister         bool       `yaml:"auto_register"`
	AutoSubscribeMembers bool       `yaml:"auto_subscribe_members"`
	Enable               bool       `yaml:"enable"`
	// NodeHopTime is the world-hop cooldown: a non-staff account that
	// gracefully logged out of a DIFFERENT world is rejected with
	// LOGIN_RESULT_HOP_TIMER (+remaining) until this long after
	// logout_time. Mirrors TS Environment NODE_HOP_TIME (45000ms,
	// Environment.ts:55 @2e3bcf43) consumed by LoginServer.ts:327-346.
	// (Upstream quirk: Environment.ts:55 reads env var NODE_MAX_NPCS for
	// this value — a TS copy-paste bug; only the 45000 default is ever
	// effective, which is what this flag mirrors.)
	// Placed on the LOGIN module (the TS consumer is LoginServer), not
	// the world config.
	NodeHopTime time.Duration `yaml:"node_hop_time"`
	// SessionRetention is how long the record of a login is kept: when it was,
	// from which address, and the id that the events of the stay go by. Nothing
	// in goscape reads it; it is there for whoever looks into an account. 0 is
	// for good.
	SessionRetention time.Duration `yaml:"session_retention"`
	// AuthMode selects credential verification: "local" (default) is the
	// TS-faithful path — bcrypt against account.password with the
	// lowercase quirk, auto-register honored. "account" delegates to the
	// account module's VerifyGameLogin gRPC (character name + portal
	// account password, case-sensitive, no auto-register).
	AuthMode           string `yaml:"auth_mode"`
	AccountGRPCAddress string `yaml:"account_grpc_address"`

	// Listener, when non-nil, is served instead of binding
	// GRPCListenAddress:GRPCListenPort, and GRPCListenPort is ignored.
	// Set by embedders running login on an in-memory transport.
	Listener net.Listener `yaml:"-"`

	// InternalToken is the shared secret of the top-level internal_grpc
	// section (pkg/grpcauth), copied here by the app root. When set, the
	// login server asks every caller for it and presents it to the account
	// service. Empty = no check, as before the section existed.
	InternalToken string `yaml:"-"`
}

func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.GRPCListenAddress, "login.grpc-listen-address", "127.0.0.1", "Login server gRPC listen address.")
	f.IntVar(&c.GRPCListenPort, "login.grpc-listen-port", 2004, "Login server gRPC listen port.")
	f.StringVar(&c.SavePath, "login.save-path", "data/players", "Player save file root directory.")
	f.IntVar(&c.BCryptCost, "login.bcrypt-cost", 10, "bcrypt work factor for password hashing.")
	f.BoolVar(&c.AutoRegister, "login.auto-register", true, "Automatically create accounts on first login.")
	f.BoolVar(&c.AutoSubscribeMembers, "login.auto-subscribe-members", true, "Automatically upgrade non-member accounts to members on member worlds.")
	f.BoolVar(&c.Enable, "login.enable", false, "Whether to run the login module.")
	f.DurationVar(&c.NodeHopTime, "login.node-hop-time", 45*time.Second, "Mirror of TS NODE_HOP_TIME: world-hop cooldown after a graceful logout on another world (hop-timer login reject).")
	f.DurationVar(&c.SessionRetention, "login.session-retention", 180*24*time.Hour, "How long the record of a login (time, address) is kept. 0: for good; anything else must be at least 24h.")
	f.StringVar(&c.AuthMode, "login.auth-mode", AuthModeLocal, "Credential verification mode: local (TS-faithful bcrypt) or account (delegate to account module).")
	f.StringVar(&c.AccountGRPCAddress, "login.account-grpc-address", "", "AccountService gRPC address (host:port). Required when login.auth-mode=account.")
}

// Validate enforces runtime invariants (docs/PORTING.md Arc 18 CFG-1).
// When the module is disabled it short-circuits — the values are not
// consulted by any live code path.
func (c *Config) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.BCryptCost < bcrypt.MinCost || c.BCryptCost > bcrypt.MaxCost {
		return fmt.Errorf("login: BCryptCost must be in [%d, %d], got %d", bcrypt.MinCost, bcrypt.MaxCost, c.BCryptCost)
	}
	// An injected listener makes GRPCListenPort meaningless — skip the
	// range check rather than force embedders to set a fake port.
	if c.Listener == nil && (c.GRPCListenPort < 1 || c.GRPCListenPort > 65535) {
		return fmt.Errorf("login: GRPCListenPort must be in [1, 65535], got %d", c.GRPCListenPort)
	}
	if c.SavePath == "" {
		return fmt.Errorf("login: SavePath must be non-empty when login.enable=true")
	}
	if c.NodeHopTime < 0 {
		return fmt.Errorf("login: NodeHopTime must be >= 0, got %v", c.NodeHopTime)
	}
	if c.SessionRetention != 0 && c.SessionRetention < 24*time.Hour {
		return fmt.Errorf("login: session_retention must be 0 (keep for good) or at least 24h, got %v", c.SessionRetention)
	}
	switch c.AuthMode {
	case AuthModeLocal:
	case AuthModeAccount:
		if c.AccountGRPCAddress == "" {
			return fmt.Errorf("login: account_grpc_address must be set when auth_mode=account")
		}
		if c.AutoRegister {
			return fmt.Errorf("login: auto_register=true conflicts with auth_mode=account (accounts are created by the portal)")
		}
	default:
		return fmt.Errorf("login: auth_mode must be one of [local, account], got %q", c.AuthMode)
	}
	return nil
}
