package world

import (
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/goscape/goscape-services/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/script"
)

// metricsFixture is a worldMetrics recording into a reader the test can
// collect from.
type metricsFixture struct {
	m      *worldMetrics
	reader *sdkmetric.ManualReader
}

func newMetricsFixture(t *testing.T) *metricsFixture {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(t.Context()) })
	m, err := newWorldMetrics(mp.Meter("test"))
	if err != nil {
		t.Fatalf("newWorldMetrics: %v", err)
	}
	return &metricsFixture{m: m, reader: reader}
}

// collect returns every metric recorded so far, by name.
func (f *metricsFixture) collect(t *testing.T) map[string]metricdata.Metrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := f.reader.Collect(t.Context(), &rm); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func attrIs(set attribute.Set, key, want string) bool {
	if key == "" {
		return set.Len() == 0
	}
	v, ok := set.Value(attribute.Key(key))
	return ok && v.AsString() == want
}

// gauge is the last value of an attribute-less gauge.
func gauge(t *testing.T, ms map[string]metricdata.Metrics, name string) int64 {
	t.Helper()
	g, ok := ms[name].Data.(metricdata.Gauge[int64])
	if !ok || len(g.DataPoints) != 1 {
		t.Fatalf("%s: want one gauge point, got %T %+v", name, ms[name].Data, ms[name].Data)
	}
	return g.DataPoints[0].Value
}

// hist is the count and sum of the histogram point whose key attribute is want.
func hist(t *testing.T, ms map[string]metricdata.Metrics, name, key, want string) (uint64, int64) {
	t.Helper()
	h, ok := ms[name].Data.(metricdata.Histogram[int64])
	if !ok {
		t.Fatalf("%s: want a histogram, got %T", name, ms[name].Data)
	}
	for _, dp := range h.DataPoints {
		if attrIs(dp.Attributes, key, want) {
			return dp.Count, dp.Sum
		}
	}
	return 0, 0
}

// sums is the value of every point of a counter, by its key attribute.
func sums(t *testing.T, ms map[string]metricdata.Metrics, name, key string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	if _, recorded := ms[name]; !recorded {
		return out
	}
	s, ok := ms[name].Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("%s: want a counter, got %T", name, ms[name].Data)
	}
	for _, dp := range s.DataPoints {
		v, _ := dp.Attributes.Value(attribute.Key(key))
		out[v.AsString()] = dp.Value
	}
	return out
}

// One cycle's statistics become the metrics TS pushes at the end of
// World.cycle (World.ts:476-493 @1d25566c): the two populations, the whole
// cycle, each phase, the two byte counts.
func TestWorldMetrics_RecordCycle(t *testing.T) {
	f := newMetricsFixture(t)
	var stats [numWorldStats]uint16
	for i := range stats {
		stats[i] = uint16(10 * (i + 1)) // cycle 10, world 20, ... bandwidth out 120
	}
	f.m.recordCycle(&stats, 7, 42)
	ms := f.collect(t)

	if got := gauge(t, ms, metricPlayers); got != 7 {
		t.Errorf("players = %d, want 7", got)
	}
	if got := gauge(t, ms, metricNpcs); got != 42 {
		t.Errorf("npcs = %d, want 42", got)
	}
	if n, sum := hist(t, ms, metricCycleDuration, "", ""); n != 1 || sum != int64(stats[statCycle]) {
		t.Errorf("cycle duration: count %d sum %d, want 1 and %d", n, sum, stats[statCycle])
	}
	wantPhases := map[string]int{
		"world": statWorld, "client_in": statClientIn, "npc": statNpc, "player": statPlayer,
		"logout": statLogout, "login": statLogin, "zone": statZone, "client_out": statClientOut,
		"cleanup": statCleanup,
	}
	if len(cyclePhases) != len(wantPhases) {
		t.Errorf("cyclePhases has %d entries, want %d", len(cyclePhases), len(wantPhases))
	}
	for phase, stat := range wantPhases {
		if n, sum := hist(t, ms, metricPhaseDuration, attrCyclePhase, phase); n != 1 || sum != int64(stats[stat]) {
			t.Errorf("phase %s: count %d sum %d, want 1 and %d", phase, n, sum, stats[stat])
		}
	}
	io := sums(t, ms, metricNetworkIO, attrIODirection)
	if io["receive"] != int64(stats[statBandwidthIn]) || io["transmit"] != int64(stats[statBandwidthOut]) {
		t.Errorf("network io = %v, want receive %d transmit %d", io, stats[statBandwidthIn], stats[statBandwidthOut])
	}

	// A second cycle: the gauges follow, the histograms and counters add up.
	f.m.recordCycle(&stats, 8, 40)
	ms = f.collect(t)
	if gauge(t, ms, metricPlayers) != 8 || gauge(t, ms, metricNpcs) != 40 {
		t.Errorf("gauges did not follow the second cycle")
	}
	if n, sum := hist(t, ms, metricPhaseDuration, attrCyclePhase, "npc"); n != 2 || sum != 2*int64(stats[statNpc]) {
		t.Errorf("npc phase after two cycles: count %d sum %d", n, sum)
	}
	if got := sums(t, ms, metricNetworkIO, attrIODirection)["transmit"]; got != 2*int64(stats[statBandwidthOut]) {
		t.Errorf("transmit after two cycles = %d", got)
	}
}

