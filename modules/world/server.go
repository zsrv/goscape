package world

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zsrv/goscape/pkg/dskit/signals"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/fonttype"
	"github.com/zsrv/goscape/pkg/gamemap"
	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/io/filestream"
	"github.com/zsrv/goscape/pkg/io/protocol"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/midi"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/packall"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/script"
	"github.com/zsrv/goscape/pkg/tapper"
	"github.com/zsrv/goscape/pkg/wordenc/encfilter"
	"github.com/zsrv/goscape/pkg/zone"
)

// SignalHandler used by Server.
type SignalHandler interface {
	// Loop starts the signals handler. This method is blocking, and returns
	// only after signal is received, or Stop is called.
	Loop()

	// Stop blocked Loop method.
	Stop()
}

type Server struct {
	handler     SignalHandler
	tcpListener net.Listener
	quit        chan struct{}
	log         *slog.Logger // component=world.server (server lifecycle)
	logNet      *slog.Logger // component=world.net (per-connection I/O)
	logTick     *slog.Logger // component=world.tick
	logScript   *slog.Logger // component=world.script
	logContent  *slog.Logger // component=world.content
	logFriends  *slog.Logger // component=world.friends
	loginClient LoginClient
	// tap is the seam handle owned by the tapper dskit
	// module. Nil in test paths (newTestServer); production always non-nil via
	// NewServer. Threaded onto per-connection client.tap in handleTCPConn.
	tap tapper.Tapper

	// metrics is nil unless cfg.Meter was given (telemetry on): see
	// metrics.go. Every use checks for nil.
	metrics *worldMetrics
	// friendsClient is the gRPC seam to the friends server. Nil when
	// FriendsServerEnabled=false; in that case s.friendsBridge resolves
	// to noopBridges{} via defaultFriendsBridge.
	friendsClient FriendsClient
	cfg           Config
	// rsaKey is the RSA key used to decrypt the login block. Resolved in
	// NewServer from cfg.RSAPrivateKeyPath (custom) or protocol.DefaultRSAKey
	// (built-in). May be nil in test-only Server literals; the login decode
	// site falls back to DefaultRSAKey when nil.
	rsaKey *protocol.RSAKey
	tcpWg  sync.WaitGroup
	// admissionGateMu guards the quit-check/tcpWg.Add/trackConn triple at
	// BOTH admission sites (serveTCP's accept loop and the WS bridge's
	// HandleConn) against Shutdown's close(quit)+closeLiveConns+Wait,
	// making admission atomic: a connection either registers in tcpWg AND
	// the live-conn registry before quit closes (so Shutdown both closes
	// it and observes it in Wait) or is refused. Gating matters even in
	// production: a chatty client re-arms its read deadline forever, so an
	// admitted-but-untracked conn would wedge Shutdown — the gate is what
	// makes closeLiveConns complete. (serveTCP's floor registration in
	// tcpWg only prevents WaitGroup misuse — Add racing a Wait that saw a
	// transient zero — it cannot prevent a missed trackConn.)
	admissionGateMu sync.Mutex
	// liveConns/liveConnsMu track every accepted connection so Shutdown can
	// close them. The read loop in handleTCPConn re-arms its deadline on
	// every successful read, so a chatty client that keeps sending never
	// trips the deadline on its own — without an explicit close, Shutdown's
	// tcpWg.Wait would block on that connection's goroutine forever
	// (arch-28.4c). Populated by trackConn at the two admission sites,
	// under admissionGateMu and synchronously with each tcpWg.Add(1)
	// (serveTCP's accept loop; HandleConn), and cleared by untrackConn
	// (deferred in serveConn); closeLiveConns (called from Shutdown)
	// closes every tracked conn.
	liveConns   map[net.Conn]struct{}
	liveConnsMu sync.Mutex
	// tickWg tracks the runTickLoop goroutine spawned in Run(). Shutdown
	// closes s.quit and then waits on tickWg so the tick goroutine has
	// fully exited before cleanup proceeds. Arc 18 R2 — without this,
	// Shutdown could return while runTickLoop was still executing tick
	// phases (processSessionLogs / processCleanup / etc.).
	tickWg sync.WaitGroup

	// onDemand is the 50ms OnDemand cycle that services client cache
	// requests (OnDemand.ts:11-120 at pin 9aadcec4). Initialized in
	// NewServer; run loop started in Run() alongside the tick goroutine
	// and stopped by the same s.quit signal in Shutdown().
	// odWg lets Shutdown() wait for the run goroutine to exit before
	// returning, keeping teardown ordering consistent with tickWg.
	onDemand *onDemand
	odWg     sync.WaitGroup

	// saveWg tracks in-flight player-save RPC goroutines (PlayerLogout /
	// PlayerAutosave, which carry the Save() blob). Shutdown waits on it
	// before cancelling bridgesCtx so a save fired moments before stop —
	// e.g. a player who logged out just before the operator killed the
	// server — actually reaches the login server instead of being aborted
	// by bridgesCancel mid-flight.
	saveWg sync.WaitGroup

	// logoutRequests is TS World.logoutRequests (World.ts:794-803, 811,
	// 2238 @1d25566c): the usernames of players who have LEFT the world and
	// whose final save has not yet been accepted by the login server. A
	// login for one of them is turned away with reply 5 until it has. The
	// value counts in-flight saves for the name. Guarded by
	// logoutRequestsMu: read on connection goroutines (handleLogin) and
	// written by the tick and by the save goroutines.
	logoutRequests   map[string]int
	logoutRequestsMu sync.Mutex

	// players bundles the rev-254 World player containers (TS
	// World.ts:145-148 @2e3bcf43, upstream a8186b95): the protocol slot
	// array (`players: (Player|null)[2048]`, lowest-free assignment via
	// getNextPlayerSlot) plus the IP-bucketed playerLoop
	// (HashTable<Player>(8)) that fixes per-tick processing order.
	// players.all() iterates the playerLoop (bucket order then login
	// order), NOT slot order. Keeps PORTING-EXCEPTION
	// (gap-db-datastruct-4) closed, now via the playerLoop port.
	// TS refs: login insert World.ts:875-922, removePlayer
	// World.ts:1576-1599, getNextPlayerSlot World.ts:1634-1642,
	// getTotalPlayers World.ts:1691-1702.
	players    *playerList
	newPlayers []*Player // guarded by playersMu; drained by processLogins
	playersMu  sync.RWMutex
	// playerScratch is the reusable snapshot buffer behind snapshotPlayers
	// (tick.go). Tick-goroutine-only: the per-tick passes that snapshot
	// players run strictly sequentially on the tick goroutine, so one
	// buffer serves them all. Off-tick snapshotters (saveAllOnShutdown)
	// must keep allocating their own copies.
	playerScratch []*Player
	// huntScratch is the reusable candidate buffer shared by the four
	// npc-hunt variants (huntPlayers/huntNpcs/huntObjs/huntLocs). PERF-2:
	// hunts run once per hunting NPC per tick, and pre-fix each scan
	// allocated its candidate slice. Tick-goroutine-only; one hunt scan
	// runs at a time, and huntAll nils the entries after picking so the
	// scratch never pins despawned entities.
	huntScratch []entity
	currentTick int

	// lastTickNano/currentTickAtomic/lastCycleMillis mirror tick-goroutine
	// state into atomics so HealthSnapshot (arch-29.6) can be called from
	// any goroutine (the ondemand /healthz + /debug/status handlers) without
	// taking playersMu or racing s.currentTick/s.lastCycleStats, which are
	// tick-goroutine-owned. Stamped together, once per tick, by stampTick
	// (tick.go, immediately after s.currentTick++) — zero locks added to
	// the tick path.
	lastTickNano      atomic.Int64 // UnixNano of the last completed tick; 0 before the first tick
	currentTickAtomic atomic.Int64 // snapshot of s.currentTick
	lastCycleMillis   atomic.Int64 // snapshot of lastCycleStats[statCycle]

	// bootTime is the boot-grace reference CheckReady measures against
	// (ready.go): how long this world has been allowed to reach its first
	// tick. Written once in NewServer, before the Server escapes it, and
	// read-only afterwards, so CheckReady is safe from any goroutine.
	bootTime time.Time

	// shutdownTick is the tick on which the world will halt. -1 means
	// no shutdown scheduled. Set by Server.rebootTimer; consumed by
	// Server.processShutdown (called at top of tick body when
	// s.currentTick >= s.shutdownTick && s.shutdownTick != -1).
	// Mirrors TS World.shutdownTick (World.ts:166). NAI-182.
	shutdownTick int

	// mapUpdateTick is the tick on which the players in mapUpdatePlayers are
	// logged out because the map they are on has changed; -1 when none are
	// waiting for that. See map_update.go. TS World.mapUpdateTick.
	mapUpdateTick    int
	mapUpdatePlayers map[*Player]struct{}

	// shutdownGraceful is set by Server.processShutdown when zero
	// players remain after a reboot. The tick loop returns when set,
	// and world.go runFn distinguishes this from an "unexpected" stop
	// by checking the flag before returning fmt.Errorf. NAI-182.
	shutdownGraceful bool

	// tickRate is the per-tick sleep interval. Initialised to
	// defaultTickRate by New(...); mutated at runtime by the
	// ::speed dev-block cheat (NAI-188; mirrors TS World.tickRate).
	// Read/written exclusively on the tick goroutine.
	tickRate time.Duration

	// gracefulExit is closed by Server.processShutdown to unblock
	// Server.Run()'s errChan select. Distinct from s.quit (which is
	// closed by Server.Shutdown() via the dskit stoppingFn) to avoid
	// double-close panic. NAI-182.
	gracefulExit chan struct{}

	gamemap *gamemap.GameMap

	// lineValidatorOverride is a test-only seam: when non-nil,
	// scriptLineValidator() returns it instead of
	// gamemap.Pathfinder.LineValidator. Production New() never sets
	// this; only test fixtures that need to wire a stub LineValidator
	// without a real gamemap (e.g., FindClosestNpcBy* tests in
	// modules/world/npc_script_lookup_test.go) write to it directly.
	// Nil = production path (read from gamemap).
	lineValidatorOverride script.LineValidator

	// invs is world-shared inventories (banks, shops) keyed by InvType id.
	// Empty until populated by non-4a code. Listeners with Source==-1 read from here.
	invs map[int]*inventory.Inventory

	paramTypes   *objtype.ParamTypeConfigs
	objTypes     *objtype.ObjTypeConfigs
	invTypes     *objtype.InvTypeConfigs
	dbTableTypes *objtype.DbTableTypeConfigs
	dbRowTypes   *objtype.DbRowTypeConfigs
	dbTableIndex *objtype.DbTableIndex
	varpTypes    *objtype.VarpTypeConfigs
	varbitTypes  *objtype.VarBitTypeConfigs
	varsTypes    *objtype.VarsTypeConfigs
	varnTypes    *objtype.VarnTypeConfigs
	enumTypes    *objtype.EnumTypeConfigs
	structTypes  *objtype.StructTypeConfigs
	locTypes     *objtype.LocTypeConfigs
	configsView  serverConfigsView
	invLookup    invLookupView
	npcLookup    serverNpcLookup

	// world-scoped var state for PUSH_VARS / POP_VARS.
	vars        []int32
	varsStrings []string
	worldVars   worldVarsView

	npcTypes       *objtype.NPCTypeConfigs
	huntTypes      *objtype.HuntTypeConfigs
	idkTypes       *objtype.IdkTypeConfigs
	mesanimTypes   *objtype.MesanimTypeConfigs
	fontTypes      []*fonttype.FontType
	seqTypes       *objtype.SeqTypeConfigs
	spotanimTypes  *objtype.SpotanimTypeConfigs
	categoryTypes  *objtype.CategoryTypeConfigs
	componentTypes *objtype.ComponentTypeConfigs

	// configsPtr holds the concurrent-reader snapshot of all type-config
	// registries. Updated atomically by storeConfigsSnapshot after each
	// Reload and at NewServer startup. Per-connection goroutines read
	// through loginConfigs() instead of accessing raw fields directly.
	// DEVIATION-NAI-C-CONFIGS-ATOMIC-SWAP; see configs_snapshot.go.
	configsPtr atomic.Pointer[serverConfigsSnapshot]

	// wordenc filters player-visible chat text through the RS2 word-encoding
	// substitution rules loaded from the wordenc jagfile. Populated at
	// NewServer via encfilter.Load(cfg.WordEncPath) (default
	// "data/raw/wordenc"); test paths inject encfilter.Empty(). TS ref:
	// Engine-TS/src/cache/wordenc/WordEnc.ts:35-37.
	wordenc *encfilter.Filter

	// midi caches per-track MIDI lengths parsed from the client cache's
	// archive 3 at world start. Mirrors TS Midi (src/cache/midi/Midi.ts
	// @2e3bcf43, loaded by World.start at World.ts:296). Feeds
	// PlayJingle's delay field (Midi.getLength) and the MIDI_LENGTH op
	// (Midi.getTickLength). A10 replaced the 244-era midiPack name→id
	// registry — name resolution moved to compile time (ScriptVarType
	// MIDI; tools/pack/Compiler.ts:199 loads midi.pack as a symbol table).
	// Nil-safe: a nil *midi.Cache degrades every length to 0.
	midi *midi.Cache

	npcs          [16384]*Npc
	npcLoop       []*Npc
	npcEventQueue []NpcEventRequest
	// lastUsedNpcSlot is the most recently registered nid (TS
	// EntityList.lastUsedIndex); allocNpcSlot searches upwards from the next.
	lastUsedNpcSlot int

	// worldScriptQueue holds scripts suspended to the world tick. Each
	// entry awaits its delay countdown, then re-enters ScriptRunner
	// at the start of the next tick where it reaches delay==0. Drained
	// by processWorldQueue (T9). Producer call sites: resumeOrFinish
	// (player path, T10), resumeOrFinishNpc (npc path, T11),
	// processWorldQueue itself (world self-loop via resumeOrFinishWorld,
	// T12). Mirrors TS World.queue at World.ts:534-559.
	//
	// Single-tick goroutine ownership; no mutex required.
	worldScriptQueue []worldScriptQueueEntry
	objDelayedQueue  []objDelayedRequest // NAI-134

	// rsbuf is the per-tick stateful encoder core (NAI-29). Tick-goroutine-
	// owned: connection goroutines never touch it. Hooks for AddPlayer/
	// AddNpc/ComputePlayer/Cleanup wired in NAI-29 Bundle 4 Tasks 4.2-4.6.
	// Parallel-write window: existing encoder does not yet read from this
	// state (canonical at NAI-30+).
	rsbuf *rsbuf.Buf

	zoneMap       *zone.ZoneMap
	zonesTracking map[*zone.Zone]struct{}
	locObjTracker entitypkg.LifecycleTracker // concrete type *locObjTracker (modules/world/loc_tracker.go); initialized in NewServer
	locOps        *serverLocOps

	scriptProvider *script.Provider

	// Social/moderation bridges (NAI-72). Default to noopBridges{} in
	// NewServer; tests inject recordingBridges via installRecordingBridges.
	// Real impls deferred per NAI-72-D-{FRIENDS-SERVER-BRIDGE,
	// LOGIN-SERVER-BRIDGE-MOD, LOGGER-BRIDGE}.
	friendsBridge      FriendsBridge
	friendsDispatcher  FriendsDispatcher
	friendsAdminBridge FriendsAdminBridge
	// friendsMutationDispatcher is the single global ordered FIFO queue
	// for every friends-server mutation RPC (arch-29.13). NOT the same
	// thing as friendsDispatcher above (that's the opposite-direction
	// friends-server -> world push sink) — see friends_dispatcher.go's
	// naming note. Constructed here in NewServer; its worker goroutine is
	// started separately by NewWorldService's startingBody (arch-29.8
	// acquisition-in-starting convention) and folded into bridgeWg.
	friendsMutationDispatcher *friendsMutationDispatcher
	worldEventsDispatcher     WorldEventsDispatcher
	worldEventsCancel         context.CancelFunc
	loginBridgeMod            LoginBridgeMod
	loggerBridge              LoggerBridge
	// feedReports sends the login service what goes into the public event
	// feed; nil without a login service. Its worker is started and joined
	// like friendsMutationDispatcher's.
	feedReports *feedReports
	// experienceReports is the same for the experience history.
	experienceReports *experienceReports

	// bridgesCtx is the parent context for fire-and-forget gRPC calls
	// from grpcFriendsBridge / loginGRPCBridgeMod, from the inline login-side
	// PlayerLogout (sendPlayerLogoutWithRetry) and PlayerAutosave
	// goroutines spawned in server.go, and from the friends
	// PlayerLogin / PlayerLogout mutations that server.go and tick.go now
	// enqueue on the single friendsMutationDispatcher worker (arch-29.13)
	// instead of spawning a goroutine per call. Each call wraps it with a
	// per-call WithTimeout (bridgeCallTimeout). bridgesCancel is invoked
	// from Shutdown so in-flight bridge calls observe cancellation promptly
	// instead of running until their per-call deadline.
	// Arc 18 R3 — concurrency / shutdown-safety.
	bridgesCtx    context.Context
	bridgesCancel context.CancelFunc

	// logoutSaveRetryDelay is the pause between sendPlayerLogoutWithRetry
	// attempts (arch-28.5). Set to 2*time.Second in NewServer; tests shrink
	// it to keep retry tests fast.
	logoutSaveRetryDelay time.Duration

	// bridgeRetryDelay is the pause between retryBridgeRegistration
	// attempts (arch-29.3). Set to 5*time.Second in NewServer; tests shrink
	// it to keep retry tests fast.
	bridgeRetryDelay time.Duration

	// bridgeWg tracks the retryBridgeRegistration goroutines so Shutdown
	// can join them after bridgesCancel — arch-29.3 fix wave: Shutdown
	// must never return with a registration retrier still live.
	bridgeWg sync.WaitGroup

	// worldStartupDone gates the PlayerLogin dispatch (callPlayerLoginRPC)
	// until the WorldStartup registration RPC has succeeded — arch-29.3
	// fix wave. WorldStartup performs a blanket
	// `UPDATE account_login SET logged_in=0 WHERE node_id=? AND profile=?`,
	// so admitting a login while the background registration retry is
	// still pending would let the eventually-successful retry wipe that
	// LIVE session's logged_in flag and falsify the duplicate-login guard.
	// Because the gate only opens inside the same RPC that performs the
	// wipe (worldStartupCall), any login admitted after it opens strictly
	// postdates the wipe — restoring the TS ordering guarantee (the TS
	// login queue processes the reset before any login). Standalone worlds
	// (no login client) have no registration to wait for; initLoginGate
	// opens the gate immediately for them.
	worldStartupDone atomic.Bool

	// sessionLogs is the per-tick session-log accumulator. NAI-74. Pushed by
	// Player.AddSessionLog; flushed via processSessionLogs in the tick loop.
	//
	// sessionLogsMu guards append (AddSessionLog, called from any goroutine
	// via packet-handler/script paths and from the tick goroutine via
	// processSessionLogs' coord-log push) and the per-tick swap+clear
	// performed by processSessionLogs. Arc 18 audit (R1 — concurrency).
	sessionLogsMu sync.Mutex
	sessionLogs   []SessionLog

	// wealthTransactions / wealthGroups are TS World.wealthTransactions and
	// World.wealthTransactionGroup (World.ts:173-174 @1d25566c): the
	// cycle's wealth events, appended by addWealthEvent and emptied by
	// processWealthEvents at the end of every tick. wealthGroups keeps the
	// grouped records in the order their groups were opened (a JS Map's
	// iteration order); wealthGroupIndex finds a group by key. wealthMu
	// guards all three.
	wealthMu           sync.Mutex
	wealthTransactions []WealthTransaction
	wealthGroups       []WealthTransaction
	wealthGroupIndex   map[wealthGroupKey]int

	// Login rate-limit attempt counters (rev-254 A4). Mirror TS
	// World.loginAddressAttempts / loginDeviceAttempts (World.ts:176-177
	// @2e3bcf43): per-remote-address (60s TTL) and per-uid@address (15s
	// TTL) counters consulted by handleLogin when NodeProduction is on.
	// Zero values are ready to use; internally mutex-guarded (handleLogin
	// runs on per-connection goroutines). See login_ratelimit.go.
	loginAddressAttempts ttlAttemptCache
	loginDeviceAttempts  ttlAttemptCache

	testPathfinder pathfinderForTarget // injected by tests; nil in production

	// broadcastMesFunc is the broadcast sink for Server.BroadcastMes-style
	// fanouts. Production wiring (nil) routes to BroadcastMes; tests
	// override to capture without exercising the player connection layer.
	// NAI-190.
	broadcastMesFunc func(msg string)

	// pmCount is the monotonic counter feeding the low 16 bits of the
	// pmId stamped on each FriendThread private_message payload.
	// Mirrors TS World.pmCount. Used only by nextPmId (NAI-158).
	// R4 (Arc 18): atomic.Uint32 to future-proof against cross-goroutine
	// callers; today only the tick goroutine calls nextPmId so the field
	// is safe but the audit flagged it as fragile.
	pmCount atomic.Uint32

	// --- rebuild async worker plane (spec 2026-05-18-rebuild-async-fsnotify) ---

	// rebuildReq carries pack-and-reload requests from the ::rebuild handler
	// and the contentWatcher to runRebuildWorker. Depth 1 with non-blocking
	// send: a queued request coalesces all concurrent senders into one pack.
	rebuildReq chan struct{}

	// rebuildResult carries completion events back to the tick goroutine,
	// drained non-blocking at the top of runTickLoopWithRate's for-body.
	// Depth 1; worker waits for in-flight result to be drained before
	// accepting the next request, so a second concurrent enqueue is
	// impossible.
	rebuildResult chan rebuildResult

	// rebuildMu guards rebuildBusy + rebuildPending.
	// Held only across state transitions; never across packFn.
	rebuildMu sync.Mutex

	// rebuildBusy is true while packFn is running on the worker.
	rebuildBusy bool

	// rebuildPending is set by dispatchRebuildRequest. Worker re-queues
	// itself on completion if pending is true (closes the race where a
	// request arrives during the brief window between worker drain and
	// busy=false). Mirrors TS DevThread.processNextQueue.
	rebuildPending bool

	// packFn is the function the worker invokes. Defaults to
	// packall.Build; test code overrides to avoid 7s real-content packs.
	packFn func(srcDir, outDir, dataPackDir, rawDir string) (packall.Result, error)

	// reloadFn is the function the tick-drain invokes on success. Defaults
	// to s.reload; test code overrides to record invocations / inject errors.
	reloadFn func(clearInvs bool, changed map[string]bool) error

	// watchSessionFn is the function runContentWatcher's supervisor loop
	// invokes for each fsnotify watcher session. Defaults to
	// s.runWatchSession; test code overrides to stub session lifecycle.
	// Mirrors the packFn/reloadFn seam pattern. Returns true to request
	// a supervisor restart, false to exit cleanly.
	watchSessionFn func() bool

	// runScriptFn is the seam tick.go uses to fire a script (the four
	// call sites at tick.go:275, :482, :531, :582 — processLogins,
	// processPlayerQueue, processPlayerInteractions, and the timer
	// dispatcher respectively; line numbers may drift, grep for
	// `s\.runScriptFn\(` in tick.go to re-verify). Defaults to
	// (*Server).runScript in NewServer + newTestServer. Tests override
	// to capture invocation args (e.g., the LONG-strip pin in
	// TestProcessPlayerQueue_LongStripsArgs0).
	runScriptFn func(sf *script.ScriptFile, self script.ActivePlayer, target any, trigger script.ServerTriggerType, protect bool, intArgs []int, stringArgs []string)

	// tickBodyFn is the per-tick body seam (SEC1 test hook); defaults to
	// s.tickOnce.
	tickBodyFn func()

	// relayActionQueue carries closures enqueued by WorldStateOps
	// methods (the impl of which lives on *Server, world_state_ops.go).
	// Drained at the top of the tick loop body so all field mutations
	// run on the tick goroutine — preserves single-writer semantics
	// on Player state. Buffer 64; drop-newest on full per
	// NAI-S5A-D-WORLDEVENTS-DROP-ON-FULL posture (slice 5b adopts the
	// same posture client-side).
	relayActionQueue chan func()

	// removalQueue/removalMu back enqueueRemoval/drainRemovals: an
	// unbounded, guaranteed-delivery queue for lifecycle-critical
	// closures (player removal on disconnect). Unlike
	// relayActionQueue this never drops — a dropped removal ghosts a
	// player in-world for the 100-tick no-response timeout while the
	// tick keeps writing into a dead connection's buffers (arch-28.4a).
	removalQueue []func()
	removalMu    sync.Mutex

	// cycleStats/lastCycleStats mirror TS World.cycleStats /
	// lastCycleStats (Uint16Array(12), World.ts — both pins; the surface
	// is new to goscape at rev-244 B4, closing a pre-existing 225-era
	// gap). Tick-goroutine-owned; uint16 wrap is TS-faithful.
	// worldStats.go defines the stat constants and the three helpers
	// (addCycleTime, resetCycleTimes, snapshotCycleStats).
	cycleStats     [numWorldStats]uint16
	lastCycleStats [numWorldStats]uint16
}

