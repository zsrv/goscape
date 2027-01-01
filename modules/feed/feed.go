// Package feed is the public event feed: what happens in the game, for other
// software to follow as it happens (goscape extension).
//
// It reads and never decides: what is in the feed and who may be is
// pkg/feed's, which the login services write with, and which app may read it
// is pkg/apiaccess's. Its contract is openapi.yaml. There is a list, for
// software that asks now and then, and a stream (stream.go), for software
// that wants to know at once; both say where to go on from. For software that
// would rather be told, there are webhooks (webhooks.go).
package feed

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
	events "github.com/zsrv/goscape/pkg/feed"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/webhook"
)

// saysServingEvery is how often the module notes that there is a feed. The
// login services write events only while there is one.
const saysServingEvery = time.Hour

// Feed is the module. Like the other ones it owns a private pool to the
// central database. The HTTP listener is a dskit server owned by the caller.
type Feed struct {
	services.Service

	cfg   Config
	dbCfg gamedb.Config
	log   *slog.Logger
	serv  *server.Server

	db     *gamedb.DB
	apis   []*api
	gate   *apiaccess.Gate
	sender *sender // nil without webhooks
}

// New validates the config and prepares the module. It does not open the
// database or serve traffic — that happens in the service lifecycle.
func New(cfg Config, dbCfg gamedb.Config, logger *slog.Logger, serv *server.Server) (*Feed, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.Revision == 0 {
		return nil, errors.New("feed: no revision of the game is set")
	}
	f := &Feed{cfg: cfg, dbCfg: dbCfg, log: logger, serv: serv}
	f.Service = services.NewBasicService(f.starting, f.running, f.stopping)
	return f, nil
}

func (f *Feed) starting(ctx context.Context) error {
	db, err := gamedb.Open(f.dbCfg, f.log)
	if err != nil {
		return fmt.Errorf("feed: open central database: %w", err)
	}
	if err := f.prepare(ctx, db); err != nil {
		// BasicService does not run stopping when starting fails.
		db.Close()
		return fmt.Errorf("feed: %w", err)
	}
	f.db = db
	return nil
}

func (f *Feed) prepare(ctx context.Context, db *gamedb.DB) error {
	now := func() time.Time { return time.Now().UTC() }
	f.gate = apiaccess.NewGate(db, apiaccess.FeedV1, f.cfg.SharedAppRate, f.log)
	if err := f.sayServing(ctx, db); err != nil {
		return err
	}
	apis, err := newAPIs(f.cfg, database{db, now}, newMadeUp(now, f.cfg.Revision), f.gate, f.log)
	if err != nil {
		return err
	}
	for _, a := range apis {
		if err := a.hub.start(ctx); err != nil {
			return err
		}
	}
	if f.cfg.Webhooks.Enable {
		allow, err := f.cfg.Webhooks.allowed()
		if err != nil {
			return err
		}
		if f.sender, err = newSender(f.cfg, db, apis, webhook.NewClient(allow, nil), f.log); err != nil {
			return fmt.Errorf("metrics: %w", err)
		}
	}
	for _, a := range apis {
		a.register(f.serv.HTTP)
		// A stream does not end by itself, and the server waits for every
		// answer before it stops.
		f.serv.HTTPServer.RegisterOnShutdown(a.hub.close)
	}
	f.apis = apis
	return nil
}

func (f *Feed) running(ctx context.Context) error {
	var wg sync.WaitGroup
	for _, a := range f.apis {
		wg.Go(func() { a.hub.run(ctx) })
	}
	wg.Go(func() { f.gate.Run(ctx) })
	wg.Go(func() { f.saysServing(ctx) })
	if f.sender != nil {
		wg.Go(func() { f.sender.run(ctx) })
	}
	wg.Wait()
	return nil
}

// sayServing notes that there is a feed. Of a retired one nothing is written
// any more: nobody can read it again.
func (f *Feed) sayServing(ctx context.Context, db *gamedb.DB) error {
	if f.gate.Ending(ctx).IsRetired() {
		return nil
	}
	return events.Serving(ctx, db, time.Now())
}

func (f *Feed) saysServing(ctx context.Context) {
	tick := time.Tick(saysServingEvery)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			if err := f.sayServing(ctx, f.db); err != nil && ctx.Err() == nil {
				f.log.Warn("not noted that the event feed is served; trying again in an hour", slog.Any("err", err))
			}
		}
	}
}

func (f *Feed) stopping(_ error) error {
	if f.db != nil {
		if err := f.db.Close(); err != nil {
			f.log.Warn("closing database pool", slog.Any("err", err))
		}
		f.db = nil
	}
	return nil
}

// NewFeedService composes the module with the dskit server that carries its
// routes, as modules/hiscore's NewHiscoreService does: the module starts
// first, and the server stops before the module lets go of the database.
func NewFeedService(f *Feed, serv *server.Server) services.Service {
	serverDone := make(chan error, 1)

	startingFn := func(ctx context.Context) error {
		return services.StartAndAwaitRunning(ctx, f)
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
			return fmt.Errorf("event feed server stopped unexpectedly")
		}
	}

	stoppingFn := func(_ error) error {
		serv.Shutdown()
		if err := <-serverDone; err != nil {
			serv.Log.Warn("event feed server stopped with an error", slog.Any("err", err))
		}
		serv.Log.Info("event feed server stopped")

		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return services.StopAndAwaitTerminated(stopCtx, f)
	}

	return services.NewBasicService(startingFn, runFn, stoppingFn)
}
