// Package developer is the developer portal: the site on which people
// register the software they write for goscape's APIs.
//
// People log in with their goscape account. The login is the account portal's
// (modules/account), which this site asks whose session a visitor has
// (pkg/portallogin); passwords, consent and tokens are that portal's business
// and never this one's. What is here is who looks after which software:
// teams, their apps, and the credentials each app has.
//
// This subsystem is a goscape extension with no Engine-TS counterpart.
package developer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/gamedb"
)

// Developer is the module. Like the other users of the central database it
// has a pool of its own. The HTTP listener is a dskit server owned by the
// caller, as modules/hiscore's is.
type Developer struct {
	services.Service

	cfg   Config
	dbCfg gamedb.Config
	log   *slog.Logger
	serv  *server.Server

	db    *gamedb.DB
	store *store
}

// New validates the config and prepares the module. The database is opened
// and the pages are registered when the service starts.
func New(cfg Config, dbCfg gamedb.Config, logger *slog.Logger, serv *server.Server) (*Developer, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	d := &Developer{cfg: cfg, dbCfg: dbCfg, log: logger, serv: serv}
	d.Service = services.NewBasicService(d.starting, d.running, d.stopping)
	return d, nil
}

func (d *Developer) starting(context.Context) error {
	db, err := gamedb.Open(d.dbCfg, d.log)
	if err != nil {
		return fmt.Errorf("developer: open central database: %w", err)
	}
	store := &store{db: db, limits: d.cfg.Limits, now: time.Now}
	s, err := newSite(d.cfg, store, d.log)
	if err != nil {
		// stopping does not run after a failed start.
		db.Close()
		return fmt.Errorf("developer: %w", err)
	}
	s.register(d.serv.HTTP)
	d.db, d.store = db, store
	d.log.Info("developer portal registered", slog.String("public_url", d.cfg.PublicURL), slog.String("portal", d.cfg.Portal.URL))
	return nil
}

func (d *Developer) running(ctx context.Context) error {
	d.store.tidyUp(ctx, d.log, tidyEvery)
	return nil
}

func (d *Developer) stopping(_ error) error {
	if d.db != nil {
		if err := d.db.Close(); err != nil {
			d.log.Warn("closing database pool", slog.Any("err", err))
		}
		d.db = nil
	}
	return nil
}

// NewDeveloperService composes the module with the server that carries its
// pages, as hiscore.NewHiscoreService does: the module starts first and
// stops last, so no page is asked of it without its database.
func NewDeveloperService(d *Developer, serv *server.Server) services.Service {
	serverDone := make(chan error, 1)

	startingFn := func(ctx context.Context) error {
		return services.StartAndAwaitRunning(ctx, d)
	}
	runFn := func(ctx context.Context) error {
		go func() {
			defer close(serverDone)
			serverDone <- serv.Run()
		}()
		select {
		case <-ctx.Done():
			return nil
		case err := <-serverDone:
			if err != nil {
				return err
			}
			return errors.New("developer portal server stopped unexpectedly")
		}
	}
	stoppingFn := func(_ error) error {
		serv.Shutdown()
		if err := <-serverDone; err != nil {
			serv.Log.Warn("developer portal server stopped with an error", slog.Any("err", err))
		}
		serv.Log.Info("developer portal server stopped")

		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return services.StopAndAwaitTerminated(stopCtx, d)
	}
	return services.NewBasicService(startingFn, runFn, stoppingFn)
}