// appendNewPlayer queues a player for registration on the next tick.
func (s *Server) appendNewPlayer(p *Player) {
	s.playersMu.Lock()
	s.newPlayers = append(s.newPlayers, p)
	s.playersMu.Unlock()
}

func NewServer(cfg Config, loginClient LoginClient, friendsClient FriendsClient, logger *slog.Logger, tap tapper.Tapper) (*Server, error) {
	rsaKey := protocol.DefaultRSAKey
	if cfg.RSAPrivateKeyPath != "" {
		k, err := protocol.LoadRSAKeyPEM(cfg.RSAPrivateKeyPath)
		if err != nil {
			return nil, fmt.Errorf("failed to load RSA private key: %w", err)
		}
		rsaKey = k
	}

	handler := cfg.SignalHandler
	if handler == nil {
		handler = signals.NewHandler(logger)
	}

	s := &Server{
		cfg:           cfg,
		handler:       handler,
		loginClient:   loginClient,
		friendsClient: friendsClient,
		tap:           tap,
		quit:          make(chan struct{}),

		log:              logger.With("component", compServer),
		invs:             make(map[int]*inventory.Inventory),
		zoneMap:          zone.NewZoneMap(),
		zonesTracking:    map[*zone.Zone]struct{}{},
		locObjTracker:    newLocObjTracker(),
		rsbuf:            rsbuf.New(),
		shutdownTick:     -1,
		mapUpdateTick:    -1,
		tickRate:         defaultTickRate,
		gracefulExit:     make(chan struct{}),
		rebuildReq:       make(chan struct{}, 1),
		rebuildResult:    make(chan rebuildResult, 1),
		relayActionQueue: make(chan func(), 64),
		players:          newPlayerList(2048),
		// ready.go's boot grace is measured from here: module init, which
		// is ≈ process start and precedes the slow startingFn work (cache
		// load, Listen, WorldStartup) the grace is meant to cover.
		bootTime: time.Now(),
	}
	if err := s.initMetrics(cfg.Meter); err != nil {
		return nil, err
	}
	// pmCount inits to 1 per TS World.ts:167 ("can't be 0 as clients will
	// ignore the pm, their array is filled with 0 as default"). R4: atomic
	// field can't be initialized in a struct literal, so Store post-alloc.
	s.pmCount.Store(1)
	s.initChildLoggers(logger)
	s.rsaKey = rsaKey
	s.packFn = func(srcDir, outDir, dataPackDir, rawDir string) (packall.Result, error) {
		return packall.Build(srcDir, outDir, dataPackDir, rawDir, cfg.packVerify())
	}
	s.reloadFn = s.reload
	s.watchSessionFn = s.runWatchSession
	s.runScriptFn = s.runScript
	s.tickBodyFn = s.tickOnce
	// Arc 18 R3 — bridges parent context; canceled by Shutdown so
	// in-flight fire-and-forget gRPC calls observe shutdown promptly.
	s.bridgesCtx, s.bridgesCancel = context.WithCancel(context.Background())
	// arch-28.5: default retry pause for sendPlayerLogoutWithRetry; tests
	// override to keep retry loops fast.
	s.logoutSaveRetryDelay = 2 * time.Second
	// arch-29.3: default retry pause for retryBridgeRegistration; tests
	// override to keep retry loops fast.
	s.bridgeRetryDelay = 5 * time.Second
	s.initLoginGate(loginClient)
	// arch-29.13: construct the dispatcher itself here (mirrors every
	// other bridge field); its worker goroutine must NOT start yet — see
	// the field doc comment — so this stays a plain allocation, no
	// goroutine spawn, safe during NewServer/module-init.
	s.friendsMutationDispatcher = newFriendsMutationDispatcher(logger.With("component", compFriends))
	s.friendsBridge = defaultFriendsBridge(friendsClient, int32(cfg.NodeID), cfg.NodeProfile, s.friendsMutationDispatcher, logger.With("component", compFriends))
	s.friendsDispatcher = newEmitFriendsDispatcher(s, logger.With("component", compFriends))
	s.friendsAdminBridge = defaultFriendsAdminBridge(friendsClient, cfg.NodeProfile, logger.With("component", compFriends))
	// Slice 5b: production dispatcher composes the slice-5a slog
	// dispatcher with WorldStateOps so each RELAY_* event both logs
	// AND applies its world-state effect.
	innerSlog := newSlogWorldEventsDispatcher(logger.With("component", compFriends))
	s.worldEventsDispatcher = newActionWorldEventsDispatcher(innerSlog, s)
	// arch-29.8: the world-events subscriber goroutine (talks to friends over
	// the bridge client) is spawned by startWorldEventsSubscriber, called from
	// world.go's startingBody — NOT here. Construction must not spawn
	// goroutines that call out to a peer server before that peer is
	// guaranteed to be up; the module DAG only guarantees friends is Running
	// by the time world's OWN starting phase runs (World: {Common, Login,
	// Friends} in cmd/goscape/app/modules.go), not by the time NewServer
	// (called from world.New, which runs during world's module initFn,
	// before any service reaches Running) returns.
	s.loginBridgeMod = defaultLoginBridgeMod(loginClient, s.bridgesCtx, logger.With("component", compLogin))
	s.loggerBridge = NewSlogLoggerBridge(logger, s.cfg.NodeID, s.cfg.NodeProfile)
	s.feedReports = newFeedReports(loginClient, int32(cfg.NodeID), cfg.NodeProfile, logger.With("component", compLogin))
	s.experienceReports = newExperienceReports(loginClient, int32(cfg.NodeID), cfg.NodeProfile, logger.With("component", compLogin))
	s.locOps = &serverLocOps{s: s}
	s.tcpWg.Add(1)

	locTypes, err := objtype.LoadLocTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load loc types: %w", err)
	}
	s.locTypes = locTypes

	params, err := objtype.LoadParams(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load params: %w", err)
	}
	objTypes, err := objtype.LoadObjTypes(cfg.CachePath, params, cfg.NodeMembers)
	if err != nil {
		return nil, fmt.Errorf("load obj types: %w", err)
	}

	gm := gamemap.New(logger)
	gm.SetLocTypes(locTypes)
	gm.SetMembers(cfg.NodeMembers)
	gm.SetObjTypes(objTypes)
	if err := gm.Init(cfg.CachePath); err != nil {
		return nil, fmt.Errorf("failed to load game map: %w", err)
	}
	s.gamemap = gm

	invTypes, err := objtype.LoadInvTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load inv types: %w", err)
	}

	dbTableTypes, err := objtype.LoadDbTableTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load dbtable types: %w", err)
	}

	dbRowTypes, err := objtype.LoadDbRowTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load dbrow types: %w", err)
	}
	s.paramTypes = params
	s.objTypes = objTypes
	s.invTypes = invTypes
	s.dbTableTypes = dbTableTypes
	s.dbRowTypes = dbRowTypes
	s.dbTableIndex = objtype.BuildDbTableIndex(dbTableTypes, dbRowTypes)

	varpTypes, err := objtype.LoadVarpTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load varp types: %w", err)
	}
	// TS World load order puts VarBitType right after VarPlayerType
	// (World.ts:236). Empty registry (not an error) when the cache
	// predates 254 and has no server/varbit.dat — see LoadVarBitTypes.
	varbitTypes, err := objtype.LoadVarBitTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load varbit types: %w", err)
	}
	varsTypes, err := objtype.LoadVarsTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load vars types: %w", err)
	}
	varnTypes, err := objtype.LoadVarnTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load varn types: %w", err)
	}
	s.varpTypes = varpTypes
	s.varbitTypes = varbitTypes
	s.varsTypes = varsTypes
	s.varnTypes = varnTypes
	s.vars = make([]int32, len(varsTypes.Configs))
	s.varsStrings = make([]string, len(varsTypes.Configs))
	s.worldVars = worldVarsView{s: s}

	enumTypes, err := objtype.LoadEnumTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load enum types: %w", err)
	}
	structTypes, err := objtype.LoadStructTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load struct types: %w", err)
	}
	s.enumTypes = enumTypes
	s.structTypes = structTypes
	s.configsView = serverConfigsView{s: s}
	s.invLookup = invLookupView{s: s}
	s.npcLookup = serverNpcLookup{s: s}

	npcTypes, err := objtype.LoadNPCTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load npc types: %w", err)
	}
	s.npcTypes = npcTypes

	huntTypes, err := objtype.LoadHuntTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load hunt types: %w", err)
	}
	s.huntTypes = huntTypes

	idkTypes, err := objtype.LoadIdkTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load idk types: %w", err)
	}
	s.idkTypes = idkTypes

	mesanimTypes, err := objtype.LoadMesanimTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load mesanim types: %w", err)
	}
	s.mesanimTypes = mesanimTypes

	fontTypes, err := fonttype.Load(cfg.CachePath)
	if err != nil {
		// Title file is optional in test fixtures; treat NotFound as
		// empty registry but propagate any other error.
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("load font types: %w", err)
		}
		s.log.Warn("client/title font cache unavailable; font split disabled", "err", err)
		fontTypes = nil
	}
	s.fontTypes = fontTypes

	animFrames, err := objtype.LoadAnimFrames(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load anim frames: %w", err)
	}

	seqTypes, err := objtype.LoadSeqTypes(cfg.CachePath, animFrames)
	if err != nil {
		return nil, fmt.Errorf("load seq types: %w", err)
	}
	s.seqTypes = seqTypes

	spotanimTypes, err := objtype.LoadSpotanimTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load spotanim types: %w", err)
	}
	s.spotanimTypes = spotanimTypes

	categoryTypes, err := objtype.LoadCategoryTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load category types: %w", err)
	}
	s.categoryTypes = categoryTypes

	componentTypes, err := objtype.LoadComponentTypes(cfg.CachePath)
	if err != nil {
		return nil, fmt.Errorf("load component types: %w", err)
	}
	s.componentTypes = componentTypes

	// Load word-encoding filter from the raw jagfile. Rev-244: TS dropped the
	// existence check and hardcoded "data/raw/wordenc" — missing file is now a
	// fatal boot error. TS ref: Engine-TS/src/cache/wordenc/WordEnc.ts:35-37.
	// cfg.WordEncPath defaults to that same literal, resolved against the
	// process working directory as before; embedders may override it.
	s.wordenc, err = encfilter.Load(cfg.WordEncPath)
	if err != nil {
		return nil, fmt.Errorf("load wordenc: %w", err)
	}

	s.scriptProvider = script.NewProvider(s.log)
	// Scripts (World.reload -> ScriptProvider.load, World.ts:272-285 and
	// ScriptProvider.ts:35-91 @1d25566c):
	//   - an empty script.dat / script.idx, or scripts from another compiler
	//     version, stop the reference at start-up (printFatalError exits),
	//     and stop goscape too;
	//   - one script that does not decode costs the whole pack: the reference
	//     says "There was an issue while reloading scripts." and runs with NO
	//     scripts, and so does goscape;
	//   - DEVIATION (crash): a missing file, or a pack whose framing is
	//     truncated, kills the reference with an uncaught exception; goscape
	//     starts, without scripts, and says so.
	if count, err := s.scriptProvider.Load(filepath.Join(cfg.CachePath, "server")); err != nil {
		if errors.Is(err, script.ErrNoServerCache) || errors.Is(err, script.ErrCompilerVersion) {
			return nil, fmt.Errorf("load scripts: %w", err)
		}
		s.log.Warn("There was an issue while reloading scripts; no script will run", "err", err)
		s.scriptProvider = nil
	} else {
		s.log.Info("script provider loaded", "count", count)
	}

	// A10 @2e3bcf43: the 244-era midiPack name→id registry load that lived
	// here is gone — TS deleted the runtime PackFile lookup; song/jingle
	// names resolve to ids at COMPILE time (tools/pack/Compiler.ts:199)
	// and playSong/playJingle are id-based. The runtime Midi length cache
	// loads below, next to the OnDemand FileStream it reads from.

	s.spawnStaticNpcs()
	s.populateStaticLocsIntoZones()
	s.populateStaticObjsIntoZones()

	// Build the initial concurrent-reader snapshot now that all type-config
	// fields have been populated. DEVIATION-NAI-C-CONFIGS-ATOMIC-SWAP.
	s.storeConfigsSnapshot()

	// OnDemand cache (OnDemand.ts:12: new FileStream('data/pack')).
	// createNew=false, readOnly=true — we only serve reads; the packer
	// owns writes. New() creates empty cache files if they are absent
	// (MkdirAll + WriteFile on first open), which is acceptable: every
	// request will be rejected with a size=0 frame until a real pack
	// populates the files (B6-deferred-cache posture).
	odFS, err := filestream.New(cfg.CachePath, false, true)
	if err != nil {
		return nil, fmt.Errorf("failed to open ondemand cache at %s: %w", cfg.CachePath, err)
	}
	s.onDemand = newOnDemand(odFS)

	// A10: load the MIDI length cache from the same client-cache
	// FileStream (TS Midi.load reads OnDemand.cache archive 3; called
	// from World.start at World.ts:296 @2e3bcf43, before reload()).
	// Boot-time single-threaded read — the onDemand cacheMu concurrency
	// guard is not yet needed. Degrades to an all-zero cache when the
	// pack hasn't populated archive 3 ("No MIDI data in cache." warning,
	// TS Midi.ts:266).
	s.midi = midi.Load(odFS, func(format string, args ...any) {
		s.log.Warn(fmt.Sprintf(format, args...))
	})

	return s, nil
}

