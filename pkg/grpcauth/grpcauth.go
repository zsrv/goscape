// Package grpcauth is the shared secret goscape's own services present to
// each other over gRPC: the world to the login and friends servers, and the
// login server to the account service.
//
// Those listeners carry RPCs that ban, mute and kick players, load and store
// saves, and check passwords. Without a secret, anything that can open a TCP
// connection to one of them may call all of that. With one, every RPC must
// carry `authorization: Bearer <token>` metadata; the gRPC health service is
// the single exception, because an orchestrator's probe has no way to present
// a token and the service reveals nothing but SERVING / NOT_SERVING.
//
// The token travels in clear text unless the connection itself is encrypted
// (these services dial each other without TLS). It closes the listeners to a
// caller that can merely reach the port; it does not stop one that can read
// the traffic between the services. A network policy or a service mesh covers
// that, and is still worth having.
package grpcauth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

// MinTokenLength is the shortest token Validate accepts. The token is a
// machine secret, never typed by a person, so there is no reason for a short
// one: `openssl rand -hex 32` gives 64 characters.
const MinTokenLength = 32

// Config is the `internal_grpc:` section.
type Config struct {
	// Token is the shared secret. Empty (the default) turns the check off:
	// the services neither ask for a token nor send one, exactly as before
	// the section existed. YAML-only: a secret on the command line shows in
	// the process list.
	Token string `yaml:"token"`
}

// Validate rejects a token that is too short or that could not survive the
// trip through a metadata header.
func (c *Config) Validate() error {
	if c.Token == "" {
		return nil
	}
	if len(c.Token) < MinTokenLength {
		return fmt.Errorf("internal_grpc: token must be at least %d characters, got %d (generate one with: openssl rand -hex 32)", MinTokenLength, len(c.Token))
	}
	for _, r := range c.Token {
		if r <= ' ' || r > '~' {
			return errors.New("internal_grpc: token must be printable ASCII without spaces")
		}
	}
	return nil
}

// healthMethodPrefix is the gRPC Health Checking Protocol's method prefix.
var healthMethodPrefix = "/" + grpc_health_v1.Health_ServiceDesc.ServiceName + "/"

// IsHealthMethod reports whether fullMethod belongs to the gRPC health
// service, which is never asked for a token.
func IsHealthMethod(fullMethod string) bool {
	return strings.HasPrefix(fullMethod, healthMethodPrefix)
}

// errRejected is what a caller without the right token is told. It names the
// config key because the usual cause is two services configured differently,
// and the operator reads this text in the calling service's log.
var errRejected = status.Error(codes.Unauthenticated, "missing or wrong internal_grpc.token")

// Check compares the bearer token in ctx's incoming metadata with token. An
// empty token passes every caller.
func Check(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	md, _ := metadata.FromIncomingContext(ctx)
	vals := md.Get("authorization")
	if len(vals) != 1 || subtle.ConstantTimeCompare([]byte(vals[0]), []byte("Bearer "+token)) != 1 {
		return errRejected
	}
	return nil
}

// rejectLogInterval spaces out the "rejected a caller" log lines. A world
// configured with the wrong token retries on its own schedule, and a port
// scanner does not need a line per probe.
const rejectLogInterval = 10 * time.Second

// guard is the server half: the token plus a throttled log of rejections.
type guard struct {
	token   string
	log     *slog.Logger
	lastLog atomic.Int64 // UnixNano of the last rejection logged
	dropped atomic.Int64 // rejections since that line
}

func (g *guard) check(ctx context.Context, fullMethod string) error {
	if IsHealthMethod(fullMethod) {
		return nil
	}
	err := Check(ctx, g.token)
	if err != nil {
		g.logReject(ctx, fullMethod)
	}
	return err
}

func (g *guard) logReject(ctx context.Context, fullMethod string) {
	if g.log == nil {
		return
	}
	now := time.Now().UnixNano()
	last := g.lastLog.Load()
	if now-last < int64(rejectLogInterval) || !g.lastLog.CompareAndSwap(last, now) {
		g.dropped.Add(1)
		return
	}
	from := "unknown"
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		from = p.Addr.String()
	}
	g.log.Warn("rejected a gRPC caller without the internal token",
		slog.String("method", fullMethod),
		slog.String("peer", from),
		slog.Int64("rejected_since_last_report", g.dropped.Swap(0)))
}

// ServerOptions returns the interceptors that make a gRPC server ask every
// caller for token, on unary and streaming RPCs alike. An empty token returns
// no options. log may be nil.
func ServerOptions(token string, log *slog.Logger) []grpc.ServerOption {
	if token == "" {
		return nil
	}
	g := &guard{token: token, log: log}
	return []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			if err := g.check(ctx, info.FullMethod); err != nil {
				return nil, err
			}
			return handler(ctx, req)
		}),
		grpc.ChainStreamInterceptor(func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			if err := g.check(ss.Context(), info.FullMethod); err != nil {
				return err
			}
			return handler(srv, ss)
		}),
	}
}

// bearer attaches the token to every outgoing RPC of a connection.
type bearer struct{ header map[string]string }

func (b bearer) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return b.header, nil
}

// RequireTransportSecurity is false because goscape's services dial each
// other without TLS; see the package comment for what that leaves open.
func (bearer) RequireTransportSecurity() bool { return false }

var _ credentials.PerRPCCredentials = bearer{}

// DialOptions returns the option that makes a client connection present token
// on every RPC. An empty token returns no options.
func DialOptions(token string) []grpc.DialOption {
	if token == "" {
		return nil
	}
	return []grpc.DialOption{
		grpc.WithPerRPCCredentials(bearer{header: map[string]string{"authorization": "Bearer " + token}}),
	}
}

// WarnIfOpen logs a warning when a service is about to accept unauthenticated
// callers from other hosts: no token, and a listen address that is not a
// loopback one. service is the name used in the message ("login").
func WarnIfOpen(log *slog.Logger, service, token, listenAddress string) {
	if token != "" || log == nil || isLoopback(listenAddress) {
		return
	}
	log.Warn(service+" gRPC accepts unauthenticated callers from other hosts: set internal_grpc.token on every goscape service, or restrict the port with a network policy",
		slog.String("listen_address", listenAddress))
}

// isLoopback reports whether host can only be reached from this machine.
// Anything that is not plainly a loopback name or address counts as
// reachable, including the empty string (all interfaces).
func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
