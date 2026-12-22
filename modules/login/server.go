package login

import (
	"fmt"
	"log/slog"
	"net"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/grpcauth"
	"github.com/zsrv/goscape/pkg/loginpb"
)

type grpcServer struct {
	server *grpc.Server
	log    *slog.Logger
}

func newGRPCServer(cfg Config, db *gamedb.DB, acct accountpb.AccountServiceClient, log *slog.Logger) *grpcServer {
	// arch-29.2: permit the world's 30s keepalive probes (default
	// EnforcementPolicy MinTime is 5m and would GOAWAY the client).
	opts := []grpc.ServerOption{
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             15 * time.Second,
			PermitWithoutStream: true,
		}),
	}
	// Every RPC here trusts its caller to be a world: PlayerBan, PlayerMute
	// and PlayerForceLogout act on any account by name, PlayerLogout stores
	// whatever save it is handed. The shared secret is what makes a caller a
	// world (pkg/grpcauth); the health service stays open for probes.
	opts = append(opts, grpcauth.ServerOptions(cfg.InternalToken, log)...)
	s := grpc.NewServer(opts...)
	loginpb.RegisterLoginServiceServer(s, &handler{
		db:   db,
		cfg:  cfg,
		acct: acct,
		log:  log,
	})
	reflection.Register(s)
	return &grpcServer{server: s, log: log}
}

// listen binds the TCP port and returns the listener. Called during Starting
// phase so the service is not considered running until the port is bound.
func (s *grpcServer) listen(cfg Config) (net.Listener, error) {
	if cfg.Listener != nil {
		s.log.Info("login gRPC server listening", slog.String("addr", cfg.Listener.Addr().String()))
		return cfg.Listener, nil
	}
	addr := fmt.Sprintf("%s:%d", cfg.GRPCListenAddress, cfg.GRPCListenPort)
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("grpc listen %s: %w", addr, err)
	}
	s.log.Info("login gRPC server listening", slog.String("addr", addr))
	grpcauth.WarnIfOpen(s.log, "login", cfg.InternalToken, cfg.GRPCListenAddress)
	return lis, nil
}

// serve starts accepting connections on lis. It blocks until the server stops.
func (s *grpcServer) serve(lis net.Listener) error {
	return s.server.Serve(lis)
}

// shutdown triggers a graceful stop of the gRPC server.
func (s *grpcServer) shutdown() {
	s.server.GracefulStop()
}