// Listen binds the TCP listener. arch-29.8: moved out of NewServer —
// construction must not acquire real resources (a bound socket outlives
// this call and must be torn down on any later init failure); acquisition
// belongs to the service's starting phase (world.go's startingBody), which
// runs after the module manager has committed to starting this module.
// Must be called before Run/serveTCP; both assume s.tcpListener is non-nil.
func (s *Server) Listen() error {
	if s.cfg.Listener != nil {
		s.log.Info("tcp server listening", "addr", s.cfg.Listener.Addr())
		s.logDeveloperLogins(s.cfg.Listener.Addr())
		s.tcpListener = s.cfg.Listener
		return nil
	}
	tcpListener, err := net.Listen(s.cfg.TCPListenNetwork, net.JoinHostPort(s.cfg.TCPListenAddress, strconv.Itoa(s.cfg.TCPListenPort)))
	if err != nil {
		return fmt.Errorf("failed to create tcp listener: %w", err)
	}
	s.log.Info("tcp server listening", "addr", tcpListener.Addr())
	s.logDeveloperLogins(tcpListener.Addr())
	s.tcpListener = tcpListener
	return nil
}

// logDeveloperLogins says at startup what world.node_production: false means
// for the people who can log in: all of them get staff level 4, the developer
// commands included (server_login.go). That is TS's
// default and what a local world wants, so it is a warning only where the
// world listens on an address other machines can reach. An embedder's own
// listener that is not TCP (an in-memory one) reaches nobody else.
func (s *Server) logDeveloperLogins(addr net.Addr) {
	if s.cfg.NodeProduction {
		return
	}
	if a, ok := addr.(*net.TCPAddr); ok && !a.IP.IsLoopback() {
		s.log.Warn("EVERY PLAYER WHO LOGS IN GETS STAFF LEVEL 4, the developer commands included, because world.node_production is false. Set it to true on a world other people can reach.",
			"addr", addr)
		return
	}
	s.log.Info("development mode: every login gets staff level 4 (world.node_production is false)")
}

