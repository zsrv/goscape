package world

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/zsrv/goscape/pkg/script"
)

// The world's metrics. The first group is Engine-TS's own set
// (src/server/Metrics.ts and src/server/login/LoginMetrics.ts @2e3bcf43),
// which TS serves from /prometheus through prom-client; goscape records the
// same numbers through the OpenTelemetry meter the telemetry module installs,
// under OpenTelemetry-style names:
//
//	TS (prom-client)                      goscape (OpenTelemetry)
//	lostcity_active_players               goscape.world.players
//	lostcity_active_npcs                  goscape.world.npcs
//	lostcity_cycle_ms                     goscape.world.cycle.duration
//	lostcity_cycle_world_ms               goscape.world.cycle.phase.duration{phase=world}
//	lostcity_cycle_client_in_ms           ...{phase=client_in}
//	lostcity_cycle_client_out_ms          ...{phase=client_out}
//	lostcity_cycle_npc_ms                 ...{phase=npc}
//	lostcity_cycle_player_ms              ...{phase=player}
//	lostcity_cycle_zone_ms                ...{phase=zone}
//	lostcity_cycle_login_ms               ...{phase=login}
//	lostcity_cycle_logout_ms              ...{phase=logout}
//	lostcity_cycle_bandwidth_in_bytes     goscape.world.network.io{direction=receive}
//	lostcity_cycle_bandwidth_out_bytes    goscape.world.network.io{direction=transmit}
//	lostcity_login_attempts               the count of goscape.world.login.duration
//	lostcity_login_time_ms                goscape.world.login.duration
//
// The values are the ones TS observes: World.cycleStats at the end of the
// cycle (World.ts:474-491), in whole milliseconds. That includes what TS's
// numbers inherit from cycleStats being a Uint16Array: the two byte counts
// are the cycle's total modulo 65536. One phase is added that TS measures
// and does not export, cleanup.
//
// TS records them only when Environment.node.production is set. goscape
// records them whenever the telemetry module is on, which is the switch that
// decides whether they go anywhere.
//
// The second group has no TS counterpart: what the scripts cost
// (goscape.world.script.*, see recordScript).
const (
	metricPlayers        = "goscape.world.players"
	metricNpcs           = "goscape.world.npcs"
	metricCycleDuration  = "goscape.world.cycle.duration"
	metricPhaseDuration  = "goscape.world.cycle.phase.duration"
	metricNetworkIO      = "goscape.world.network.io"
	metricLoginDuration  = "goscape.world.login.duration"
	metricScriptDuration = "goscape.world.script.duration"
	metricScriptOps      = "goscape.world.script.instructions"
	metricScriptRuns     = "goscape.world.script.runs"

	attrCyclePhase  = "goscape.world.cycle.phase"
	attrIODirection = "network.io.direction"
	attrScriptName  = "goscape.script.name"

	// scriptOther is the goscape.script.name of everything outside a
	// window's most expensive scripts.
	scriptOther = "(other)"
)

// cyclePhases are the timed sections of a cycle, by their cycleStats index.
var cyclePhases = [...]struct {
	stat int
	name string
}{
	{statWorld, "world"},
	{statClientIn, "client_in"},
	{statNpc, "npc"},
	{statPlayer, "player"},
	{statLogout, "logout"},
	{statLogin, "login"},
	{statZone, "zone"},
	{statClientOut, "client_out"},
	{statCleanup, "cleanup"},
}

// scriptWindowTicks and scriptTopN bound what the script metrics cost the
// metrics backend. A world has thousands of scripts, and a series per script
// name would be thousands of series per world. Instead the cost of every run
// is added up in memory for scriptWindowTicks cycles (a minute at the normal
// rate), and then only the scriptTopN scripts that took the most time in
// that window are reported under their own name. The rest are reported
// together as "(other)", so the totals stay exact. Variables for the tests.
var (
	scriptWindowTicks = 100
	scriptTopN        = 20
)

// scriptCost is what one script cost over the current window.
type scriptCost struct {
	runs    int64
	ops     int64
	elapsed time.Duration
}

