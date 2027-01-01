package login

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"

	"github.com/zsrv/goscape/pkg/accountpb"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/grpcauth"
)

// accountClientKeepaliveParams mirrors modules/world/grpc_keepalive.go's
// clientKeepaliveParams() for the login→account gRPC dial. modules/login
// cannot import modules/world (it would invert the module dependency
// graph — world depends on login, not the reverse), so the same
// keepalive.ClientParameters values are replicated here rather than
// shared. Without it a NAT/firewall dropping connection state without
// RST can leave the account-service dial silently wedged.
func accountClientKeepaliveParams() keepalive.ClientParameters {
	return keepalive.ClientParameters{
		Time:                30 * time.Second,
		Timeout:             10 * time.Second,
		PermitWithoutStream: true,
	}
}

// Login is the login server module. It owns its private pool to the
// central database and the gRPC server.
type Login struct {
	services.Service

	cfg   Config
	dbCfg gamedb.Config
	log   *slog.Logger

	db       *gamedb.DB
	srv      *grpcServer
	lis      net.Listener
	acctConn *grpc.ClientConn

	// extraGRPC are registrations the embedder wants on this module's gRPC
	// server (the app root registers grpc.health.v1 this way). The server
	// itself is built in starting(), so there is no registrar to hand out
	// before then — and once running() calls Serve, gRPC accepts no further
	// registrations. Collect the callbacks here instead and apply them at
	// the one moment both constraints allow. Written before the service
	// starts, read once inside starting().
	extraGRPC []func(grpc.ServiceRegistrar)
}

// RegisterGRPCService arranges for register to be called with this module's
// gRPC server once it exists, during the Starting phase and before Serve.
// Call it before the service is started.
func (l *Login) RegisterGRPCService(register func(grpc.ServiceRegistrar)) {
	l.extraGRPC = append(l.extraGRPC, register)
}

// New validates the config and constructs the Login module. dbCfg is
// the shared database: section — the module opens its OWN pool with it
// in starting() (independent-clients model; schema is migrated by the
// database module, which login depends on in the app graph).
func New(cfg Config, dbCfg gamedb.Config, logger *slog.Logger) (*Login, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	l := &Login{cfg: cfg, dbCfg: dbCfg, log: logger}
	l.Service = services.NewBasicService(l.starting, l.running, l.stopping)
	return l, nil
}

func (l *Login) starting(ctx context.Context) error {
	db, err := gamedb.Open(l.dbCfg, l.log)
	if err != nil {
		return fmt.Errorf("open central database: %w", err)
	}

	var acct accountpb.AccountServiceClient
	if l.cfg.AuthMode == AuthModeAccount {
		dialOpts := []grpc.DialOption{
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithKeepaliveParams(accountClientKeepaliveParams()),
		}
		// The account service asks for the shared secret on VerifyGameLogin
		// when one is configured (pkg/grpcauth).
		dialOpts = append(dialOpts, grpcauth.DialOptions(l.cfg.InternalToken)...)
		conn, err := grpc.NewClient(l.cfg.AccountGRPCAddress, dialOpts...)
		if err != nil {
			db.Close()
			return fmt.Errorf("dial account service: %w", err)
		}
		l.acctConn = conn
		acct = accountpb.NewAccountServiceClient(conn)
	}

	srv := newGRPCServer(l.cfg, db, acct, l.log)
	for _, register := range l.extraGRPC {
		register(srv.server)
	}
	lis, err := srv.listen(l.cfg)
	if err != nil {
		db.Close()
		return err
	}

	l.db = db
	l.srv = srv
	l.lis = lis
	return nil
}

func (l *Login) running(ctx context.Context) error {
	serverDone := make(chan error, 1)
	lis := l.lis
	l.lis = nil // gRPC now owns the listener
	go func() { serverDone <- l.srv.serve(lis) }()

	// Over before the pool is closed, whichever way this returns.
	sweepCtx, stopSweep := context.WithCancel(ctx)
	var sweep sync.WaitGroup
	sweep.Go(func() { newHousekeeping(l.db, l.cfg, l.log).run(sweepCtx, housekeepingEvery) })
	defer func() {
		stopSweep()
		sweep.Wait()
	}()

	select {
	case <-ctx.Done():
		l.srv.shutdown()
		if err := <-serverDone; err != nil {
			l.log.Warn("server stopped with an error", slog.Any("err", err))
		}
		return nil
	case err := <-serverDone:
		if err != nil {
			return fmt.Errorf("grpc server: %w", err)
		}
		return nil
	}
}

func (l *Login) stopping(_ error) error {
	// Covers the edge case where StopAsync is called between starting() returning
	// and running() being invoked — gRPC never took ownership of the listener.
	if l.lis != nil {
		l.lis.Close()
	}
	if l.acctConn != nil {
		l.acctConn.Close()
	}
	if l.db != nil {
		l.db.Close()
	}
	return nil
}