// startWorldEventsSubscriber spawns the friends-bridge world-events
// subscriber goroutine. arch-29.8: moved out of NewServer — construction
// must not spawn a goroutine that talks to a peer server (friends) before
// that peer is guaranteed to be running. Called from world.go's
// startingBody, which runs after friends has reached Running per the
// module DAG (World depends on {Common, Login, Friends} in
// cmd/goscape/app/modules.go).
func (s *Server) startWorldEventsSubscriber() {
	if s.friendsClient == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.worldEventsCancel = cancel
	sub := newWorldEventsSubscriber(s.friendsClient, int32(s.cfg.NodeID), s.cfg.NodeProfile, s.worldEventsDispatcher, s.logFriends)
	go sub.run(ctx)
}

// shouldSpawnNpc gates a boot-time NPC spawn against the world's members
// flag, mirroring TS GameMap.loadNpcs (GameMap.ts:132 at pin 9aadcec4): a
// members-only NpcType (npcType.members == true) spawns only on a members
// world (this.members == true). The TS expression
// `(npcType.members && this.members) || !npcType.members` reduces to:
// skip iff npcType is members-only AND world is F2P.
//
// At the 254 pin (GameMap.ts:132-136 @2e3bcf43) the members gate wraps
// Npc construction, so getNextNid() is only consumed for NPCs that pass.
// goscape's analog is spawnBootNpc (npc_registry.go [gamemap-2]) which
// calls shouldSpawnNpc BEFORE allocNpcSlot. shouldSpawnNpc itself is the
// gate predicate.
//
// The tile F2P gate (GameMap.ts:122-124) is already enforced upstream in
// pkg/gamemap/load.go's loadNPCs and stays orthogonal to this gate.
// A nil typ is rejected by the spawn loop's bounds check before calling
// spawnBootNpc — see [gamemap-2] in npc_registry.go.
// [gamemap-1]
func shouldSpawnNpc(typ *objtype.NpcType, worldMembers bool) bool {
	if typ == nil {
		return false
	}
	if typ.Members && !worldMembers {
		return false
	}
	return true
}

