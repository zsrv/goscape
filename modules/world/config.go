package world

import (
	"context"
	"flag"
	"fmt"
	"net"
	"time"

	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/io/protocol"
	"github.com/zsrv/goscape/pkg/pack"
	"github.com/zsrv/goscape/pkg/util/log"
)

// TickClock replaces the tick loop's wall clock. With one set
// (Config.TickClock) the world runs a tick only when Wait returns, and
// reports each finished tick to Ran — so an embedder can single-step the
// world and know that everything it sent before a step is what that tick
// saw. It is how the whole-server comparison against Engine-TS (which is
// stepped the same way, by calling World.cycle() once per step) keeps both
// servers on the same tick; nothing in a normal deployment sets it.
type TickClock interface {
	// Wait blocks until the next tick may run and returns true, or returns
	// false once quit is closed (the server is shutting down). It is called
	// on the tick goroutine before each tick, including the first, and
	// before the per-tick drains (disconnect removals, relayed friend
	// actions, the shutdown and autosave checks) that precede the tick body.
	Wait(quit <-chan struct{}) bool
	// Ran is called on the tick goroutine after tick number tick has
	// completed in full: the body, the cycle statistics and the tick
	// counter increment. Output the tick flushed has been handed to the
	// per-connection writers but may not have reached the sockets yet.
	Ran(tick int)
}

