package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel"

	"github.com/goscape/goscape-services/modules/account"
	"github.com/goscape/goscape-services/modules/developer"
	"github.com/goscape/goscape-services/modules/feed"
	"github.com/goscape/goscape-services/modules/friends"
	"github.com/goscape/goscape-services/modules/hiscore"
	"github.com/goscape/goscape-services/modules/login"
	packetcapturemodule "github.com/goscape/goscape-services/modules/packetcapture"
	"github.com/goscape/goscape-services/modules/playerdata"
	telemetrymodule "github.com/goscape/goscape-services/modules/telemetry"
	"github.com/goscape/goscape-services/modules/website"
	"github.com/goscape/goscape-services/pkg/dskit/modules"
	"github.com/goscape/goscape-services/pkg/dskit/server"
	"github.com/goscape/goscape-services/pkg/dskit/services"
	"github.com/goscape/goscape-services/pkg/gamedb"
	"github.com/goscape/goscape-services/pkg/util/log"
	"github.com/zsrv/goscape/modules/ondemand"
	"github.com/zsrv/goscape/modules/world"
	"github.com/zsrv/goscape/pkg/cache"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/world/connhandler"
)

// The various modules that make up goscape.

const (
	// Individual targets

	OnDemand   string = "ondemand"
	Friends    string = "friends"
	Login      string = "login"
	World      string = "world"
	Database   string = "database"
	Account    string = "account"
	Hiscore    string = "hiscore"
	Feed       string = "feed"
	PlayerData string = "playerdata"
	Website    string = "website"
	Developer  string = "developer"

	Telemetry     string = "telemetry"
	PacketCapture string = "packetcapture"

	// Composite targets

	SingleBinary string = "all"
)

func (g *App) initOnDemand() (services.Service, error) {
	if !g.cfg.OnDemand.Enable {
		// arch-29.8: a disabled module contributes no service — returning
		// an IdleService made it masquerade as Running, which vacuously
		// satisfied AwaitRunning for any dependent and (for ondemand
		// specifically) is what let a standalone ondemand serve a
		// zero-value CRC snapshot instead of failing to start.
		g.logger.Info("module disabled", "module", "ondemand")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.OnDemand.Server.LogLevel != nil {
		logLevel = *g.cfg.OnDemand.Server.LogLevel
	}

	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create ondemand logger: %w", err)
	}
	logger = logger.With("component", "ondemand")

	g.cfg.OnDemand.Server.Log = logger

	// The dskit DAG declares OnDemand: {Common, World}, so g.world has been
	// initialised by the time initOnDemand runs (when World is enabled). When
	// the world module is disabled, worldConn stays nil and the / WS route
	// falls back to RootHandler only.
	var worldConn connhandler.ConnHandler
	var worldSrv *world.Server
	if g.world != nil && g.world.Server != nil {
		worldConn = g.world.Server
		worldSrv = g.world.Server
	} else if g.cfg.OnDemand.CachePath != "" {
		// arch-29.8: standalone ondemand (world disabled/not part of this
		// target) must build its own CRC snapshot — previously it silently
		// served the zero-value cache.CRC() left over from whatever ran
		// last (or all-zero on a fresh process), because only world's
		// startingFn ever called MakeCRCs. Runs BEFORE server.New below
		// (arch-29.8 fix wave): MakeCRCs doesn't need the server, and
		// failing before the HTTP listener binds means a bad cache path
		// leaks nothing.
		if err := cache.MakeCRCs(g.cfg.OnDemand.CachePath); err != nil {
			return nil, fmt.Errorf("failed to build crc table: %w", err)
		}
	}

	server.DisableSignalHandling(&g.cfg.OnDemand.Server)
	serv, err := server.New(g.cfg.OnDemand.Server)
	if err != nil {
		return nil, err
	}

	a, err := ondemand.New(g.cfg.OnDemand, logger, serv, worldConn)
	if err != nil {
		// server.New already bound the HTTP listener; ondemand.New failing
		// here (bad cache path, bad source-IP regex) would otherwise leak the
		// socket, since no service ever runs to Shutdown it (arch-29.8
		// follow-up).
		_ = serv.Close()
		return nil, fmt.Errorf("failed to create ondemand: %w", err)
	}
	g.ondemand = a

	// When the WS bridge is enabled and a world connection handler is wired,
	// WebSocketHandler owns GET / and falls back to RootHandler for
	// non-Upgrade requests (preserving the existing static dispatch chain).
	if g.cfg.OnDemand.WebSocket.Enable && worldConn != nil {
		g.ondemand.Server.HTTP.HandleFunc("GET /", g.ondemand.WebSocketHandler)
	} else {
		g.ondemand.Server.HTTP.HandleFunc("GET /", g.ondemand.RootHandler)
	}

	// arch-29.6: /healthz + /debug/status. worldSrv is nil when the world
	// module is disabled (standalone ondemand) — both adapters then report
	// hasWorld=false and /healthz degrades to a plain process-up 200. Two
	// mirrored HealthSnapshot structs (world's and ondemand's) avoid a
	// modules/ondemand → modules/world import; this adapter is the only
	// place that converts between them.
	//
	// The readiness verdict itself is world.Server.CheckReady (the same one
	// App.Ready feeds into /readyz). ErrStarting is translated to nil here
	// and only here: the legacy /healthz route has always answered 200 while
	// a world is inside its boot grace, and the Helm chart and operators
	// depend on that. Translating in the adapter also keeps modules/ondemand
	// free of any world sentinel — a non-nil error is simply a 503.
	ready := func(ctx context.Context) (error, bool) {
		if worldSrv == nil {
			return nil, false
		}
		if err := worldSrv.CheckReady(ctx); err != nil && !errors.Is(err, world.ErrStarting) {
			return err, true
		}
		return nil, true
	}

	ondemand.RegisterHealthRoutes(g.ondemand.Server.HTTP, ready, func() (ondemand.HealthSnapshot, bool) {
		if worldSrv == nil {
			return ondemand.HealthSnapshot{}, false
		}
		s := worldSrv.HealthSnapshot()
		return ondemand.HealthSnapshot{
			LastTick:        s.LastTick,
			CurrentTick:     s.CurrentTick,
			PlayersOnline:   s.PlayersOnline,
			LastCycleMillis: s.LastCycleMillis,
		}, true
	}, g.cfg.OnDemand.DebugStatusEnabled)

	servicesToWaitFor := func() []services.Service {
		return []services.Service{}
	}

	return ondemand.NewOndemandService(g.ondemand, serv, servicesToWaitFor), nil
}