// spawnStaticNpcs puts the npcs of the map into the world, at boot.
func (s *Server) spawnStaticNpcs() {
	for _, spawn := range s.gamemap.NpcSpawns() {
		// Nil/bounds guard: invalid type IDs are rejected before nid
		// consumption (TS GameMap.ts:126-129 at 9aadcec4 — printFatalError
		// + continue fires before `new Npc`).
		typ := configOrNil(s.npcTypes.Configs, spawn.TypeID)
		if typ == nil {
			s.logInvalidSpawn("npc", spawn.TypeID, spawn.X, spawn.Z)
			continue
		}
		// 254 pin: spawnBootNpc gates on members BEFORE allocating a nid
		// (TS GameMap.ts:132-136 @2e3bcf43 — the Npc ctor moved inside the
		// members gate; the 244 nid-burn hoist is gone). [gamemap-2]
		_, err := s.spawnBootNpc(typ, spawn.TypeID, spawn.X, spawn.Z, spawn.Level, s.cfg.NodeMembers)
		if err != nil {
			s.log.Warn("npc registry full; dropping remaining spawns", "err", err)
			break
		}
	}
}

// populateStaticLocsIntoZones pushes each parsed static loc from the gamemap
// into its owning Zone via Zone.AddStaticLoc and writes the loc's collision
// into the FlagMap when its LocType has BlockWalk=true. Called once at
// server startup, adjacent to the NPC-spawn pass. Mirrors the runtime
// AddLoc collision-write path at world_zone.go:20-24, and faithful to TS
// GameMap.loadLocs (GameMap.ts:259-263: `if (type.blockwalk)
// changeLocCollision(...)` before `addStaticLoc(...)`). The boot-time path
// previously omitted the collision write, leaving zones whose only blockers
// are static locs (e.g., Lumbridge castle interior) unallocated and
// producing FlagNull tile reads in pathfinder BFS expansion (Hans waypoint_idx=-1
// in NAI-92 smoke).
func (s *Server) populateStaticLocsIntoZones() {
	for _, loc := range s.gamemap.StaticLocs() {
		s.placeStaticLoc(loc)
	}
}

