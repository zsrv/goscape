package app

import (
	"os"
	"strings"
	"testing"
)

// The world records its metrics (modules/world/metrics.go) only when it is
// handed a meter, and the app root hands it one exactly when the telemetry
// module is on. With that wiring gone the world would silently record
// nothing, so it is pinned here.
func TestWorldIsHandedAMeterWhenTelemetryIsOn(t *testing.T) {
	raw, err := os.ReadFile("modules.go")
	if err != nil {
		t.Fatalf("read modules.go: %v", err)
	}
	src := string(raw)
	_, initWorld, ok := strings.Cut(src, "func (g *App) initWorld()")
	if !ok {
		t.Fatal("initWorld not found in modules.go")
	}
	initWorld, _, _ = strings.Cut(initWorld, "\nfunc ")
	gate := strings.Index(initWorld, "if g.cfg.Telemetry.Enabled {")
	meter := strings.Index(initWorld, `cfg.Meter = otel.GetMeterProvider().Meter("github.com/zsrv/goscape/modules/world")`)
	build := strings.Index(initWorld, "world.New(cfg,")
	if gate < 0 || meter < 0 || build < 0 || !(gate < meter && meter < build) {
		t.Errorf("initWorld must set cfg.Meter from the global provider, only when telemetry is enabled, before world.New (gate %d, meter %d, build %d)", gate, meter, build)
	}
}
