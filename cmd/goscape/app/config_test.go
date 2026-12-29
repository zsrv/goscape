package app

import (
	"flag"
	"net"
	"strconv"
	"strings"
	"testing"
)

// TestNewDefaultConfig pins that flag registration and defaults can be
// applied without panicking — this is the path used by the production binary
// to construct a baseline before YAML/env/CLI overrides are layered on.
// COV-1 (Arc 18).
func TestNewDefaultConfig(t *testing.T) {
	cfg := NewDefaultConfig()
	if cfg == nil {
		t.Fatal("NewDefaultConfig returned nil")
	}
	if cfg.Target != SingleBinary {
		t.Errorf("Target = %q, want %q", cfg.Target, SingleBinary)
	}
	if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q, want %q", cfg.LogFormat, "text")
	}
}

// TestConfigValidate_ZeroValue confirms a config with just its registered
// defaults applied (no CLI/env overrides) is accepted — it represents the
// fully-disabled state (all modules opt-in via .Enable), which is the
// baseline for our App.Run-with-disabled-modules tests. Unlike
// World/Login/Friends, gamedb.Config has no .Enable of its own (login and
// friends opt into the shared database instead), so its Validate always
// requires a valid backend — a raw `&Config{}` literal (Database.Backend
// == "") now fails; NewDefaultConfig applies
// RegisterFlagsAndApplyDefaults first, which gives Database.Backend its
// "sqlite" default (database module, task 3).
// COV-1 (Arc 18).
func TestConfigValidate_ZeroValue(t *testing.T) {
	c := NewDefaultConfig()
	if err := c.Validate(); err != nil {
		t.Errorf("Validate() = %v, want nil", err)
	}
}

// TestConfigValidate_WorldFanOut confirms Validate propagates world
// validation errors. World is the second child Validate calls. Uses an
// invalid port to trigger world.Config.Validate (which only checks port
// range when Enable=true, per CFG-2 in Arc 18).
// COV-1 (Arc 18).
func TestConfigValidate_WorldFanOut(t *testing.T) {
	c := NewDefaultConfig()
	c.World.Enable = true
	c.World.TCPListenPort = 70000 // out of [1,65535]
	err := c.Validate()
	if err == nil {
		t.Fatal("Validate() = nil, want world port-range error")
	}
	if !strings.Contains(err.Error(), "tcp-listen-port") {
		t.Errorf("Validate() = %v, want error mentioning tcp-listen-port", err)
	}
}

// TestConfigCheckConfig confirms the warnings hook returns an empty slice
// (the production implementation is currently a stub but is on the
// public surface).
// COV-1 (Arc 18).
func TestConfigCheckConfig(t *testing.T) {
	c := &Config{}
	if got := c.CheckConfig(); len(got) != 0 {
		t.Errorf("CheckConfig() = %v, want empty", got)
	}
}

// newDefaultTestConfig returns a fresh default Config (flags registered on a
// throwaway FlagSet, mirroring NewDefaultConfig) for tests that need to
// mutate fields afterward. arch-29.5.
func newDefaultTestConfig(t *testing.T) *Config {
	t.Helper()
	return NewDefaultConfig()
}

// TestValidateFansOutToAllModules confirms Validate reaches every module's
// Validate, not just World's — before arch-29.5, --config.verify green-lit
// login/friends/ondemand configs that then failed at boot. arch-29.5.
func TestValidateFansOutToAllModules(t *testing.T) {
	cfg := newDefaultTestConfig(t)
	cfg.Login.Enable = true
	cfg.Login.BCryptCost = 99 // out of range per modules/login/config.go Validate
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "login") {
		t.Fatalf("want login validation error, got %v", err)
	}
}

// TestCheckConfigWarnsOnOndemandWorldDrift pins the ondemand<->world
// node_port drift warning: when both modules are enabled but their mirrored
// node fields disagree, /rs2.cgi silently advertises a game port the world
// isn't listening on. arch-29.5.
func TestCheckConfigWarnsOnOndemandWorldDrift(t *testing.T) {
	cfg := newDefaultTestConfig(t)
	cfg.World.Enable = true
	cfg.OnDemand.Enable = true
	cfg.World.TCPListenPort = 43594
	cfg.OnDemand.Port = 40000 // drifted
	warnings := cfg.CheckConfig()
	if len(warnings) == 0 {
		t.Fatal("want a node_port drift warning")
	}
}