// placeStaticLoc puts one loc of the map into the world.
func (s *Server) placeStaticLoc(loc *entitypkg.Loc) {
	lt := s.locTypeOrNil(loc.Type())
	// Collision is written REGARDLESS of active, gated only on blockwalk
	// (TS GameMap.ts:280-282 @dee467c8: `if (type.blockwalk)
	// changeLocCollision(...)`).
	if lt != nil && lt.BlockWalk {
		s.gamemap.ChangeLocCollision(loc.Shape(), loc.Angle(), lt.BlockRange,
			loc.Length, loc.Width, lt.Active, loc.X, loc.Z, loc.Level, true)
	}
	// rev-274 zone-registration gate (TS GameMap.ts:284-286 @dee467c8:
	// `if (type.active) { ...addStaticLoc(...) }`): a static loc is added
	// to its owning zone ONLY when its LocType is active. Inactive locs
	// still contribute collision (above) but are absent from the zone's
	// loc list, so they cannot be op'd/animated as scenery. When the
	// LocType registry is unloaded (lt == nil — the empty-cache test
	// fixture path; TS would printFatalError on a missing type), preserve
	// the prior permissive add since there is no active flag to consult.
	if lt == nil || lt.Active != 0 {
		z := s.zoneMap.Get(loc.Level, loc.X, loc.Z)
		z.AddStaticLoc(loc)
	}
}

