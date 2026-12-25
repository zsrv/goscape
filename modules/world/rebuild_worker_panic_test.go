package world

import (
	"slices"
	"sync/atomic"
	"testing"

	"github.com/zsrv/goscape/pkg/packall"
)

// TestRebuildWorker_PackPanicIsAPackError: whatever packAll throws on the dev
// thread is caught there and posted as `dev_failure` (DevThread.ts:24-41
// @1d25566c) — the world broadcasts the message and "Check the console for
// more information.", does not reload, and keeps running. A Go panic inside
// the pack used to unwind the worker goroutine and take the process down;
// it is now the pack's error, and the worker serves the next request.
func TestRebuildWorker_PackPanicIsAPackError(t *testing.T) {
	f := newRebuildCheatFixture(t)
	var packs atomic.Int32
	f.s.packFn = func(srcDir, outDir, dataPackDir, rawDir string) (packall.Result, error) {
		if packs.Add(1) == 1 {
			panic("BinaryScriptWriter: PushConstantLong not supported")
		}
		return packall.Result{Changed: map[string]bool{"script": true}}, nil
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
		t.Errorf("reloadFn called %d times after a pack that panicked, want 0", c)
	}
	want := []string{"BinaryScriptWriter: PushConstantLong not supported"}
	if got := f.lines(t, f.player); !slices.Equal(got, want) {
		t.Errorf("ordinary player: got %q, want %q", got, want)
	}

	// The worker is still there.
	dispatchCheat(t, f.dev, "rebuild")
	f.awaitResult(t)
	if packs.Load() != 2 || reloadCalls.Load() != 1 {
		t.Errorf("second rebuild: %d packs, %d reloads, want 2 and 1", packs.Load(), reloadCalls.Load())
	}
}
