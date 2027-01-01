package world

import (
	"net"
	"path/filepath"
	"testing"

	"github.com/zsrv/goscape/pkg/objtype"
)

// TestNewServerDoesNotBind pins arch-29.8: NewServer must not bind the TCP
// listener — two Servers configured for the same port can coexist until
// Listen() is called. Resource acquisition belongs to the service's
// starting phase (world.go's startingBody), not to construction, so a
// failed init of a LATER module in the dskit DAG never leaks an
// already-bound socket from this one.
//
// Uses the Server245.2-ref pack (see ref245CacheDir in testdata_path_test.go)
// because NewServer performs full cache loading (loc/obj/npc/etc. types);
// skips when the reference checkout is unavailable, mirroring
// TestNewServer_LoadsWordencFilter in server_wordenc_test.go.
func TestNewServerDoesNotBind(t *testing.T) {
	cachePath := ref245CacheDir(t)
	// cfg.WordEncPath (set below to the world.wordenc-path default) is
	// resolved by encfilter.Load relative to cwd — switch to the repo root
	// so the committed data/raw/wordenc jagfile is reachable.
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	t.Chdir(repoRoot)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()

	cfg := Config{
		CachePath:        cachePath,
		TCPListenNetwork: "tcp",
		TCPListenAddress: "127.0.0.1",
		TCPListenPort:    lis.Addr().(*net.TCPAddr).Port,
		WordEncPath:      filepath.Join("data", "raw", "wordenc"), // matches world.wordenc-path default
	}
	s, err := NewServer(cfg, nil, nil, discardLogger(), nil)
	if err != nil {
		t.Fatalf("NewServer must succeed without binding: %v", err)
	}
	if s.tcpListener != nil {
		t.Fatal("NewServer must not bind s.tcpListener; construction should defer acquisition to Listen()")
	}

	// The port above is already held by lis — Listen() must fail with it
	// occupied, proving Listen() (not NewServer) is what actually binds.
	if err := s.Listen(); err == nil {
		t.Fatal("Listen on an occupied port must fail")
	}
}

// A shared variable begins as Engine-TS begins it (World.ts, where the count
// of them goes from none to all): a number at 0, an empty text, and anything
// else, a coord or a player's uid, at -1 for "none". Content asks for that:
// the flags of Castle Wars are in their places until somebody has one.
func TestNewServer_SharedVarsBeginAtNone(t *testing.T) {
	s, err := NewServer(bootConfig(t, ref245CacheDir(t)), nil, nil, discardLogger(), nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	none := 0
	for id, vt := range s.varsTypes.Configs {
		want := int32(0)
		if vt.Type != objtype.ScriptVarTypeInt && vt.Type != objtype.ScriptVarTypeString {
			want = -1
			none++
		}
		if s.vars[id] != want {
			t.Errorf("%%%s: got %d, want %d", vt.DebugName, s.vars[id], want)
		}
	}
	if none == 0 {
		t.Error("the content has no shared variable that begins at -1; nothing was tested")
	}
}