type Config struct {
	SignalHandler SignalHandler `yaml:"-"`
	// TickClock, when non-nil, paces the tick loop instead of the 600 ms
	// wall clock (and instead of ::speed). See TickClock.
	TickClock TickClock `yaml:"-"`
	// Listener, when non-nil, is adopted by Listen() instead of binding
	// TCPListenAddress:TCPListenPort, and TCPListenPort is ignored. The
	// accept loop, admission gate and shutdown path are unchanged — they
	// operate on the net.Listener interface. Set by embedders running the
	// world on an in-memory transport. The Server takes ownership and
	// closes it on shutdown exactly as it would a bound listener, so the
	// caller must not close it itself.
	Listener net.Listener `yaml:"-"`
	// LoginServerDialer and FriendsServerDialer, when non-nil, are passed to
	// grpc.WithContextDialer so the bridge RPCs run over an in-memory
	// transport. LoginServerAddress / FriendsServerAddress are then only a
	// gRPC target string — use "passthrough:///login" and
	// "passthrough:///friends", since gRPC still resolves the target even
	// when a dialer is supplied.
	LoginServerDialer   func(context.Context, string) (net.Conn, error) `yaml:"-"`
	FriendsServerDialer func(context.Context, string) (net.Conn, error) `yaml:"-"`
	// InternalToken is the shared secret of the top-level internal_grpc
	// section (pkg/grpcauth), copied here by the app root. When set, the
	// world presents it on every RPC to the login and friends servers.
	// Empty = nothing is sent, as before the section existed.
	InternalToken string `yaml:"-"`
	// Meter is where the world records its metrics (metrics.go): the meter
	// of the telemetry module, handed over by the app root when that module
	// is on. nil = the world records none and does not time its scripts.
	Meter             metric.Meter `yaml:"-"`
	LogLevel          *log.Level   `yaml:"log_level"`
	LogFormat         string       `yaml:"log_format"`
	NodeDebugprocChar string       `yaml:"node_debugproc_char"`
	TCPListenNetwork  string       `yaml:"tcp_listen_network"`
	TCPListenAddress  string       `yaml:"tcp_listen_address"`
	NodeProfile       string       `yaml:"node_profile"`
	CachePath         string       `yaml:"cache_path"`
	ContentPath       string       `yaml:"content_path"`
	// RSAPrivateKeyPath optionally points to a PEM-encoded RSA private key
	// (PKCS#1 or PKCS#8) used to decrypt the login block, replacing the
	// built-in default key in pkg/io/protocol/rsakey.go. Empty (default) uses
	// the built-in key. Mirrors Engine-TS World.ts:104 (data/config/private.pem).
	// The Java client must be rebuilt with the matching public key
	// (Client.java LOGIN_RSAN / LOGIN_RSAE) or every login fails.
	RSAPrivateKeyPath                string             `yaml:"rsa_private_key_path"`
	LoginServerAddress               string             `yaml:"login_server_address"`
	FriendsServerAddress             string             `yaml:"friends_server_address"`
	NodeMaxNPCs                      int                `yaml:"node_max_npcs"`
	TCPServerWriteTimeout            time.Duration      `yaml:"tcp_server_write_timeout"`
	TCPKeepAlivePeriod               time.Duration      `yaml:"tcp_keepalive_period"`
	NodeWalktriggerSetting           WalkTriggerSetting `yaml:"node_walktrigger_setting"`
	TCPServerReadTimeout             time.Duration      `yaml:"tcp_server_read_timeout"`
	ServerGracefulShutdownTimeout    time.Duration      `yaml:"graceful_shutdown_timeout"`
	NodeID                           int                `yaml:"node_id"`
	NodeMaxConnected                 int                `yaml:"node_max_connected"`
	NodeXPRate                       int                `yaml:"node_xp_rate"`
	NodeMaxPlayers                   int                `yaml:"node_max_players"`
	TCPListenPort                    int                `yaml:"tcp_listen_port"`
	NodeLimitBytesPerTrackingSession int                `yaml:"node_limit_bytes_per_tracking_session"`
	NodeMinimumWealthValueEvent      int                `yaml:"node_minimum_wealth_value_event"`
	// NodeRateLimitAddressLogin caps login attempts per remote IP per
	// 60-second window. 0 disables the gate. Only enforced when
	// NodeProduction=true. Mirrors TS Environment.NODE_RATELIMIT_ADDRESS_LOGIN
	// (default 30) at Engine-TS/src/util/Environment.ts:62.
	NodeRateLimitAddressLogin int `yaml:"node_rate_limit_address_login"`
	// NodeRateLimitDeviceLogin caps login attempts per (uid@address)
	// per 15-second window. 0 disables the gate. Only enforced when
	// NodeProduction=true. Mirrors TS Environment.NODE_RATELIMIT_DEVICE_LOGIN
	// (default 5) at Engine-TS/src/util/Environment.ts:63.
	NodeRateLimitDeviceLogin int  `yaml:"node_rate_limit_device_login"`
	NodeMembers              bool `yaml:"node_members"`
	LoginServerEnabled       bool `yaml:"login_server_enabled"`
	FriendsServerEnabled     bool `yaml:"friends_server_enabled"`
	NodeDebugProfile         bool `yaml:"node_debug_profile"`
	NodeDebugSocket          bool `yaml:"node_debug_socket"`
	NodeClientRoutefinder    bool `yaml:"node_client_routefinder"`
	NodeDebug                bool `yaml:"node_debug"`
	NodeSubmitInput          bool `yaml:"node_submit_input"`
	NodeProduction           bool `yaml:"node_production"`
	ContentWatch             bool `yaml:"content_watch"`
	// BuildVerify, BuildVerifyFolder and BuildVerifyPack are Engine-TS's
	// BUILD_VERIFY, BUILD_VERIFY_FOLDER and BUILD_VERIFY_PACK (all true by
	// default, Environment.ts:101-105 @e1dea19f). They govern the world's
	// in-process pack (::rebuild and content_watch): see pkg/pack.Verify.
	BuildVerify       bool `yaml:"build_verify"`
	BuildVerifyFolder bool `yaml:"build_verify_folder"`
	BuildVerifyPack   bool `yaml:"build_verify_pack"`
	Enable            bool `yaml:"enable"`
}

