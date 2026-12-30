package world

import (
	"bytes"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/test/bufconn"
)

func TestListenAdoptsInjectedListener(t *testing.T) {
	lis := bufconn.Listen(64 * 1024)
	s := &Server{
		cfg: Config{Listener: lis},
		log: slog.New(slog.DiscardHandler),
	}

	if err := s.Listen(); err != nil {
		t.Fatalf("Listen: %v", err)
	}
	if s.tcpListener != lis {
		t.Fatalf("tcpListener = %v, want the injected listener", s.tcpListener)
	}
}

func TestValidateSkipsPortCheckWhenListenerInjected(t *testing.T) {
	cfg := Config{
		Enable:    true,
		Listener:  bufconn.Listen(64 * 1024),
		CachePath: "data/pack",
		// TCPListenPort deliberately 0.
		ShutdownSaveTimeout: time.Minute,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

// A world others can reach, on which every login is a developer, must say so
// in a way an operator cannot miss; a local or an in-memory one, or one in
// production mode, must not cry wolf.
func TestDeveloperLoginsAreWarnedAbout(t *testing.T) {
	tcp := func(ip string) net.Addr { return &net.TCPAddr{IP: net.ParseIP(ip), Port: 43594} }
	for name, tc := range map[string]struct {
		addr       net.Addr
		production bool
		want       string // the level logged, "" for nothing
	}{
		"all interfaces":             {addr: tcp("0.0.0.0"), want: "WARN"},
		"all interfaces, IPv6":       {addr: tcp("::"), want: "WARN"},
		"a public address":           {addr: tcp("203.0.113.9"), want: "WARN"},
		"loopback":                   {addr: tcp("127.0.0.1"), want: "INFO"},
		"loopback, IPv6":             {addr: tcp("::1"), want: "INFO"},
		"in memory":                  {addr: bufconn.Listen(1).Addr(), want: "INFO"},
		"production, all interfaces": {addr: tcp("0.0.0.0"), production: true},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			s := &Server{cfg: Config{NodeProduction: tc.production}, log: slog.New(slog.NewTextHandler(&out, nil))}
			s.logDeveloperLogins(tc.addr)
			switch got := out.String(); {
			case tc.want == "" && got != "":
				t.Errorf("logged %q, want nothing", got)
			case tc.want != "" && (!strings.Contains(got, "level="+tc.want) || !strings.Contains(got, "world.node_production")):
				t.Errorf("logged %q, want %s naming the setting", got, tc.want)
			}
		})
	}
}