// populateStaticObjsIntoZones constructs an *entity.Obj per parsed
// ObjSpawn and routes it to its owning Zone via Zone.AddStaticObj.
// Called once at server startup, adjacent to populateStaticLocsIntoZones.
// Mirrors TS GameMap.loadObjs's inline getZone().addStaticObj() call;
// goscape splits the parse (gamemap.loadObjs) from the zone-routing
// (here) because the zone registry lives on Server, not GameMap.
// NAI-151.
func (s *Server) populateStaticObjsIntoZones() {
	for _, spawn := range s.gamemap.ObjSpawns() {
		obj := entitypkg.NewObj(spawn.Level, spawn.X, spawn.Z,
			entitypkg.LifecycleRespawn, spawn.TypeID, spawn.Count)
		z := s.zoneMap.Get(spawn.Level, spawn.X, spawn.Z)
		z.AddStaticObj(obj)
	}
	s.log.Info("static objs loaded", "count", len(s.gamemap.ObjSpawns()))
}

// startBackgroundLoops registers and spawns the two long-lived loops that
// Shutdown waits on: the game tick (tickWg) and the OnDemand pump (odWg).
// Both stop on s.quit.
//
// Called from NewWorldService's startingBody, NOT from Run. Run cannot do it:
// world.go's startingFn spawns run() in a goroutine and returns immediately,
// so stoppingFn — and therefore Shutdown — can reach tickWg.Wait() before that
// goroutine has been scheduled as far as the .Go() calls here. Wait would then
// see a zero counter, return at once, and the loops would start AFTER Shutdown
// reported them finished, which is exactly what the tickWg doc comment above
// promises cannot happen (Arc 18 R2). The race detector reports it as a
// write/read race on tickWg.
//
// Registering in the starting phase closes that window: startingBody
// happens-before the service can be stopped. Same reasoning arch-29.8/29.13
// used to move Listen, startWorldEventsSubscriber and the friends-mutation
// dispatcher out of NewServer and into startingBody.
//
// A Server whose starting phase never ran has registered nothing, so
// Shutdown's Waits return immediately rather than wedging — which is what lets
// tests construct a bare Server and call Shutdown directly
// (conn_handler_test.go, server_shutdown_test.go).
func (s *Server) startBackgroundLoops() {
	s.tickWg.Go(func() {
		s.runTickLoop()
	})

	// rev-274 Task 22a: the OnDemand pump goroutine is started once when the
	// world is ready, alongside the tick loop. It blocks on a signal channel
	// (woken per enqueue) and drains the per-client round-robin — the 254 50ms
	// ticker is gone (TS OnDemandThread.ts @dee467c8). Stopped by s.quit.
	s.odWg.Go(func() {
		s.onDemand.run(s.quit)
	})
}

