// Package website is the game's website: news, hiscores, how many players
// are online, and who is logged in.
//
// It has no accounts and writes nothing. The login is the account portal's
// (modules/account), which the website asks whose session a visitor has; the
// hiscores are read through modules/hiscore's store, so that a rank here and
// a rank in the hiscores API are the same rank; the news are files.
//
// This subsystem is a goscape extension with no Engine-TS counterpart.
package website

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

// Website is the module. Like the other users of the central database it
// has a pool of its own. The HTTP listener is a dskit server owned by the
// caller, as modules/hiscore's is.
type Website struct {
	services.Service

	cfg   Config
	dbCfg gamedb.Config
	log   *slog.Logger
	serv  *server.Server

	db *gamedb.DB
}

// New validates the config and prepares the module. The database is opened
// and the pages are registered when the service starts.
func New(cfg Config, dbCfg gamedb.Config, logger *slog.Logger, serv *server.Server) (*Website, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Revision == 0 {
		return nil, errors.New("website: no revision of the game is set")
	}
	w := &Website{cfg: cfg, dbCfg: dbCfg, log: logger, serv: serv}
	w.Service = services.NewBasicService(w.starting, w.running, w.stopping)
	return w, nil
}

func (w *Website) starting(ctx context.Context) error {
	db, err := gamedb.Open(w.dbCfg, w.log)
	if err != nil {
		return fmt.Errorf("website: open central database: %w", err)
	}
	s, err := newSite(w.cfg, db, w.log)
	if err != nil {
		// stopping does not run after a failed start.
		db.Close()
		return fmt.Errorf("website: %w", err)
	}
	s.register(w.serv.HTTP)
	w.db = db
	db.CheckProfile(ctx, w.log, "website.profile", w.cfg.Profile)
	w.log.Info("website registered", slog.String("public_url", w.cfg.PublicURL), slog.String("portal", w.cfg.Portal.URL))
	return nil
}

func (w *Website) running(ctx context.Context) error {
	<-ctx.Done()
	return nil
}

func (w *Website) stopping(_ error) error {
	if w.db != nil {
		if err := w.db.Close(); err != nil {
			w.log.Warn("closing database pool", slog.Any("err", err))
		}
		w.db = nil
	}
	return nil
}

// NewWebsiteService composes the module with the server that carries its
// pages, as hiscore.NewHiscoreService does: the module starts first and
// stops last, so no page is asked of it without its database.
func NewWebsiteService(w *Website, serv *server.Server) services.Service {
	serverDone := make(chan error, 1)

	startingFn := func(ctx context.Context) error {
		return services.StartAndAwaitRunning(ctx, w)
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
			return errors.New("website server stopped unexpectedly")
		}
	}
	stoppingFn := func(_ error) error {
		serv.Shutdown()
		if err := <-serverDone; err != nil {
			serv.Log.Warn("website server stopped with an error", slog.Any("err", err))
		}
		serv.Log.Info("website server stopped")

		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return services.StopAndAwaitTerminated(stopCtx, w)
	}
	return services.NewBasicService(startingFn, runFn, stoppingFn)
}
