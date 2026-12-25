package world

import (
	"bytes"
	"errors"
	"maps"
	"net"
	"regexp"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/packall"
)

// rebuildCheatFixture is a non-production world with a developer (who types
// ::rebuild), a second developer and an ordinary player, all in the world.
type rebuildCheatFixture struct {
	s                     *Server
	dev, otherDev, player *Player
	conns                 map[*Player]net.Conn
}

func newRebuildCheatFixture(t *testing.T) *rebuildCheatFixture {
	t.Helper()
	f := &rebuildCheatFixture{s: newTestServer(t), conns: map[*Player]net.Conn{}}
	f.s.cfg.NodeProduction = false
	f.s.cfg.ContentPath = "/content"
	f.s.cfg.CachePath = t.TempDir()
	add := func(slot, staff int) *Player {
		p, conn := newTestPlayer(t)
		p.client.server = f.s
		p.staffModLevel = int32(staff)
		p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
		p.slot = slot
		f.s.players.set(slot, p)
		f.conns[p] = conn
		return p
	}
	f.dev, f.otherDev, f.player = add(1, 4), add(2, 4), add(3, 0)
	return f
}

// lines flushes p and returns the MESSAGE_GAME lines it was sent.
func (f *rebuildCheatFixture) lines(t *testing.T, p *Player) []string {
	t.Helper()
	received := drainConn(t, f.conns[p])
	p.client.flushWrite()
	var out []string
	for _, pk := range decodeGameStream(t, <-received, [4]uint32{1, 2, 3, 4}) {
		if pk.name == "MESSAGE_GAME" {
			out = append(out, string(bytes.TrimSuffix(pk.payload, []byte("\n"))))
		}
	}
	return out
}

// runWorker starts the pack worker and returns after the test's cleanup is
// registered.
func (f *rebuildCheatFixture) runWorker(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.s.runRebuildWorker()
	}()
	t.Cleanup(func() {
		close(f.s.quit)
		<-done
	})
}

// awaitResult waits for the worker to finish a pack, then runs the tick's
// top-of-body drain.
func (f *rebuildCheatFixture) awaitResult(t *testing.T) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for len(f.s.rebuildResult) == 0 {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for rebuildResult")
		case <-time.After(time.Millisecond):
		}
	}
	f.s.drainRebuildEvents()
}

// TestHandleClientCheat_Rebuild_MessageGoesToInvokerOnly pins TS
// ClientCheatHandler.ts:151-153 @1d25566c:
//
//	player.messageGame('Rebuilding scripts...');
//	World.rebuild();
//
// The line is the invoking player's alone. goscape used to send it to every
// developer online as well (broadcastRebuildStaff), and this file's tests
// pinned that.
func TestHandleClientCheat_Rebuild_MessageGoesToInvokerOnly(t *testing.T) {
	f := newRebuildCheatFixture(t)
	release := make(chan struct{})
	entered := make(chan struct{})
	f.s.packFn = func(srcDir, outDir, dataPackDir, rawDir string) (packall.Result, error) {
		close(entered)
		<-release
		return packall.Result{}, nil
	}
	f.runWorker(t)
	t.Cleanup(func() { close(release) }) // runs before runWorker's cleanup

	dispatchCheat(t, f.dev, "rebuild")

	// The handler returned at once and the request reached the worker.
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("packFn never entered — the request did not reach the worker")
	}
	f.s.rebuildMu.Lock()
	busy := f.s.rebuildBusy
	f.s.rebuildMu.Unlock()
	if !busy {
		t.Error("rebuildBusy: got false while packFn blocks")
	}

	if got, want := f.lines(t, f.dev), []string{"Rebuilding scripts..."}; !slices.Equal(got, want) {
		t.Errorf("invoker: got %q, want %q", got, want)
	}
	if got := f.lines(t, f.otherDev); len(got) != 0 {
		t.Errorf("another developer: got %q, want nothing", got)
	}
	if got := f.lines(t, f.player); len(got) != 0 {
		t.Errorf("ordinary player: got %q, want nothing", got)
	}
}

// TestHandleClientCheat_Rebuild_NoContentPath: TS World.rebuild posts to the
// dev thread only `if (this.devThread)` (World.ts:1829-1835); the cheat's
// own line is sent first regardless. goscape's pack worker exists only with
// a content path. This test used to pin a goscape-only "Rebuild failed:
// --world.content-path is not configured." in place of the TS line.
func TestHandleClientCheat_Rebuild_NoContentPath(t *testing.T) {
	f := newRebuildCheatFixture(t)
	f.s.cfg.ContentPath = ""

	dispatchCheat(t, f.dev, "rebuild")

	if got, want := f.lines(t, f.dev), []string{"Rebuilding scripts..."}; !slices.Equal(got, want) {
		t.Errorf("invoker: got %q, want %q", got, want)
	}
	if len(f.s.rebuildReq) != 0 {
		t.Error("a pack was requested with no content path")
	}
}

