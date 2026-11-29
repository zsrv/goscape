package world

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/zsrv/goscape/pkg/script"
)

// What the world does with a script pack that does not load, held to
// ScriptProvider.parse and World.reload (ScriptProvider.ts:41-91,
// World.ts:272-285 @1d25566c) as RUN in pkg/script's
// TestProviderParse_ReferenceBehaviour. The packs are the reference's own
// (GOSCAPE_REF274_DIR), damaged here.

// brokenScriptPack returns a copy of the reference cache whose script.dat is
// rewritten by damage.
func brokenScriptPack(t *testing.T, damage func(dat []byte) []byte) string {
	t.Helper()
	src := ref274CacheDir(t)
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
	wordenc := filepath.Join(filepath.Dir(ref274CacheDir(t)), "raw", "wordenc")
	return Config{CachePath: cachePath, WordEncPath: wordenc, TCPListenNetwork: "tcp", TCPListenAddress: "127.0.0.1", TCPListenPort: 0}
}

// One script that does not decode: the reference loads none of the pack and
// runs ("There was an issue while reloading scripts."). So does goscape — the
// 10,939 good scripts are not loaded either.
func TestNewServer_OneBrokenScript_StartsWithNoScripts(t *testing.T) {
	s, err := NewServer(bootConfig(t, brokenScriptPack(t, oneBadScript)), nil, nil, discardLogger(), nil)
	if err != nil {
		t.Fatalf("NewServer: %v; the reference starts", err)
	}
	if s.scriptProvider != nil && s.scriptProvider.Count() != 0 {
		t.Errorf("%d scripts loaded from a pack with one bad script; the reference loads none", s.scriptProvider.Count())
	}
}

// Scripts from another compiler version: the reference exits at startup.
func TestNewServer_OtherCompilerVersion_DoesNotStart(t *testing.T) {
	_, err := NewServer(bootConfig(t, brokenScriptPack(t, otherCompilerVersion)), nil, nil, discardLogger(), nil)
	if !errors.Is(err, script.ErrCompilerVersion) {
		t.Fatalf("NewServer = %v, want script.ErrCompilerVersion", err)
	}
}

// An empty script.dat: the reference exits at startup ("No server cache
// found").
func TestNewServer_EmptyScriptPack_DoesNotStart(t *testing.T) {
	_, err := NewServer(bootConfig(t, brokenScriptPack(t, func([]byte) []byte { return nil })), nil, nil, discardLogger(), nil)
	if !errors.Is(err, script.ErrNoServerCache) {
		t.Fatalf("NewServer = %v, want script.ErrNoServerCache", err)
	}
}

// A reload that meets one bad script keeps every script of the last good
// load, says so, and carries on.
func TestReload_OneBrokenScript_KeepsThePreviousScripts(t *testing.T) {
	good := ref274CacheDir(t)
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

// withoutScripts returns a copy of the reference cache from whose script pack
// the named scripts are deleted: their sizes in script.idx set to 0, their
// bytes cut out of script.dat.
func withoutScripts(t *testing.T, names ...string) string {
	t.Helper()
	src := ref274CacheDir(t)
	dir := copyCacheExcept(t, src, "server/script.dat", "server/script.idx")
	dat, err := os.ReadFile(filepath.Join(src, "server", "script.dat"))
	if err != nil {
		t.Fatal(err)
	}
	idx, err := os.ReadFile(filepath.Join(src, "server", "script.idx"))
	if err != nil {
		t.Fatal(err)
	}
	out, pos, deleted := append([]byte(nil), dat[:8]...), 8, 0
	for id := range int(binary.BigEndian.Uint32(idx)) {
		size := int(binary.BigEndian.Uint32(idx[4+4*id:]))
		blob := dat[pos : pos+size]
		pos += size
		name, _, _ := bytes.Cut(blob, []byte{0})
		if size != 0 && slices.Contains(names, string(name)) {
			binary.BigEndian.PutUint32(idx[4+4*id:], 0)
			deleted++
			continue
		}
		out = append(out, blob...)
	}
	if deleted != len(names) {
		t.Fatalf("deleted %d of the %d scripts named", deleted, len(names))
	}
	for name, data := range map[string][]byte{"script.dat": out, "script.idx": idx} {
		if err := os.WriteFile(filepath.Join(dir, "server", name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A script deleted from the pack is gone after a ::reload — by name (a
// debugproc typed as a cheat) and by trigger (an interface button) — and is
// back after a reload of the whole pack.
//
// RUN on both servers at 1d25566c, the pack swapped under them between two
// `::reload`s for one without [debugproc,bank] and
// [if_button,controls:com_15]: both announce "Loaded 10938 scripts.",
// `::~bank` then does nothing and the button is answered "No trigger for
// [if_button,controls:com_15]"; after the reload of the whole pack ("Loaded
// 10940 scripts.") both work again. 655 packets, identical.
func TestReload_DeletedScriptsAreGone(t *testing.T) {
	const proc, button = "[debugproc,bank]", "[if_button,controls:com_15]"
	good := ref274CacheDir(t)
	s := newTestServerWithCachePath(t, good)
	var said []string
	s.broadcastMesFunc = func(msg string) { said = append(said, msg) }
	reload := func(dir, want string) {
		t.Helper()
		s.cfg.CachePath = dir
		said = nil
		if err := s.Reload(true); err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if len(said) == 0 || said[len(said)-1] != want {
			t.Errorf("broadcasts %q, want %q last", said, want)
		}
	}

	reload(good, "Loaded 10940 scripts.")
	b := s.scriptProvider.GetByName(button)
	if s.scriptProvider.GetByName(proc) == nil || b == nil {
		t.Fatal("the whole pack does not have the two scripts")
	}
	key := b.LookupKey
	if s.scriptProvider.GetByLookupKey(key) != b {
		t.Fatalf("%s is not found by its trigger key", button)
	}

	reload(withoutScripts(t, proc, button), "Loaded 10938 scripts.")
	if f := s.scriptProvider.GetByName(proc); f != nil {
		t.Errorf("%s is still found by name after the reload that deleted it", proc)
	}
	if f := s.scriptProvider.GetByName(button); f != nil {
		t.Errorf("%s is still found by name after the reload that deleted it", button)
	}
	if f := s.scriptProvider.GetByLookupKey(key); f != nil {
		t.Errorf("%s is still found by its trigger key after the reload that deleted it", button)
	}

	reload(good, "Loaded 10940 scripts.")
	if s.scriptProvider.GetByName(proc) == nil || s.scriptProvider.GetByLookupKey(key) == nil {
		t.Error("the two scripts are not back after the reload of the whole pack")
	}
}
