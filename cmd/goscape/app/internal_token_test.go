package app

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/goscape/goscape-services/pkg/grpcauth"
	"github.com/goscape/goscape-services/pkg/loginpb"
)

const internalTestToken = "0123456789abcdef0123456789abcdef"

// TestInternalTokenReachesTheLoginServer runs the real app with the login
// target and internal_grpc.token set, and checks the one thing only the app
// root can get wrong: that the top-level value arrives at the module's gRPC
// server. A caller without the token is refused, one with it is served, and
// the health service — the app root registers it on this same server —
// still answers a probe that has no token.
func TestInternalTokenReachesTheLoginServer(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := lis.Addr().String()

	dir := t.TempDir()
	a, _ := newHealthApp(t, func(c *Config) {
		c.Target = Login
		c.Login.Enable = true
		c.Login.Listener = lis
		c.Login.SavePath = filepath.Join(dir, "players")
		c.Login.BCryptCost = 4
		c.Database.SQLite.DSN = filepath.Join(dir, "goscape.db")
		c.InternalGRPC.Token = internalTestToken
	})
	runDone := make(chan error, 1)
	go func() { runDone <- a.Run() }()
	t.Cleanup(func() {
		a.Stop()
		select {
		case <-runDone:
		case <-time.After(10 * time.Second):
			t.Error("Run did not return")
		}
	})

	dial := func(token string) *grpc.ClientConn {
		opts := append([]grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}, grpcauth.DialOptions(token)...)
		conn, err := grpc.NewClient(addr, opts...)
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	anonymous, world := dial(""), dial(internalTestToken)

	// Wait for the server through the health service, with no token.
	health := grpc_health_v1.NewHealthClient(anonymous)
	deadline := time.Now().Add(20 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		resp, err := health.Check(ctx, &grpc_health_v1.HealthCheckRequest{})
		cancel()
		if err == nil && resp.Status == grpc_health_v1.HealthCheckResponse_SERVING {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("health check without a token never reported SERVING: %v %v", resp, err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	startup := &loginpb.WorldStartupRequest{NodeId: 1, Profile: "main"}
	if _, err := loginpb.NewLoginServiceClient(anonymous).WorldStartup(t.Context(), startup); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("WorldStartup without the token: got %v, want Unauthenticated", err)
	}
	if _, err := loginpb.NewLoginServiceClient(world).WorldStartup(t.Context(), startup); err != nil {
		t.Fatalf("WorldStartup with the token: %v", err)
	}
}

// The token is checked with the rest of the config, so --config.verify
// catches a weak one before anything listens.
func TestConfigValidate_InternalToken(t *testing.T) {
	c := NewDefaultConfig()
	c.InternalGRPC.Token = "short"
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "internal_grpc") {
		t.Fatalf("Validate() = %v, want an internal_grpc error", err)
	}
	c.InternalGRPC.Token = internalTestToken
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate() with a good token = %v", err)
	}
}

// Every module that listens for, or dials, another goscape service gets the
// one top-level token. A module added to this list later and forgotten in
// its init function fails here.
func TestInternalTokenIsHandedToEveryModule(t *testing.T) {
	raw, err := os.ReadFile("modules.go")
	if err != nil {
		t.Fatalf("read modules.go: %v", err)
	}
	src := string(raw)
	for _, m := range []string{"Login", "Friends", "Account", "World"} {
		want := "cfg := g.cfg." + m + "\n\tcfg.InternalToken = g.cfg.InternalGRPC.Token"
		if !strings.Contains(src, want) {
			t.Errorf("init%s does not copy internal_grpc.token into the module config", m)
		}
	}
}