// worldMetrics is the world's instruments. A nil *worldMetrics means the
// world records nothing (telemetry off); every call site checks for it.
type worldMetrics struct {
	players metric.Int64Gauge
	npcs    metric.Int64Gauge
	cycle   metric.Int64Histogram
	phase   metric.Int64Histogram
	io      metric.Int64Counter
	login   metric.Int64Histogram

	scriptDuration metric.Int64Counter
	scriptOps      metric.Int64Counter
	scriptRuns     metric.Int64Counter

	phaseOpts  [numWorldStats]metric.MeasurementOption
	ioReceive  metric.MeasurementOption
	ioTransmit metric.MeasurementOption

	// scripts and windowTicks are touched on the tick goroutine only:
	// scripts run there, and so does recordCycle.
	scripts     map[*script.ScriptFile]*scriptCost
	windowTicks int
}

func newWorldMetrics(meter metric.Meter) (*worldMetrics, error) {
	m := &worldMetrics{scripts: map[*script.ScriptFile]*scriptCost{}}
	var err error
	fail := func(name string, err error) (*worldMetrics, error) {
		return nil, fmt.Errorf("world metrics: %s: %w", name, err)
	}

	if m.players, err = meter.Int64Gauge(metricPlayers,
		metric.WithDescription("Players in the world."),
		metric.WithUnit("{player}")); err != nil {
		return fail(metricPlayers, err)
	}
	if m.npcs, err = meter.Int64Gauge(metricNpcs,
		metric.WithDescription("NPCs in the world."),
		metric.WithUnit("{npc}")); err != nil {
		return fail(metricNpcs, err)
	}
	// Bucket boundaries are TS's (Metrics.ts). The phases share one
	// instrument, so its boundaries are the union of the three sets TS uses
	// for them.
	if m.cycle, err = meter.Int64Histogram(metricCycleDuration,
		metric.WithDescription("Time one world cycle (tick) took to process."),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(10, 20, 30, 50, 80, 100, 150, 200, 250, 300, 400, 450, 550, 600, 800, 1000)); err != nil {
		return fail(metricCycleDuration, err)
	}
	if m.phase, err = meter.Int64Histogram(metricPhaseDuration,
		metric.WithDescription("Time one phase of a world cycle took."),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(10, 20, 30, 40, 50, 100, 200, 300, 400)); err != nil {
		return fail(metricPhaseDuration, err)
	}
	if m.io, err = meter.Int64Counter(metricNetworkIO,
		metric.WithDescription("Bytes exchanged with game clients, as the world's cycle statistics count them (each cycle's total modulo 65536)."),
		metric.WithUnit("By")); err != nil {
		return fail(metricNetworkIO, err)
	}
	if m.login, err = meter.Int64Histogram(metricLoginDuration,
		metric.WithDescription("Time the login server took to answer a player login."),
		metric.WithUnit("ms"),
		metric.WithExplicitBucketBoundaries(100, 250, 500, 1000, 2500, 5000)); err != nil {
		return fail(metricLoginDuration, err)
	}
	if m.scriptDuration, err = meter.Int64Counter(metricScriptDuration,
		metric.WithDescription("Time spent running scripts, by script for the most expensive ones."),
		metric.WithUnit("us")); err != nil {
		return fail(metricScriptDuration, err)
	}
	if m.scriptOps, err = meter.Int64Counter(metricScriptOps,
		metric.WithDescription("Script instructions executed, by script for the most expensive ones."),
		metric.WithUnit("{instruction}")); err != nil {
		return fail(metricScriptOps, err)
	}
	if m.scriptRuns, err = meter.Int64Counter(metricScriptRuns,
		metric.WithDescription("Script runs (a start, or a resume after a pause), by script for the most expensive ones."),
		metric.WithUnit("{run}")); err != nil {
		return fail(metricScriptRuns, err)
	}

	for _, p := range cyclePhases {
		m.phaseOpts[p.stat] = metric.WithAttributeSet(attribute.NewSet(attribute.String(attrCyclePhase, p.name)))
	}
	m.ioReceive = metric.WithAttributeSet(attribute.NewSet(attribute.String(attrIODirection, "receive")))
	m.ioTransmit = metric.WithAttributeSet(attribute.NewSet(attribute.String(attrIODirection, "transmit")))
	return m, nil
}

