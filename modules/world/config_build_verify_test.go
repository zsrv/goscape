package world

import (
	"flag"
	"testing"

	"github.com/zsrv/goscape/pkg/pack"
)

// TestConfig_BuildVerifyDefaultsAndMapping pins how the world's
// build_verify* options reach the in-process pack (::rebuild, content
// watch). Engine-TS defaults all three settings to true
// (WorldConfig.ts:138-140 @1d25566c), so an unconfigured world verifies
// everything; each option switches off exactly its own check.
func TestConfig_BuildVerifyDefaultsAndMapping(t *testing.T) {
	var def Config
	def.RegisterFlagsAndApplyDefaults(flag.NewFlagSet("test", flag.ContinueOnError))
	if !def.BuildVerify || !def.BuildVerifyFolder || !def.BuildVerifyPack {
		t.Fatalf("defaults: build_verify=%t build_verify_folder=%t build_verify_pack=%t, want all true",
			def.BuildVerify, def.BuildVerifyFolder, def.BuildVerifyPack)
	}
	if got := def.packVerify(); got != pack.DefaultVerify() {
		t.Errorf("default config: packVerify() = %+v, want pack.DefaultVerify()", got)
	}

	for _, tc := range []struct {
		name string
		set  func(*Config)
		want pack.Verify
	}{
		{"build_verify off", func(c *Config) { c.BuildVerify = false }, pack.Verify{SkipBuild: true}},
		{"build_verify_folder off", func(c *Config) { c.BuildVerifyFolder = false }, pack.Verify{SkipFolder: true}},
		{"build_verify_pack off", func(c *Config) { c.BuildVerifyPack = false }, pack.Verify{SkipPack: true}},
	} {
		c := def
		tc.set(&c)
		if got := c.packVerify(); got != tc.want {
			t.Errorf("%s: packVerify() = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