// RegisterFlagsAndApplyDefaults registers flags and applies defaults.
func (c *Config) RegisterFlagsAndApplyDefaults(f *flag.FlagSet) {
	f.StringVar(&c.TCPListenAddress, "world.tcp-listen-address", "127.0.0.1", "TCP world server listen address")
	f.StringVar(&c.TCPListenNetwork, "world.tcp-listen-network", server.DefaultNetwork, "TCP world server listen network, default tcp")
	//f.StringVar(&c.Config.HTTPTLSConfig.TLSCertPath, "ondemand.http-tls-cert-path", "", "HTTP OnDemand server cert path.")
	//f.StringVar(&c.Config.HTTPTLSConfig.TLSKeyPath, "ondemand.http-tls-key-path", "", "HTTP OnDemand server key path.")
	//f.StringVar(&c.Config.HTTPTLSConfig.ClientAuth, "ondemand.http-tls-client-auth", "", "HTTP TLS Client Auth type.")
	//f.StringVar(&c.Config.HTTPTLSConfig.ClientCAs, "ondemand.http-tls-ca-path", "", "HTTP TLS Client CA path.")
	//f.StringVar(&c.Config.CipherSuites, "ondemand.http-tls-cipher-suites", "", "HTTP TLS Cipher Suites.")
	//f.StringVar(&c.Config.MinVersion, "ondemand.http-tls-min-version", "", "HTTP TLS Min Version.")
	f.IntVar(&c.TCPListenPort, "world.tcp-listen-port", 43594, "TCP world server listen port")
	//f.IntVar(&c.Config.HTTPConnLimit, "ondemand.http-conn-limit", 0, "Maximum number of simultaneous http connections, <=0 to disable")
	f.DurationVar(&c.ServerGracefulShutdownTimeout, "world.graceful-shutdown-timeout", 30*time.Second, "Timeout for graceful shutdowns")
	// logger-transport-3 (2026-05-28 audit): TS TcpServer.ts:19 sets the
	// idle-socket timeout to 30000 ms via `s.setTimeout(30000)`. The pre-fix
	// 5s default disconnected idle clients 6x more aggressively than TS,
	// observable as keep-alive connections being killed between game ticks
	// during low-activity periods (debug-socket mode at server.go:830 already
	// bypasses the deadline; this default is for the production read path).
	f.DurationVar(&c.TCPServerReadTimeout, "world.tcp-read-timeout", 30*time.Second, "Read timeout for TCP server")
	f.DurationVar(&c.TCPServerWriteTimeout, "world.tcp-write-timeout", 2*time.Second, "Per-write deadline for the client's outbound socket writer and the drain budget on close. Socket writes never run on the tick goroutine (SEC1 M-2).")
	f.DurationVar(&c.TCPKeepAlivePeriod, "world.tcp-keepalive-period", 30*time.Second,
		"TCP keepalive idle period before first probe; set to 0 to disable")

	f.IntVar(&c.NodeID, "world.node-id", 10, "World ID, offset by 9")
	f.BoolVar(&c.NodeMembers, "world.node-members", true, "Whether members content is available on this world")
	f.IntVar(&c.NodeXPRate, "world.node-xp-rate", 1, "addxp multiplier")
	f.BoolVar(&c.NodeProduction, "world.node-production", false, "Whether to run in production mode")
	f.BoolVar(&c.NodeSubmitInput, "world.node-submit-input", false, "Whether clients should be instructed to submit detailed tracking events to the server")
	f.IntVar(&c.NodeLimitBytesPerTrackingSession, "world.node-limit-bytes-per-tracking-session", 50_000, "Maximum approximate number of bytes allowed per single input tracking session")
	f.IntVar(&c.NodeMinimumWealthValueEvent, "world.node-minimum-wealth-value-event", 10, "")
	f.IntVar(&c.NodeRateLimitAddressLogin, "world.node-rate-limit-address-login", 30, "Max login attempts per remote IP per 60s window when node-production=true. 0 disables.")
	f.IntVar(&c.NodeRateLimitDeviceLogin, "world.node-rate-limit-device-login", 5, "Max login attempts per (uid@address) per 15s window when node-production=true. 0 disables.")
	f.BoolVar(&c.NodeDebug, "world.node-debug", true, "Extra debug info, e.g. missing triggers")
	f.BoolVar(&c.NodeDebugProfile, "world.node-debug-profile", false, "")
	f.BoolVar(&c.NodeDebugSocket, "world.node-debug-socket", false, "")
	f.BoolVar(&c.NodeClientRoutefinder, "world.node-client-route-finder", true, "")
	f.IntVar((*int)(&c.NodeWalktriggerSetting), "world.node-walk-trigger-setting", int(WalkTriggerSettingPlayerpacket), "WalkTriggerSetting: 0=PLAYERPACKET (default), 1=PLAYERSETUP, 2=PLAYERMOVEMENT")
	f.StringVar(&c.NodeProfile, "world.node-profile", "main", "")
	f.StringVar(&c.CachePath, "world.cache-path", "./data/pack", "Cache root; gamemap loads map-pack files from <path>/maps/")
	f.StringVar(&c.ContentPath, "world.content-path", "", "Source content root for ::rebuild's in-process PackAll. Empty disables the cheat.")
	f.StringVar(&c.RSAPrivateKeyPath, "world.rsa-private-key-path", "", "Optional PEM RSA private key (PKCS#1/PKCS#8) for login decryption, replacing the built-in default key. The client must carry the matching public key. Empty uses the built-in key.")
	f.BoolVar(&c.ContentWatch, "world.content-watch", false, "Watch ContentPath subdirs and auto-trigger ::rebuild on changes (debounced 1s). Requires --world.content-path.")
	f.BoolVar(&c.BuildVerify, "world.build-verify", true, "Mirror of TS BUILD_VERIFY: the in-process pack (::rebuild, content watch) fails when a packed client config file or the interface archive does not match the checksum pinned for the reference content, or when a transmitted config and its pack/<type>.pack disagree. Content other than the pinned reference tree needs false.")
	f.BoolVar(&c.BuildVerifyFolder, "world.build-verify-folder", true, "Mirror of TS BUILD_VERIFY_FOLDER: the in-process pack fails when a script, config or interface file is not inside a scripts, configs or interfaces directory.")
	f.BoolVar(&c.BuildVerifyPack, "world.build-verify-pack", true, "Mirror of TS BUILD_VERIFY_PACK: the in-process pack fails when pack/texture.pack names a texture with no file under textures/.")
	f.IntVar(&c.NodeMaxPlayers, "world.node-max-players", 2047, "")
	f.IntVar(&c.NodeMaxConnected, "world.node-max-connected", 1000, "")
	f.IntVar(&c.NodeMaxNPCs, "world.node-max-npcs", maxNpcListSize, "Engine-TS NODE_MAX_NPCS: the number of npc ids (0..n-1) the world hands out; at most 8191.")
	f.StringVar(&c.NodeDebugprocChar, "world.node-debugproc-char", "~", "")

	f.StringVar(&c.LoginServerAddress, "world.login-server-address", "127.0.0.1:2004", "Login server gRPC address.")
	f.BoolVar(&c.LoginServerEnabled, "world.login-server-enabled", true, "Whether to connect to the login server.")
	f.StringVar(&c.FriendsServerAddress, "world.friends-server-address", "127.0.0.1:2005", "Friends server gRPC address.")
	f.BoolVar(&c.FriendsServerEnabled, "world.friends-server-enabled", false, "Whether to connect to the friends server.")
}