func (g *App) initLogin() (services.Service, error) {
	if !g.cfg.Login.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "login")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.Login.LogLevel != nil {
		logLevel = slog.Level(*g.cfg.Login.LogLevel)
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create login logger: %w", err)
	}
	logger = logger.With("component", "login")

	cfg := g.cfg.Login
	cfg.InternalToken = g.cfg.InternalGRPC.Token
	l, err := login.New(cfg, g.cfg.Database, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create login: %w", err)
	}
	g.login = l

	return g.login, nil
}

func (g *App) initFriends() (services.Service, error) {
	if !g.cfg.Friends.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "friends")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.Friends.LogLevel != nil {
		logLevel = slog.Level(*g.cfg.Friends.LogLevel)
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create friends logger: %w", err)
	}
	logger = logger.With("component", "friends")

	cfg := g.cfg.Friends
	cfg.InternalToken = g.cfg.InternalGRPC.Token
	f, err := friends.New(cfg, g.cfg.Database, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create friends: %w", err)
	}
	g.friends = f

	return g.friends, nil
}

func (g *App) initAccount() (services.Service, error) {
	if !g.cfg.Account.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "account")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.Account.LogLevel != nil {
		logLevel = slog.Level(*g.cfg.Account.LogLevel)
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create account logger: %w", err)
	}
	logger = logger.With("component", "account")

	cfg := g.cfg.Account
	cfg.InternalToken = g.cfg.InternalGRPC.Token
	a, err := account.New(cfg, g.cfg.Database, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create account: %w", err)
	}
	g.account = a
	return g.account, nil
}

