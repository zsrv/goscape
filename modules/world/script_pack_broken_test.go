package world

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/script"
)

// What the world does with a script pack that does not load, held to
// ScriptProvider.parse and World.reload (ScriptProvider.ts:41-88,
// World.ts:297-309 @9aadcec4) as RUN in pkg/script's
// TestProviderLoad_ReferenceVectors. The packs are the reference's own
// (GOSCAPE_REF244_DIR), damaged here.

// brokenScriptPack returns a copy of the reference cache whose script.dat is
// rewritten by damage.
func brokenScriptPack(t *testing.T, damage func(dat []byte) []byte) string {
	t.Helper()
	src := ref244CacheDir(t)
	dir := copyCacheExcept(t, src, "server/script.dat")
	dat, err := os.ReadFile(filepath.Join(src, "server", "script.dat"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server", "script.dat"), damage(dat), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// oneBadScript makes the LAST script of the pack undecodable: its trailer
// length (the last two bytes of the file) points before the start of the blob.
func oneBadScript(dat []byte) []byte {
	dat[len(dat)-2], dat[len(dat)-1] = 0xff, 0xff
	return dat
}

func otherCompilerVersion(dat []byte) []byte {
	binary.BigEndian.PutUint32(dat[4:8], script.CompilerVersion+1)
	return dat
}

func bootConfig(t *testing.T, cachePath string) Config {
	t.Helper()
	// the word filter lives next to the reference's pack: <engine>/data/raw/wordenc
	wordenc := filepath.Join(filepath.Dir(ref244CacheDir(t)), "raw", "wordenc")
	return Config{CachePath: cachePath, WordEncPath: wordenc, TCPListenNetwork: "tcp", TCPListenAddress: "127.0.0.1", TCPListenPort: 0}
}

// One script that does not decode: the reference loads none of the pack and
// runs ("There was an issue while reloading scripts."). So does goscape — the
// other scripts of the pack are not loaded either.
func TestNewServer_OneBrokenScript_StartsWithNoScripts(t *testing.T) {
	s, err := NewServer(bootConfig(t, brokenScriptPack(t, oneBadScript)), nil, nil, discardLogger(), nil)
	if err != nil {
		t.Fatalf("NewServer: %v; the reference starts", err)
	}
	if s.scriptProvider != nil && s.scriptProvider.Count() != 0 {
		t.Errorf("%d scripts loaded from a pack with one bad script; the reference loads none", s.scriptProvider.Count())
	}
}

// Scripts from another compiler version: the reference exits at startup
// ("Fatal: Scripts were compiled with an incompatible RuneScript compiler.",
// status 1 — RUN at the pin).
func TestNewServer_OtherCompilerVersion_DoesNotStart(t *testing.T) {
	_, err := NewServer(bootConfig(t, brokenScriptPack(t, otherCompilerVersion)), nil, nil, discardLogger(), nil)
	if !errors.Is(err, script.ErrScriptPackFatal) {
		t.Fatalf("NewServer = %v, want script.ErrScriptPackFatal", err)
	}
}

// An empty script.dat: the reference exits at startup ("No server cache
// found. Please build the cache first.", status 1 — RUN at the pin).
func TestNewServer_EmptyScriptPack_DoesNotStart(t *testing.T) {
	_, err := NewServer(bootConfig(t, brokenScriptPack(t, func([]byte) []byte { return nil })), nil, nil, discardLogger(), nil)
	if !errors.Is(err, script.ErrScriptPackFatal) {
		t.Fatalf("NewServer = %v, want script.ErrScriptPackFatal", err)
	}
}

// DEVIATION (crash): a missing script.dat kills the reference with an
// uncaught ENOENT (RUN at the pin); goscape starts, without scripts.
func TestNewServer_MissingScriptPack_StartsWithNoScripts(t *testing.T) {
	dir := brokenScriptPack(t, oneBadScript)
	if err := os.Remove(filepath.Join(dir, "server", "script.dat")); err != nil {
		t.Fatal(err)
	}
	s, err := NewServer(bootConfig(t, dir), nil, nil, discardLogger(), nil)
	if err != nil {
		t.Fatalf("NewServer: %v; goscape starts without scripts", err)
	}
	if s.scriptProvider != nil && s.scriptProvider.Count() != 0 {
		t.Errorf("%d scripts loaded with no script.dat", s.scriptProvider.Count())
	}
}

// A reload that meets one bad script keeps every script of the last good
// load, says so, and carries on.
func TestReload_OneBrokenScript_KeepsThePreviousScripts(t *testing.T) {
	good := ref244CacheDir(t)
	s := newTestServerWithCachePath(t, good)
	var said []string
	s.broadcastMesFunc = func(msg string) { said = append(said, msg) }
	if err := s.Reload(true); err != nil {
		t.Fatalf("Reload of the good pack: %v", err)
	}
	before := s.scriptProvider.Count()
	login := s.scriptProvider.GetByName("[login,_]")
	if before == 0 || login == nil {
		t.Fatalf("the good pack loaded %d scripts, [login,_] = %v", before, login)
	}

	for name, damage := range map[string]func([]byte) []byte{
		"one bad script":         oneBadScript,
		"other compiler version": otherCompilerVersion, // DEVIATION: the reference exits
		"empty script.dat":       func([]byte) []byte { return nil },
		"cut inside its header":  func(dat []byte) []byte { return dat[:6] }, // DEVIATION: the reference dies
	} {
		s.cfg.CachePath = brokenScriptPack(t, damage)
		said = nil
		_ = s.Reload(true)
		if len(said) == 0 || said[len(said)-1] != "There was an issue while reloading scripts." {
			t.Errorf("%s: broadcasts %q, want the issue message last", name, said)
		}
		if got := s.scriptProvider.Count(); got != before {
			t.Errorf("%s: %d scripts after the failed reload, want the %d of the last good load", name, got, before)
		}
		if s.scriptProvider.GetByName("[login,_]") != login {
			t.Errorf("%s: [login,_] is not the script of the last good load", name)
		}
	}
}
