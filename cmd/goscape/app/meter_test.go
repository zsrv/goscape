package app

import (
	"os"
	"path"
	"strings"
	"testing"
)

// The world and the APIs record their metrics (metrics.go, apiaccess.Metrics) only
// when they are handed a meter, and the app root hands them one exactly when
// the telemetry module is on. With that wiring gone they would silently
// record nothing, so it is pinned here.
func TestModulesAreHandedAMeterWhenTelemetryIsOn(t *testing.T) {
	raw, err := os.ReadFile("modules.go")
	if err != nil {
		t.Fatalf("read modules.go: %v", err)
	}
	const services = "github.com/goscape/goscape-services/modules/"
	for _, m := range []struct{ fn, path string }{{"initWorld", "github.com/zsrv/goscape/modules/world"}, {"initHiscore", services + "hiscore"}, {"initFeed", services + "feed"}, {"initPlayerData", services + "playerdata"}} {
		_, body, ok := strings.Cut(string(raw), "func (g *App) "+m.fn+"()")
		if !ok {
			t.Errorf("%s not found in modules.go", m.fn)
			continue
		}
		body, _, _ = strings.Cut(body, "\nfunc ")
		gate := strings.Index(body, "if g.cfg.Telemetry.Enabled {")
		meter := strings.Index(body, `cfg.Meter = otel.GetMeterProvider().Meter("`+m.path+`")`)
		build := strings.Index(body, path.Base(m.path)+".New(cfg,")
		if gate < 0 || meter < 0 || build < 0 || !(gate < meter && meter < build) {
			t.Errorf("%s must set cfg.Meter from the global provider, only when telemetry is enabled, before %s.New (gate %d, meter %d, build %d)", m.fn, path.Base(m.path), gate, meter, build)
		}
	}
}