func (g *App) initHiscore() (services.Service, error) {
	if !g.cfg.Hiscore.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "hiscore")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.Hiscore.Server.LogLevel != nil {
		logLevel = *g.cfg.Hiscore.Server.LogLevel
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create hiscore logger: %w", err)
	}
	logger = logger.With("component", "hiscore")

	g.cfg.Hiscore.Server.Log = logger
	server.DisableSignalHandling(&g.cfg.Hiscore.Server)
	serv, err := server.New(g.cfg.Hiscore.Server)
	if err != nil {
		return nil, err
	}

	cfg := g.cfg.Hiscore
	cfg.Revision = revision.Expected
	if g.cfg.Telemetry.Enabled { // as for the world, below
		cfg.Meter = otel.GetMeterProvider().Meter("github.com/goscape/goscape-services/modules/hiscore")
	}
	h, err := hiscore.New(cfg, g.cfg.Database, logger, serv)
	if err != nil {
		// server.New already bound the listener; failing here would
		// otherwise leak the socket (same posture as initOnDemand).
		_ = serv.Close()
		return nil, fmt.Errorf("failed to create hiscore: %w", err)
	}
	g.hiscore = h

	return hiscore.NewHiscoreService(h, serv), nil
}

func (g *App) initFeed() (services.Service, error) {
	if !g.cfg.Feed.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "feed")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.Feed.Server.LogLevel != nil {
		logLevel = *g.cfg.Feed.Server.LogLevel
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create feed logger: %w", err)
	}
	logger = logger.With("component", "feed")

	g.cfg.Feed.Server.Log = logger
	server.DisableSignalHandling(&g.cfg.Feed.Server)
	serv, err := server.New(g.cfg.Feed.Server)
	if err != nil {
		return nil, err
	}

	cfg := g.cfg.Feed
	cfg.Revision = revision.Expected
	if g.cfg.Telemetry.Enabled { // as for the world, below
		cfg.Meter = otel.GetMeterProvider().Meter("github.com/goscape/goscape-services/modules/feed")
	}
	f, err := feed.New(cfg, g.cfg.Database, logger, serv)
	if err != nil {
		// server.New already bound the listener; see initHiscore.
		_ = serv.Close()
		return nil, fmt.Errorf("failed to create event feed: %w", err)
	}
	g.feed = f

	return feed.NewFeedService(f, serv), nil
}

func (g *App) initPlayerData() (services.Service, error) {
	if !g.cfg.PlayerData.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "playerdata")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.PlayerData.Server.LogLevel != nil {
		logLevel = *g.cfg.PlayerData.Server.LogLevel
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create player data logger: %w", err)
	}
	logger = logger.With("component", "playerdata")

	g.cfg.PlayerData.Server.Log = logger
	server.DisableSignalHandling(&g.cfg.PlayerData.Server)
	serv, err := server.New(g.cfg.PlayerData.Server)
	if err != nil {
		return nil, err
	}

	cfg := g.cfg.PlayerData
	cfg.Revision = revision.Expected
	if g.cfg.Telemetry.Enabled { // as for the world, below
		cfg.Meter = otel.GetMeterProvider().Meter("github.com/goscape/goscape-services/modules/playerdata")
	}
	p, err := playerdata.New(cfg, g.cfg.Database, logger, serv)
	if err != nil {
		// server.New already bound the listener; see initHiscore.
		_ = serv.Close()
		return nil, fmt.Errorf("failed to create player data API: %w", err)
	}
	g.playerData = p

	return playerdata.NewPlayerDataService(p, serv), nil
}

func (g *App) initWebsite() (services.Service, error) {
	if !g.cfg.Website.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "website")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.Website.Server.LogLevel != nil {
		logLevel = *g.cfg.Website.Server.LogLevel
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create website logger: %w", err)
	}
	logger = logger.With("component", "website")

	// The login the website shows is shared by two settings of the portal's
	// that the website cannot see. When this process runs that portal too,
	// say what is missing: each half looks complete by itself.
	if g.cfg.Account.Enable && g.cfg.Account.PublicURL == g.cfg.Website.Portal.URL {
		for _, hint := range g.cfg.Website.PortalHints(g.cfg.Account.Website.Origins, g.cfg.Account.Session.CookieDomain) {
			logger.Warn("the website and the account portal do not share a login: " + hint)
		}
	}

	g.cfg.Website.Server.Log = logger
	server.DisableSignalHandling(&g.cfg.Website.Server)
	serv, err := server.New(g.cfg.Website.Server)
	if err != nil {
		return nil, err
	}

	cfg := g.cfg.Website
	cfg.Revision = revision.Expected
	w, err := website.New(cfg, g.cfg.Database, logger, serv)
	if err != nil {
		// server.New already bound the listener; see initHiscore.
		_ = serv.Close()
		return nil, fmt.Errorf("failed to create website: %w", err)
	}
	g.website = w

	return website.NewWebsiteService(w, serv), nil
}