// initMetrics gives the server its instruments when the app root handed the
// world a meter (Config.Meter), and leaves s.metrics nil when it did not.
func (s *Server) initMetrics(meter metric.Meter) error {
	if meter == nil {
		return nil
	}
	m, err := newWorldMetrics(meter)
	if err != nil {
		return err
	}
	s.metrics = m
	return nil
}

// recordCycle records one finished cycle from its statistics: the block TS
// World.cycle runs under "push stats to prometheus" (World.ts:474-491
// @2e3bcf43). Tick goroutine only.
func (m *worldMetrics) recordCycle(stats *[numWorldStats]uint16, players, npcs int) {
	ctx := context.Background()
	m.players.Record(ctx, int64(players))
	m.npcs.Record(ctx, int64(npcs))
	m.cycle.Record(ctx, int64(stats[statCycle]))
	for _, p := range cyclePhases {
		m.phase.Record(ctx, int64(stats[p.stat]), m.phaseOpts[p.stat])
	}
	m.io.Add(ctx, int64(stats[statBandwidthIn]), m.ioReceive)
	m.io.Add(ctx, int64(stats[statBandwidthOut]), m.ioTransmit)

	m.windowTicks++
	if m.windowTicks >= scriptWindowTicks {
		m.flushScripts(ctx)
	}
}

// recordLogin records how long the login server took over one player login,
// answered or failed: TS times `await client.playerLogin(...)` the same way
// (LoginThread.ts:45-47). Safe from any goroutine.
func (m *worldMetrics) recordLogin(elapsed time.Duration) {
	m.login.Record(context.Background(), elapsed.Milliseconds())
}

// recordScript adds one run of a script to the current window. root is the
// script the run belongs to (scriptRoot). Tick goroutine only.
func (m *worldMetrics) recordScript(root *script.ScriptFile, elapsed time.Duration, ops int) {
	if root == nil {
		return
	}
	c := m.scripts[root]
	if c == nil {
		c = &scriptCost{}
		m.scripts[root] = c
	}
	c.runs++
	c.ops += int64(ops)
	c.elapsed += elapsed
}

// flushScripts reports the window that just ended and starts the next.
func (m *worldMetrics) flushScripts(ctx context.Context) {
	type named struct {
		name string
		scriptCost
	}
	// By name: after a content reload the same script is a new ScriptFile.
	byName := make(map[string]*scriptCost, len(m.scripts))
	for sf, c := range m.scripts {
		if n := byName[sf.Name]; n != nil {
			n.runs, n.ops, n.elapsed = n.runs+c.runs, n.ops+c.ops, n.elapsed+c.elapsed
		} else {
			byName[sf.Name] = &scriptCost{runs: c.runs, ops: c.ops, elapsed: c.elapsed}
		}
	}
	costs := make([]named, 0, len(byName))
	for name, c := range byName {
		costs = append(costs, named{name, *c})
	}
	// Most time first; the name settles ties so the choice is repeatable.
	slices.SortFunc(costs, func(a, b named) int {
		return cmp.Or(cmp.Compare(b.elapsed, a.elapsed), cmp.Compare(a.name, b.name))
	})

	report := func(name string, c scriptCost) {
		opt := metric.WithAttributeSet(attribute.NewSet(attribute.String(attrScriptName, name)))
		m.scriptDuration.Add(ctx, c.elapsed.Microseconds(), opt)
		m.scriptOps.Add(ctx, c.ops, opt)
		m.scriptRuns.Add(ctx, c.runs, opt)
	}
	var other scriptCost
	for i, c := range costs {
		if i < scriptTopN {
			report(c.name, c.scriptCost)
			continue
		}
		other.runs, other.ops, other.elapsed = other.runs+c.runs, other.ops+c.ops, other.elapsed+c.elapsed
	}
	if other.runs > 0 {
		report(scriptOther, other)
	}

	clear(m.scripts)
	m.windowTicks = 0
}

// scriptRoot is the script a run is charged to: the one the state was
// started on — a trigger, a queued label — and not a proc it happens to be
// inside when it is resumed. Read it before script.Execute: a JUMP replaces
// the frames.
func scriptRoot(state *script.ScriptState) *script.ScriptFile {
	if state.FrameSP > 0 {
		return state.Frames[0].Script
	}
	return state.Script
}
