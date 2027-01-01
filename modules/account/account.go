// Package account is the account-management module: portal accounts as
// containers for game characters, third-party identity linking, the
// character-creation gate, an SSR player portal, and the AccountService
// gRPC surface consumed by the login module and goscape-cli.
// Spec: docs/superpowers/specs/2026-07-19-account-management-design.md
package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"google.golang.org/grpc"

	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/gamedb"
)

// Account is the module. Like login, it owns a private pool to the
// central database; unlike login it runs two listeners (portal HTTP +
// AccountService gRPC).
type Account struct {
	services.Service

	cfg   Config
	dbCfg gamedb.Config
	log   *slog.Logger

	db      *gamedb.DB
	store   *Store
	portal  *portal
	games   *gameSessions
	grpcSrv *grpc.Server
	grpcLis net.Listener
	httpSrv *http.Server
	httpLis net.Listener

	// extraGRPC are registrations the embedder wants on this module's gRPC
	// server (the app root registers grpc.health.v1 this way). See
	// modules/login.Login.extraGRPC for why they are collected rather than
	// applied through an accessor.
	extraGRPC []func(grpc.ServiceRegistrar)
}

// RegisterGRPCService arranges for register to be called with this module's
// gRPC server once it exists, during the Starting phase and before Serve.
// Call it before the service is started.
func (a *Account) RegisterGRPCService(register func(grpc.ServiceRegistrar)) {
	a.extraGRPC = append(a.extraGRPC, register)
}

func New(cfg Config, dbCfg gamedb.Config, logger *slog.Logger) (*Account, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	a := &Account{cfg: cfg, dbCfg: dbCfg, log: logger}
	a.Service = services.NewBasicService(a.starting, a.running, a.stopping)
	return a, nil
}

func (a *Account) starting(ctx context.Context) error {
	db, err := gamedb.Open(a.dbCfg, a.log)
	if err != nil {
		return fmt.Errorf("open central database: %w", err)
	}
	store := NewStore(db)

	mailer := newLogMailer(a.log)
	if a.cfg.SMTP.Host != "" {
		if mailer, err = newSMTPMailer(a.cfg.SMTP); err != nil {
			db.Close()
			return err
		}
	} else {
		a.log.Warn("account.smtp.host is not set: no mail goes out, and what would be in it is written to this log, " +
			"the links that verify an address, set a new password or approve a login included. That is for trying things out")
	}
	p, err := newPortal(a.cfg, store, mailer, a.log)
	if err != nil {
		db.Close()
		return fmt.Errorf("portal: %w", err)
	}

	games, err := newGameSessions(a.cfg, store, a.log)
	if err != nil {
		db.Close()
		return err
	}
	p.games = games

	grpcSrv := newGRPCServer(a.cfg, store, a.log, withHashing(p.hashing), withLockNotice(p.notifyLoginLock), withNewPlaceNotice(p.notifyNewPlace), withApprovalNotice(p.notifyLoginApproval), withGameSessions(games), withStaff(p))
	for _, register := range a.extraGRPC {
		register(grpcSrv)
	}
	grpcAddr := fmt.Sprintf("%s:%d", a.cfg.GRPCListenAddress, a.cfg.GRPCListenPort)
	grpcLis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		games.close()
		db.Close()
		return fmt.Errorf("grpc listen %s: %w", grpcAddr, err)
	}

	httpAddr := fmt.Sprintf("%s:%d", a.cfg.HTTPListenAddress, a.cfg.HTTPListenPort)
	httpLis, err := net.Listen("tcp", httpAddr)
	if err != nil {
		grpcLis.Close()
		games.close()
		db.Close()
		return fmt.Errorf("http listen %s: %w", httpAddr, err)
	}

	a.db = db
	a.store = store
	a.portal = p
	a.games = games
	a.grpcSrv = grpcSrv
	a.grpcLis = grpcLis
	a.httpSrv = &http.Server{
		Handler:           p.routes(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	a.httpLis = httpLis
	a.log.Info("account module listening",
		slog.String("http", httpAddr), slog.String("grpc", grpcAddr))
	return nil
}

func (a *Account) running(ctx context.Context) error {
	grpcDone := make(chan error, 1)
	httpDone := make(chan error, 1)
	grpcLis, httpLis := a.grpcLis, a.httpLis
	a.grpcLis, a.httpLis = nil, nil // servers own the listeners now

	// Over before the pool is closed, whichever way this returns.
	hkCtx, stopHousekeeping := context.WithCancel(ctx)
	var hk sync.WaitGroup
	hk.Go(func() {
		housekeeping(hkCtx, a.store, a.cfg, a.log, housekeepingEvery, a.portal.runDeletions, a.portal.tellOfEndings)
	})
	defer func() {
		stopHousekeeping()
		hk.Wait()
	}()

	go func() { grpcDone <- a.grpcSrv.Serve(grpcLis) }()
	go func() {
		if err := a.httpSrv.Serve(httpLis); !errors.Is(err, http.ErrServerClosed) {
			httpDone <- err
			return
		}
		httpDone <- nil
	}()

	stopped := func(server string, err error) {
		if err != nil {
			a.log.Warn("server stopped with an error", slog.String("server", server), slog.Any("err", err))
		}
	}
	shutdown := func() {
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.httpSrv.Shutdown(shCtx)
		a.grpcSrv.GracefulStop()
	}

	select {
	case <-ctx.Done():
		shutdown()
		stopped("grpc", <-grpcDone)
		stopped("http", <-httpDone)
		return nil
	case err := <-grpcDone:
		shutdown()
		stopped("http", <-httpDone)
		if err != nil {
			return fmt.Errorf("account grpc server: %w", err)
		}
		return nil
	case err := <-httpDone:
		shutdown()
		stopped("grpc", <-grpcDone)
		if err != nil {
			return fmt.Errorf("account http server: %w", err)
		}
		return nil
	}
}

func (a *Account) stopping(_ error) error {
	// Edge case: StopAsync between starting() and running() — the
	// servers never took listener ownership.
	if a.grpcLis != nil {
		a.grpcLis.Close()
	}
	if a.httpLis != nil {
		a.httpLis.Close()
	}
	// Drain fire-and-forget mail goroutines before closing the DB pool —
	// a reset request landing just before shutdown must not race
	// db.Close. Bounded: mail is best-effort, the pool is not.
	if a.portal != nil {
		done := make(chan struct{})
		go func() {
			a.portal.mailWG.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			a.log.Warn("timed out draining outbound-mail goroutines")
		}
	}
	// Game logouts under way use the pool too: let them finish (each is
	// bounded by its own timeout; a second pass that is only waiting gives
	// up at once).
	a.games.close()
	if a.db != nil {
		a.db.Close()
	}
	return nil
}