func (g *App) initDeveloper() (services.Service, error) {
	if !g.cfg.Developer.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "developer")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.Developer.Server.LogLevel != nil {
		logLevel = *g.cfg.Developer.Server.LogLevel
	}
	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create developer logger: %w", err)
	}
	logger = logger.With("component", "developer")

	// As for the website above; here nothing works without it.
	if g.cfg.Account.Enable && g.cfg.Account.PublicURL == g.cfg.Developer.Portal.URL {
		for _, hint := range g.cfg.Developer.PortalHints(g.cfg.Account.Website.Origins, g.cfg.Account.Session.CookieDomain) {
			logger.Warn("nobody can use the developer portal until it shares the account portal's login: " + hint)
		}
	}

	g.cfg.Developer.Server.Log = logger
	server.DisableSignalHandling(&g.cfg.Developer.Server)
	serv, err := server.New(g.cfg.Developer.Server)
	if err != nil {
		return nil, err
	}

	d, err := developer.New(g.cfg.Developer, g.cfg.Database, logger, serv)
	if err != nil {
		// server.New already bound the listener; see initHiscore.
		_ = serv.Close()
		return nil, fmt.Errorf("failed to create developer portal: %w", err)
	}
	g.developer = d

	return developer.NewDeveloperService(d, serv), nil
}

// initDatabase is the migration anchor: it brings the central-database
// schema up to date before any DB-using module starts (login, friends,
// account, hiscore, feed, playerdata, website, and developer all depend on it
// in the graph).
// It holds no runtime connection — each of them opens its own pool
// (independent-clients model, pkg/gamedb doc).
func (g *App) initDatabase() (services.Service, error) {
	if !g.cfg.Login.Enable && !g.cfg.Friends.Enable && !g.cfg.Account.Enable && !g.cfg.Hiscore.Enable && !g.cfg.Feed.Enable && !g.cfg.PlayerData.Enable && !g.cfg.Website.Enable && !g.cfg.Developer.Enable {
		// No DB consumer in this target — contribute no service
		// (arch-29.8 posture: a disabled module must not masquerade
		// as Running).
		g.logger.Info("module disabled", "module", "database")
		return nil, nil
	}

	logger, err := log.NewLogger(slog.Level(g.cfg.LogLevel), g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create database logger: %w", err)
	}
	logger = logger.With("component", "database")

	return gamedb.NewMigratorService(g.cfg.Database, logger), nil
}

// initTelemetry brings up the OpenTelemetry providers and, when Kafka
// brokers are configured, the buffering Emitter behind pkg/telemetry's
// registry. Every emit call site in the engine goes through that registry,
// so with the module off they keep hitting the no-op Emitter.
func (g *App) initTelemetry() (services.Service, error) {
	if !g.cfg.Telemetry.Enabled {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "telemetry")
		return nil, nil
	}

	logger, err := log.NewLogger(slog.Level(g.cfg.LogLevel), g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create telemetry logger: %w", err)
	}
	logger = logger.With("component", "telemetry")

	t, err := telemetrymodule.New(g.cfg.Telemetry, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create telemetry: %w", err)
	}
	g.telemetry = t

	return g.telemetry, nil
}

// initPacketCapture constructs the capture module unconditionally — even
// when it is disabled — because initWorld snapshots g.packetcapture.Capture()
// and a disabled module hands it the no-op Tapper. Only the SERVICE is
// withheld when disabled, so nothing starts and no Kafka client is opened.
func (g *App) initPacketCapture() (services.Service, error) {
	logger, err := log.NewLogger(slog.Level(g.cfg.LogLevel), g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create packetcapture logger: %w", err)
	}
	logger = logger.With("component", "packetcapture")

	cfg := g.cfg.packetCaptureConfig()
	m, err := packetcapturemodule.New(cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to create packetcapture: %w", err)
	}
	g.packetcapture = m

	if !cfg.Enabled {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "packetcapture")
		return nil, nil
	}

	return g.packetcapture, nil
}

