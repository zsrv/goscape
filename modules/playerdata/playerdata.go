// Package playerdata is the API for what is a player's own (goscape
// extension): an app sees it for as long as that player lets it, and only for
// the character they picked. What there is so far is the history of their
// experience.
//
// Whose data a request is about comes from its token and from nowhere else: no
// address and no parameter here names a player, so there is none to try
// others with. Who agreed to what is pkg/apiaccess's, and is asked again every
// ten seconds; the history is pkg/experience's. The contract is openapi.yaml.
package playerdata

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/zsrv/goscape/pkg/apiaccess"
	"github.com/zsrv/goscape/pkg/dskit/server"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/experience"
	"github.com/zsrv/goscape/pkg/gamedb"
)

// saysServingEvery is how often the module notes that the history is served.
// The login services write it only while it is.
const saysServingEvery = time.Hour

// PlayerData is the module. Like the other ones it owns a private pool to the
// central database. The HTTP listener is a dskit server owned by the caller.
type PlayerData struct {
	services.Service

	cfg   Config
	dbCfg gamedb.Config
	log   *slog.Logger
	serv  *server.Server

	db   *gamedb.DB
	gate *apiaccess.Gate
}

// New validates the config and prepares the module. It does not open the
// database or serve traffic — that happens in the service lifecycle.
func New(cfg Config, dbCfg gamedb.Config, logger *slog.Logger, serv *server.Server) (*PlayerData, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Revision == 0 {
		return nil, errors.New("playerdata: no revision of the game is set")
	}
	p := &PlayerData{cfg: cfg, dbCfg: dbCfg, log: logger, serv: serv}
	p.Service = services.NewBasicService(p.starting, p.running, p.stopping)
	return p, nil
}

func (p *PlayerData) starting(ctx context.Context) error {
	db, err := gamedb.Open(p.dbCfg, p.log)
	if err != nil {
		return fmt.Errorf("playerdata: open central database: %w", err)
	}
	if err := p.prepare(ctx, db); err != nil {
		// BasicService does not run stopping when starting fails.
		db.Close()
		return fmt.Errorf("playerdata: %w", err)
	}
	db.CheckProfile(ctx, p.log, "playerdata.profile", p.cfg.Profile)
	p.db = db
	return nil
}

func (p *PlayerData) prepare(ctx context.Context, db *gamedb.DB) error {
	// An administrator has looked at every app that gets this far, and set its
	// limit: there is none that they share.
	p.gate = apiaccess.NewGate(db, apiaccess.PlayerDataV1, 0, p.log)
	if err := p.sayServing(ctx, db); err != nil {
		return err
	}
	apis, err := newAPIs(p.cfg, db, p.gate, time.Now, p.log)
	if err != nil {
		return err
	}
	for _, a := range apis {
		a.register(p.serv.HTTP)
	}
	return nil
}

func (p *PlayerData) running(ctx context.Context) error {
	var wg sync.WaitGroup
	wg.Go(func() { p.gate.Run(ctx) })
	wg.Go(func() { p.saysServing(ctx) })
	wg.Wait()
	return nil
}

// sayServing notes that the history is served. Once this version of the API is
// retired nobody can be shown it again, so nothing more is to be kept of when
// people play.
func (p *PlayerData) sayServing(ctx context.Context, db *gamedb.DB) error {
	if p.gate.Ending(ctx).IsRetired() {
		return nil
	}
	return experience.Serving(ctx, db, time.Now())
}

func (p *PlayerData) saysServing(ctx context.Context) {
	tick := time.Tick(saysServingEvery)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			if err := p.sayServing(ctx, p.db); err != nil && ctx.Err() == nil {
				p.log.Warn("not noted that the experience history is served; trying again in an hour", slog.Any("err", err))
			}
		}
	}
}

func (p *PlayerData) stopping(_ error) error {
	if p.db != nil {
		if err := p.db.Close(); err != nil {
			p.log.Warn("closing database pool", slog.Any("err", err))
		}
		p.db = nil
	}
	return nil
}

// NewPlayerDataService composes the module with the dskit server that carries
// its routes, as modules/hiscore's NewHiscoreService does: the module starts
// first, and the server stops before the module lets go of the database.
func NewPlayerDataService(p *PlayerData, serv *server.Server) services.Service {
	serverDone := make(chan error, 1)

	startingFn := func(ctx context.Context) error {
		return services.StartAndAwaitRunning(ctx, p)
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
			return fmt.Errorf("player data server stopped unexpectedly")
		}
	}

	stoppingFn := func(_ error) error {
		serv.Shutdown()
		if err := <-serverDone; err != nil {
			serv.Log.Warn("player data server stopped with an error", slog.Any("err", err))
		}
		serv.Log.Info("player data server stopped")

		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return services.StopAndAwaitTerminated(stopCtx, p)
	}

	return services.NewBasicService(startingFn, runFn, stoppingFn)
}