// Script costs are added up for a window and then reported: the most
// expensive scripts by name, the rest together, nothing lost.
func TestWorldMetrics_ScriptWindow(t *testing.T) {
	oldTicks, oldTop := scriptWindowTicks, scriptTopN
	scriptWindowTicks, scriptTopN = 2, 2
	t.Cleanup(func() { scriptWindowTicks, scriptTopN = oldTicks, oldTop })

	f := newMetricsFixture(t)
	a, b, c, d := &script.ScriptFile{Name: "[opnpc1,a]"}, &script.ScriptFile{Name: "[proc,b]"}, &script.ScriptFile{Name: "[proc,c]"}, &script.ScriptFile{Name: "[proc,d]"}
	// The same script after a content reload is another ScriptFile.
	aReloaded := &script.ScriptFile{Name: "[opnpc1,a]"}
	us := time.Microsecond
	f.m.recordScript(a, 200*us, 20)
	f.m.recordScript(a, 100*us, 10)
	f.m.recordScript(aReloaded, 10*us, 1)
	f.m.recordScript(b, 200*us, 5)
	f.m.recordScript(c, 100*us, 3)
	f.m.recordScript(d, 50*us, 2)
	f.m.recordScript(nil, 999*us, 999) // a state with no script: ignored

	var stats [numWorldStats]uint16
	f.m.recordCycle(&stats, 0, 0)
	if got := sums(t, f.collect(t), metricScriptDuration, attrScriptName); len(got) != 0 {
		t.Fatalf("script costs reported before the window ended: %v", got)
	}
	f.m.recordCycle(&stats, 0, 0)

	ms := f.collect(t)
	wantDuration := map[string]int64{"[opnpc1,a]": 310, "[proc,b]": 200, scriptOther: 150}
	wantOps := map[string]int64{"[opnpc1,a]": 31, "[proc,b]": 5, scriptOther: 5}
	wantRuns := map[string]int64{"[opnpc1,a]": 3, "[proc,b]": 1, scriptOther: 2}
	for name, want := range map[string]map[string]int64{metricScriptDuration: wantDuration, metricScriptOps: wantOps, metricScriptRuns: wantRuns} {
		got := sums(t, ms, name, attrScriptName)
		if len(got) != len(want) {
			t.Errorf("%s = %v, want %v", name, got, want)
			continue
		}
		for script, v := range want {
			if got[script] != v {
				t.Errorf("%s{%s} = %d, want %d (all: %v)", name, script, got[script], v, got)
			}
		}
	}

	// The next window starts empty: [proc,d] alone is now the most expensive.
	if len(f.m.scripts) != 0 || f.m.windowTicks != 0 {
		t.Fatalf("the window was not reset: %d scripts, %d ticks", len(f.m.scripts), f.m.windowTicks)
	}
	f.m.recordScript(d, 5*us, 1)
	f.m.recordCycle(&stats, 0, 0)
	f.m.recordCycle(&stats, 0, 0)
	got := sums(t, f.collect(t), metricScriptDuration, attrScriptName)
	if got["[proc,d]"] != 5 || got[scriptOther] != 150 || got["[opnpc1,a]"] != 310 {
		t.Errorf("after the second window: %v", got)
	}
}

// A run is charged to the script the state was started on, not to the proc
// it is inside when resumed.
func TestScriptRoot(t *testing.T) {
	root, proc := &script.ScriptFile{Name: "[opnpc1,man]"}, &script.ScriptFile{Name: "[proc,helper]"}
	fresh := &script.ScriptState{Script: root}
	if got := scriptRoot(fresh); got != root {
		t.Errorf("fresh state: root = %v", got)
	}
	inProc := &script.ScriptState{Script: proc, Frames: []script.Frame{{Script: root}}, FrameSP: 1}
	if got := scriptRoot(inProc); got != root {
		t.Errorf("state inside a proc: root = %v, want the script it was started on", got)
	}
}