// TestHandleClientCheat_Rebuild_Success_BroadcastsToEveryone pins what the
// world says about a rebuild (DevThread.ts, World.ts:1818-1848 @fba2f4a3):
// nothing while it runs, "Packed in <n>ms" to every player when it changed
// something, and nothing at all when it did not, in which case nothing is
// reloaded either.
func TestHandleClientCheat_Rebuild_Success_BroadcastsToEveryone(t *testing.T) {
	for _, tc := range []struct {
		name    string
		changed map[string]bool
	}{
		{"something changed", map[string]bool{"script": true}},
		{"nothing changed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRebuildCheatFixture(t)
			f.s.packFn = func(srcDir, outDir, dataPackDir, rawDir string) (packall.Result, error) {
				return packall.Result{Changed: tc.changed}, nil
			}
			var reloads []map[string]bool
			f.s.reloadFn = func(clearInvs bool, changed map[string]bool) error {
				if !clearInvs {
					t.Error("reloaded without clearing the shared inventories")
				}
				reloads = append(reloads, changed)
				return nil
			}
			f.runWorker(t)

			dispatchCheat(t, f.dev, "rebuild")
			f.awaitResult(t)

			var want []string
			if tc.changed != nil {
				want = []string{"Packed in #ms"}
				if len(reloads) != 1 || !maps.Equal(reloads[0], tc.changed) {
					t.Errorf("reloads: %v, want one of %v", reloads, tc.changed)
				}
			} else if len(reloads) != 0 {
				t.Errorf("reloaded %v although nothing had changed", reloads)
			}
			said := func(p *Player) []string {
				lines := f.lines(t, p)
				for i, l := range lines {
					lines[i] = regexp.MustCompile(`\d+ms`).ReplaceAllString(l, "#ms")
				}
				return lines
			}
			if got, want := said(f.dev), append([]string{"Rebuilding scripts..."}, want...); !slices.Equal(got, want) {
				t.Errorf("invoker: got %q, want %q", got, want)
			}
			for name, p := range map[string]*Player{"another developer": f.otherDev, "ordinary player": f.player} {
				if got := said(p); !slices.Equal(got, want) {
					t.Errorf("%s: got %q, want %q", name, got, want)
				}
			}
		})
	}
}

// TestHandleClientCheat_Rebuild_PackError_BroadcastsToEveryone pins the
// `dev_failure` arm (World.ts:1826-1835 @fba2f4a3):
//
//	const lines = msg.error.replaceAll(`${Environment.build.srcDir}/`, '').split('\n');
//	this.broadcastMes(lines[0]);
//	if (lines.length > 1) this.broadcastMes('Check the console for more information.');
//
// and that reload is not run.
func TestHandleClientCheat_Rebuild_PackError_BroadcastsToEveryone(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		everyone []string
	}{
		{"one line", errors.New("/content/scripts/quests/cook.rs2:12: pack boom"), []string{"scripts/quests/cook.rs2:12: pack boom"}},
		{"more lines", errors.New("/content/scripts/quests/cook.rs2:12: pack boom\nand another"), []string{"scripts/quests/cook.rs2:12: pack boom", "Check the console for more information."}},
		{"a stage", &packall.StageError{Stage: "PackConfigs", Err: errors.New("Error packing [shop]: no")}, []string{"Error packing [shop]: no"}},
		{"scripts", &packall.StageError{Stage: "RunServerCompiler", Err: &compiler.ScriptErrors{
			Err: errors.New("analyze"), Lines: []string{"/content/scripts/a.rs2:1:2: first", "/content/scripts/a.rs2:3:4: second"},
		}}, []string{"scripts/a.rs2:1:2: first", "Check the console for more information."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRebuildCheatFixture(t)
			f.s.packFn = func(srcDir, outDir, dataPackDir, rawDir string) (packall.Result, error) {
				return packall.Result{}, tc.err
			}
			var reloadCalls atomic.Int32
			f.s.reloadFn = func(clearInvs bool, _ map[string]bool) error {
				reloadCalls.Add(1)
				return nil
			}
			f.runWorker(t)

			dispatchCheat(t, f.dev, "rebuild")
			f.awaitResult(t)

			if c := reloadCalls.Load(); c != 0 {
				t.Errorf("reloadFn called %d times on a pack error, want 0", c)
			}
			if got, want := f.lines(t, f.dev), append([]string{"Rebuilding scripts..."}, tc.everyone...); !slices.Equal(got, want) {
				t.Errorf("invoker: got %q, want %q", got, want)
			}
			for name, p := range map[string]*Player{"another developer": f.otherDev, "ordinary player": f.player} {
				if got := f.lines(t, p); !slices.Equal(got, tc.everyone) {
					t.Errorf("%s: got %q, want %q", name, got, tc.everyone)
				}
			}
		})
	}
}

// TestHandleRebuildResult_ReloadError_TellsNobody: TS's message handler
// wraps reload() in try/catch and console.errors a throw (World.ts:
// 1765-1787). goscape told developers "Rebuild failed: reload returned
// error (see server log).".
func TestHandleRebuildResult_ReloadError_TellsNobody(t *testing.T) {
	f := newRebuildCheatFixture(t)
	f.s.reloadFn = func(clearInvs bool, _ map[string]bool) error { return errors.New("reload boom") }

	f.s.handleRebuildResult(rebuildResult{duration: time.Millisecond})

	for name, p := range map[string]*Player{"developer": f.dev, "ordinary player": f.player} {
		if got := f.lines(t, p); len(got) != 0 {
			t.Errorf("%s: got %q, want nothing", name, got)
		}
	}
}