// TestCheckConfigSilentWhenAligned confirms the default ondemand/world node
// fields agree out of the box, so enabling both modules with no overrides
// produces no drift warnings. arch-29.5.
func TestCheckConfigSilentWhenAligned(t *testing.T) {
	cfg := newDefaultTestConfig(t)
	cfg.World.Enable = true
	cfg.OnDemand.Enable = true
	// defaults are aligned
	if w := cfg.CheckConfig(); len(w) != 0 {
		t.Fatalf("want no warnings, got %v", w)
	}
}

// TestConfig_HiscoreDefaults pins that the hiscore module is registered
// in the app config and defaults to off.
func TestConfig_HiscoreDefaults(t *testing.T) {
	cfg := newDefaultTestConfig(t)

	if cfg.Hiscore.Enable {
		t.Error("Hiscore.Enable: got true, want false by default")
	}
	if cfg.Hiscore.Profile != "main" {
		t.Errorf("Hiscore.Profile: got %q, want main", cfg.Hiscore.Profile)
	}
	if cfg.Hiscore.LeaderboardMaxRank != 500000 {
		t.Errorf("Hiscore.LeaderboardMaxRank: got %d, want 500000", cfg.Hiscore.LeaderboardMaxRank)
	}
}

// TestConfig_Feed pins that the event feed's settings are the app's too: off
// by default, and looked at before anything starts. Nothing is sent to anybody's
// server unless that is asked for by itself.
func TestConfig_Feed(t *testing.T) {
	cfg := newDefaultTestConfig(t)
	if cfg.Feed.Enable || cfg.Feed.Webhooks.Enable || len(cfg.Feed.Webhooks.AllowNetworks) != 0 || cfg.Feed.Server.HTTPListenPort != 8086 {
		t.Errorf("the defaults: %+v", cfg.Feed)
	}
	cfg.Feed.MaxStreams = -1
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "max_streams") {
		t.Errorf("Validate: %v", err)
	}
}

// TestConfig_PlayerData pins the same of the player data API.
func TestConfig_PlayerData(t *testing.T) {
	cfg := newDefaultTestConfig(t)
	if cfg.PlayerData.Enable || cfg.PlayerData.Server.HTTPListenPort != 8087 {
		t.Errorf("the defaults: %+v", cfg.PlayerData)
	}
	cfg.PlayerData.BackstopRate = -1
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "playerdata: backstop_rate") {
		t.Errorf("Validate: %v", err)
	}
}

// TestDefaultConfigLeavesExportDisabled pins that the two event-export
// modules are opt-in: a stock config must neither enable them nor fail
// validation because of them. Both open a Kafka client when enabled, so a
// default-on here would make every deployment dial a broker it never
// configured.
func TestDefaultConfigLeavesExportDisabled(t *testing.T) {
	cfg := NewDefaultConfig()
	if cfg.Telemetry.Enabled || cfg.PacketCapture.Enabled {
		t.Fatalf("telemetry/packetcapture must default to disabled: %+v %+v", cfg.Telemetry, cfg.PacketCapture)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config must validate: %v", err)
	}
}

// TestPacketCaptureRejectsForeignRevision confirms Validate fans out to the
// packetcapture module. Captured packets are decoded against the revision
// they were recorded at, so a capture tagged with a revision this binary
// does not speak produces silently undecodable rows — it must fail at
// startup instead.
func TestPacketCaptureRejectsForeignRevision(t *testing.T) {
	cfg := NewDefaultConfig()
	cfg.PacketCapture.Enabled = true
	cfg.PacketCapture.Kafka.Brokers = []string{"127.0.0.1:9092"}
	cfg.PacketCapture.Revision = 1
	if err := cfg.Validate(); err == nil {
		t.Fatal("want a revision-mismatch error")
	}
}