func (g *App) initWorld() (services.Service, error) {
	if !g.cfg.World.Enable {
		// arch-29.8: see initOnDemand's disabled branch for rationale.
		g.logger.Info("module disabled", "module", "world")
		return nil, nil
	}

	logLevel := slog.Level(g.cfg.LogLevel)
	if g.cfg.World.LogLevel != nil {
		logLevel = slog.Level(*g.cfg.World.LogLevel)
	}

	logger, err := log.NewLogger(logLevel, g.cfg.LogFormat, os.Stdout, log.WithSourceFormat(g.cfg.LogSource))
	if err != nil {
		return nil, fmt.Errorf("failed to create world logger: %w", err)
	}

	world.DisableSignalHandling(&g.cfg.World)
	// The DAG declares World: {..., PacketCapture}, so g.packetcapture has
	// been initialised by the time we get here; Capture() is the no-op
	// Tapper unless the capture module is enabled.
	cfg := g.cfg.World
	cfg.InternalToken = g.cfg.InternalGRPC.Token
	if g.cfg.Telemetry.Enabled {
		// The global provider hands out a meter that starts recording once
		// the telemetry module has installed the real one, so asking for it
		// here, before any service has started, is fine. With telemetry off
		// the world gets no meter and measures nothing.
		cfg.Meter = otel.GetMeterProvider().Meter("github.com/zsrv/goscape/modules/world")
	}
	w, err := world.New(cfg, logger, g.packetcapture.Capture())
	if err != nil {
		return nil, fmt.Errorf("failed to create world: %w", err)
	}
	g.world = w

	servicesToWaitFor := func() []services.Service {
		return []services.Service{}
	}

	return world.NewWorldService(g.world.Server, g.world.GetLoginClient(), g.world.GetFriendsClient(), servicesToWaitFor), nil
}

func (g *App) setupModuleManager(logger *slog.Logger) error {
	mm := modules.NewManager(logger)

	// Common is a module that exists only to map dependencies
	const Common = "common"

	mm.RegisterModule(Common, nil, modules.UserInvisibleModule)

	mm.RegisterModule(OnDemand, g.initOnDemand)
	mm.RegisterModule(Friends, g.initFriends)
	mm.RegisterModule(Login, g.initLogin)
	mm.RegisterModule(World, g.initWorld)
	mm.RegisterModule(Database, g.initDatabase, modules.UserInvisibleModule)
	mm.RegisterModule(Account, g.initAccount)
	mm.RegisterModule(Hiscore, g.initHiscore)
	mm.RegisterModule(Feed, g.initFeed)
	mm.RegisterModule(PlayerData, g.initPlayerData)
	mm.RegisterModule(Website, g.initWebsite)
	mm.RegisterModule(Developer, g.initDeveloper)
	mm.RegisterModule(Telemetry, g.initTelemetry, modules.UserInvisibleModule)
	mm.RegisterModule(PacketCapture, g.initPacketCapture, modules.UserInvisibleModule)

	mm.RegisterModule(SingleBinary, nil)

	deps := map[string][]string{
		Common: {},

		Database:      {Common},
		OnDemand:      {Common, World},
		Friends:       {Common, Database},
		Login:         {Common, Database, Telemetry},
		World:         {Common, Login, Friends, Telemetry, PacketCapture},
		Account:       {Common, Database, Telemetry},
		Hiscore:       {Common, Database, Telemetry},
		Feed:          {Common, Database, Telemetry},
		PlayerData:    {Common, Database, Telemetry},
		Website:       {Common, Database},
		Developer:     {Common, Database},
		Telemetry:     {Common},
		PacketCapture: {Common, Telemetry},

		// Telemetry and PacketCapture are not listed here: both are
		// user-invisible and arrive as dependencies of login, world,
		// hiscore, feed and playerdata.
		SingleBinary: {OnDemand, Friends, Login, World, Account, Hiscore, Feed, PlayerData, Website, Developer},
	}

	for mod, targets := range deps {
		if err := mm.AddDependency(mod, targets...); err != nil {
			return err
		}
	}

	g.ModuleManager = mm

	g.deps = deps

	return nil
}
