package ondemand

import (
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/zsrv/goscape/pkg/dskit/middleware"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/world/connhandler"
)

// TODO: tracer

// OnDemand serves assets to game clients.
type OnDemand struct {
	//services.Service

	cfg Config
	log *slog.Logger

	// Subservices manager
	subservices        *services.Manager
	subservicesWatcher *services.FailureWatcher

	Server *server.Server // TODO: mine

	// sourceIPs extracts the client IP from request headers. Mirrors the
	// dskit server's own extractor (see pkg/dskit/server.BuildHTTPMiddleware)
	// so handler-level log lines like the unmatched-path debug log surface
	// the same source IP that the request-logging middleware records.
	sourceIPs *middleware.SourceIPExtractor
	// trustedProxies is cfg.WebSocket.TrustedProxies; see remoteAddr.
	trustedProxies []netip.Prefix

	// worldConn is the destination for accepted WebSocket-framed connections
	// (see WebSocketHandler). May be nil when running ondemand-only (no world
	// module wired) — in which case the WebSocket route is not registered.
	worldConn connhandler.ConnHandler
}

// New constructs the OnDemand module. Called from cmd/goscape/app
// modules.go initOnDemand, which wraps its HTTP server in a service.
func New(cfg Config, logger *slog.Logger, serv *server.Server, worldConn connhandler.ConnHandler) (*OnDemand, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	trusted, err := parseTrustedProxies(cfg.WebSocket.TrustedProxies)
	if err != nil {
		return nil, err
	}
	sourceIPs, err := middleware.NewSourceIPs(cfg.Server.LogSourceIPsHeader, cfg.Server.LogSourceIPsRegex, cfg.Server.LogSourceIPsFull)
	if err != nil {
		return nil, fmt.Errorf("failed to configure source IP extractor: %w", err)
	}

	a := &OnDemand{
		cfg: cfg,
		log: logger,

		Server: serv,

		sourceIPs:      sourceIPs,
		trustedProxies: trusted,
		worldConn:      worldConn,
	}

	return a, nil
}