// TestDefaultListenPortsDoNotCollide pins that no two modules claim the
// same bind address and port by default. account and friends both once
// defaulted their gRPC listener to 127.0.0.1:2005, so enabling account
// alongside friends made whichever module started second fail to bind,
// taking the process down at startup. Nothing caught it: each module's
// own config test asserts only its own values, and --config.verify
// never binds a socket.
//
// Keyed on address+port, not port alone — two modules on different bind
// addresses may legitimately share a port number.
func TestDefaultListenPortsDoNotCollide(t *testing.T) {
	c := newDefaultTestConfig(t)

	listeners := []struct {
		name string
		addr string
		port int
	}{
		{"ondemand HTTP", c.OnDemand.Server.HTTPListenAddress, c.OnDemand.Server.HTTPListenPort},
		{"world TCP", c.World.TCPListenAddress, c.World.TCPListenPort},
		{"login gRPC", c.Login.GRPCListenAddress, c.Login.GRPCListenPort},
		{"friends gRPC", c.Friends.GRPCListenAddress, c.Friends.GRPCListenPort},
		{"account portal HTTP", c.Account.HTTPListenAddress, c.Account.HTTPListenPort},
		{"account gRPC", c.Account.GRPCListenAddress, c.Account.GRPCListenPort},
		{"hiscore HTTP", c.Hiscore.Server.HTTPListenAddress, c.Hiscore.Server.HTTPListenPort},
		{"feed HTTP", c.Feed.Server.HTTPListenAddress, c.Feed.Server.HTTPListenPort},
		{"player data HTTP", c.PlayerData.Server.HTTPListenAddress, c.PlayerData.Server.HTTPListenPort},
		{"website HTTP", c.Website.Server.HTTPListenAddress, c.Website.Server.HTTPListenPort},
		{"developer HTTP", c.Developer.Server.HTTPListenAddress, c.Developer.Server.HTTPListenPort},
	}

	seen := make(map[string]string, len(listeners))
	for _, l := range listeners {
		key := net.JoinHostPort(l.addr, strconv.Itoa(l.port))
		if prev, dup := seen[key]; dup {
			t.Errorf("%s and %s both default to %s — enabling both fails to bind at startup", prev, l.name, key)
			continue
		}
		seen[key] = l.name
	}
}

// TestConfig_WorldBuildVerifyDefaultsToEngineTS pins the three world options
// that carry Engine-TS's build.verify / build.verifyFolder / build.verifyPack
// at Engine-TS's defaults — all true (src/util/WorldConfig.ts:138-140
// @1d25566c) — and that each can be switched off on its own. The world hands
// them to its in-process pack (::rebuild, content_watch); goscape had no such
// options and never failed a pack on verification.
func TestConfig_WorldBuildVerifyDefaultsToEngineTS(t *testing.T) {
	c := NewDefaultConfig()
	if !c.World.BuildVerify || !c.World.BuildVerifyFolder || !c.World.BuildVerifyPack {
		t.Fatalf("defaults: build_verify=%v build_verify_folder=%v build_verify_pack=%v, want all true",
			c.World.BuildVerify, c.World.BuildVerifyFolder, c.World.BuildVerifyPack)
	}

	for _, tc := range []struct {
		flag string
		got  func(*Config) bool
	}{
		{"world.build-verify", func(c *Config) bool { return c.World.BuildVerify }},
		{"world.build-verify-folder", func(c *Config) bool { return c.World.BuildVerifyFolder }},
		{"world.build-verify-pack", func(c *Config) bool { return c.World.BuildVerifyPack }},
	} {
		c := &Config{}
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		c.RegisterFlagsAndApplyDefaults(fs)
		if err := fs.Parse([]string{"--" + tc.flag + "=false"}); err != nil {
			t.Fatalf("%s: %v", tc.flag, err)
		}
		if tc.got(c) {
			t.Errorf("--%s=false left the option on", tc.flag)
		}
		off := 0
		for _, on := range []bool{c.World.BuildVerify, c.World.BuildVerifyFolder, c.World.BuildVerifyPack} {
			if !on {
				off++
			}
		}
		if off != 1 {
			t.Errorf("--%s=false switched off %d options, want exactly 1", tc.flag, off)
		}
	}
}