func (s *Server) Run() error {
	errChan := make(chan error, 1)

	// Wait for a signal
	go func() {
		s.handler.Loop()
		select {
		case errChan <- nil:
		default:
		}
	}()

	// TODO: WS support
	go func() {
		err := s.serveTCP()
		// net.ErrClosed from Accept only arises when Shutdown closes the
		// listener (never from a client-side close), so mapping it to nil is
		// the clean-shutdown path; the accept loop's <-s.quit guard corroborates.
		if errors.Is(err, net.ErrClosed) {
			err = nil
		}

		select {
		case errChan <- err:
		default:
		}
	}()

	select {
	case err := <-errChan:
		return err
	case <-s.gracefulExit:
		// processShutdown initiated graceful exit. Return nil; world.go
		// runFn checks s.shutdownGraceful to distinguish from
		// "unexpected" stop. NAI-182.
		return nil
	}
}

// Stop unblocks Run().
func (s *Server) Stop() {
	s.handler.Stop()
}

// Shutdown will block until the TCP listener has stopped accepting new clients and
// all handlers have returned.
func (s *Server) Shutdown() {
	if s.worldEventsCancel != nil {
		s.worldEventsCancel()
	}
	// NB: bridgesCancel is deliberately NOT called here. The save RPCs fired
	// by the tick's final save-all (and by a just-completed logout) are
	// parented to bridgesCtx; cancelling it now would abort them mid-flight
	// and lose the saves. It is cancelled at the end, after waitForSaveFlush.
	// Under admissionGateMu so both admission sites' quit-check/tcpWg.Add/
	// trackConn sequences (serveTCP's accept loop; HandleConn, see
	// conn_handler.go) are atomic with this close.
	s.admissionGateMu.Lock()
	close(s.quit)
	s.admissionGateMu.Unlock()
	s.log.Debug("closing tcp listener")
	// arch-29.8: nil-guarded — Listen() is now called from world.go's
	// startingBody, so a service that fails before reaching Listen() (or a
	// test-constructed Server that never bound) can still call Shutdown
	// without a nil-interface panic.
	if s.tcpListener != nil {
		s.tcpListener.Close()
	}
	// Close every accepted connection: read loops re-arm their deadlines
	// per read, so without this a connected client blocks tcpWg.Wait
	// indefinitely. Closing is safe concurrently with in-flight reads and
	// writes; each conn goroutine exits through its normal error path
	// (enqueueing its player's removal for the tick's final save-all).
	s.closeLiveConns()
	s.log.Debug("waiting for tcp connections to close")
	s.tcpWg.Wait()
	s.log.Debug("all tcp connections closed")
	// Arc 18 R2 — wait for the tick goroutine to observe s.quit and exit
	// before returning from Shutdown. Without this, tick-phase code could
	// still be running (touching s.sessionLogs / s.players / etc.)
	// after Shutdown returned. The tickWg is no-op for graceful-exit
	// paths (processShutdown returns from runTickLoop without taking the
	// quit branch, but Done still fires via the defer).
	s.tickWg.Wait()
	s.log.Debug("tick goroutine exited")

	// Wait for the OnDemand run goroutine to exit. It observes the same
	// s.quit channel as the tick loop, so it will exit promptly.
	s.odWg.Wait()
	s.log.Debug("ondemand goroutine exited")

	// The tick's final save-all (saveAllOnShutdown) and any just-fired logout
	// save are in-flight save RPCs parented to bridgesCtx. Wait (bounded) for
	// them to flush, THEN cancel bridgesCtx — cancelling earlier would abort
	// the saves and lose recent progress.
	s.log.Debug("waiting for player saves to flush")
	s.waitForSaveFlush()
	if s.bridgesCancel != nil {
		s.bridgesCancel()
	}
	// arch-29.3 fix wave: join the registration retriers (retryBridgeRegistration)
	// so Shutdown never returns with live goroutines.
	s.bridgeWg.Wait()
	s.log.Debug("player saves flushed")
}

var errWorldFull = errors.New("world full")

// logoutSaveAttempts bounds sendPlayerLogoutWithRetry's retry loop
// (arch-28.5): TS's login "server" is an in-process worker whose message
// queue survives with the process, so a momentary outage never lost a
// save; the gRPC split introduced a loss window (last-autosave rollback,
// up to ~15 min) that a couple of retries close for restart-blip outages.
// Retries abort early once bridgesCtx is cancelled (shutdown's
// waitForSaveFlush stays bounded).
const logoutSaveAttempts = 3

// playerSaveFlushTimeout bounds how long Shutdown waits for in-flight save
// RPCs to flush before cancelling bridgesCtx — long enough for one bridge
// call (bridgeCallTimeout) plus margin, but bounded so a hung login server
// cannot wedge shutdown indefinitely.
const playerSaveFlushTimeout = bridgeCallTimeout + 2*time.Second

// PlayerSaveRate is the autosave cadence in ticks. 1500 ticks at ~600ms
// ≈ 15 minutes. Mirrors TS World.PLAYER_SAVERATE.
const PlayerSaveRate = 1500

const expectedRevision = revision.Expected