func (c *Config) Validate() error {
	if c.NodeRateLimitAddressLogin < 0 {
		return fmt.Errorf("world.node-rate-limit-address-login must be >= 0, got %d", c.NodeRateLimitAddressLogin)
	}
	if c.NodeRateLimitDeviceLogin < 0 {
		return fmt.Errorf("world.node-rate-limit-device-login must be >= 0, got %d", c.NodeRateLimitDeviceLogin)
	}
	// CFG-2 (Arc 18): only enforce range/required checks when the world
	// module is enabled — Validate runs as part of the cross-module
	// config-merge whether target=world or not, and ondemand-only deployments
	// have no world settings to gate.
	if c.Enable {
		// An injected listener makes TCPListenPort meaningless — skip the
		// range check rather than force embedders to set a fake port.
		if c.Listener == nil && (c.TCPListenPort < 1 || c.TCPListenPort > 65535) {
			return fmt.Errorf("world.tcp-listen-port must be in [1, 65535], got %d", c.TCPListenPort)
		}
		if c.CachePath == "" {
			return fmt.Errorf("world.cache-path must be non-empty when world.enable=true")
		}
		// NODE_MAX_NPCS sizes the npc list (see Server.npcListSize). Engine-TS
		// takes any number; goscape refuses one the protocol cannot carry —
		// nid 8191 is the NPC_INFO terminator and the id field is 13 bits.
		// 0 is "not set" (a Config built without the flag defaults) and means
		// the default; in Engine-TS a list of 0 throws on the first npc.
		if c.NodeMaxNPCs < 0 || c.NodeMaxNPCs > maxNpcListSize {
			return fmt.Errorf("world.node-max-npcs must be in [1, %d], got %d", maxNpcListSize, c.NodeMaxNPCs)
		}
		if c.ContentWatch && c.ContentPath == "" {
			return fmt.Errorf("world.content-path must be non-empty when world.content-watch=true")
		}
		if c.RSAPrivateKeyPath != "" {
			if _, err := protocol.LoadRSAKeyPEM(c.RSAPrivateKeyPath); err != nil {
				return fmt.Errorf("world.rsa-private-key-path: %w", err)
			}
		}
	}
	return nil
}

// packVerify is the build verification the in-process pack (::rebuild,
// content watch) runs with: the three build_verify* options, in the order
// pack.VerifySettings takes them.
func (c Config) packVerify() pack.Verify {
	return pack.VerifySettings(c.BuildVerify, c.BuildVerifyFolder, c.BuildVerifyPack)
}