// executeScript adds every run to the window when metrics are on — a run
// that fails included — and the world works the same with them off.
func TestExecuteScript_RecordsScriptCost(t *testing.T) {
	s := newTestServer(t)
	f := newMetricsFixture(t)
	s.metrics = f.m
	p, _ := newTestPlayer(t)
	p.client.server = s

	ok := &script.ScriptFile{
		Name:        "[proc,fine]",
		Opcodes:     []script.Opcode{script.OpReturn},
		IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
	}
	s.runScript(ok, p, nil, script.TriggerProc, true, nil, nil)
	s.runScript(ok, p, nil, script.TriggerProc, true, nil, nil)
	got := f.m.scripts[ok]
	if got == nil || got.runs != 2 || got.ops != 2 {
		t.Fatalf("[proc,fine] after two runs = %+v, want 2 runs and 2 instructions", got)
	}

	// A script whose only instruction is one the engine does not know throws.
	bad := &script.ScriptFile{
		Name:        "[proc,broken]",
		Opcodes:     []script.Opcode{script.Opcode(65000)},
		IntOperands: []int32{0}, StringOperands: []string{""}, InstructionCount: 1,
	}
	if err := s.executeScript(&script.ScriptState{Script: bad}, nil); err == nil {
		t.Fatal("the broken script ran without an error; the test needs one that throws")
	}
	if got := f.m.scripts[bad]; got == nil || got.runs != 1 {
		t.Errorf("[proc,broken] = %+v, want its one failed run counted", got)
	}

	// Off: nothing is measured and nothing breaks.
	s.metrics = nil
	s.runScript(ok, p, nil, script.TriggerProc, true, nil, nil)
	if f.m.scripts[ok].runs != 2 {
		t.Errorf("a run was recorded with metrics off")
	}
}

// The world times the login server's answer to a player login, as TS's login
// worker does (LoginThread.ts:45-47), whether it answers or fails.
func TestCallPlayerLoginRPC_RecordsLoginDuration(t *testing.T) {
	fake := newFakeLoginClient()
	fake.playerLoginResp = &loginpb.PlayerLoginResponse{Result: loginpb.LoginResult_LOGIN_RESULT_OK}
	c, _ := newClientWithFakeLoginServer(t, fake)
	f := newMetricsFixture(t)
	c.server.metrics = f.m

	if _, err := c.callPlayerLoginRPC(sampleLoginReq(t, c), "test"); err != nil {
		t.Fatalf("callPlayerLoginRPC: %v", err)
	}
	if n, _ := hist(t, f.collect(t), metricLoginDuration, "", ""); n != 1 {
		t.Fatalf("login duration count = %d after one login, want 1", n)
	}

	fake.playerLoginErr = errors.New("login server down")
	if _, err := c.callPlayerLoginRPC(sampleLoginReq(t, c), "test"); err == nil {
		t.Fatal("want the RPC error back")
	}
	if n, _ := hist(t, f.collect(t), metricLoginDuration, "", ""); n != 2 {
		t.Errorf("login duration count = %d after a failed login, want 2", n)
	}

	f.m.recordLogin(250 * time.Millisecond)
	if n, sum := hist(t, f.collect(t), metricLoginDuration, "", ""); n != 3 || sum < 250 {
		t.Errorf("after a 250 ms login: count %d sum %d", n, sum)
	}
}

// A world that was handed no meter has no metrics; one that was has.
func TestInitMetrics_NeedsAMeter(t *testing.T) {
	s := newTestServer(t)
	if err := s.initMetrics(nil); err != nil || s.metrics != nil {
		t.Fatalf("no meter: err %v, metrics %v; want neither", err, s.metrics)
	}
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(sdkmetric.NewManualReader()))
	t.Cleanup(func() { _ = mp.Shutdown(t.Context()) })
	if err := s.initMetrics(mp.Meter("test")); err != nil || s.metrics == nil {
		t.Fatalf("with a meter: err %v, metrics %v", err, s.metrics)
	}
}

// The tick loop records every cycle it finishes: the place TS pushes its
// stats from (World.ts:476-493).
func TestTickLoop_RecordsEachCycle(t *testing.T) {
	s := newTestServer(t)
	f := newMetricsFixture(t)
	s.metrics = f.m
	clock := &testStepClock{step: make(chan struct{}), ran: make(chan int)}
	s.cfg.TickClock = clock
	s.tickBodyFn = func() {
		s.cycleStats[statNpc] = 33
		s.cycleStats[statBandwidthOut] = 500
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runTickLoopWithRate(time.Millisecond)
	}()
	for range 3 {
		clock.step <- struct{}{}
		select {
		case <-clock.ran:
		case <-time.After(5 * time.Second):
			t.Fatal("a tick did not run after a step")
		}
	}
	close(s.quit)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("tick loop did not stop")
	}

	ms := f.collect(t)
	if n, _ := hist(t, ms, metricCycleDuration, "", ""); n != 3 {
		t.Errorf("cycle duration count = %d after 3 ticks, want 3", n)
	}
	if n, sum := hist(t, ms, metricPhaseDuration, attrCyclePhase, "npc"); n != 3 || sum != 99 {
		t.Errorf("npc phase: count %d sum %d, want 3 and 99", n, sum)
	}
	if got := sums(t, ms, metricNetworkIO, attrIODirection)["transmit"]; got != 1500 {
		t.Errorf("transmit = %d, want 1500", got)
	}
	if got := gauge(t, ms, metricPlayers); got != 0 {
		t.Errorf("players = %d on an empty world", got)
	}
}
