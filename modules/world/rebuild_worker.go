package world

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/packall"
)

// rebuildResult is the completion event posted by runRebuildWorker and
// drained on the tick goroutine. Spec 2026-05-18-rebuild-async-fsnotify §3.
// startedAt is the time.Now() snapshot taken immediately before packFn;
// used by handleRebuildResult to write CachePath/.pack-stamp on the
// success path so the next runWatchSession can detect content edits made
// after this pack (spec 2026-05-18-content-watcher-replay §3.5).
type rebuildResult struct {
	pack      packall.Result
	err       error
	duration  time.Duration
	startedAt time.Time
}

// rebuild is TS World.rebuild (World.ts:1895-1904 @fba2f4a3):
//
//	if (!this.devThread) return false;
//	this.devThread.postMessage({ type: 'world_rebuild' });
//	return true;
//
// Nothing reads the answer, there or here.
//
// TS has a dev thread only on a live-reload world; goscape has a pack
// worker only when a content path is configured (world.go). Without one the
// request goes nowhere, as in TS.
func (s *Server) rebuild() {
	if s.cfg.ContentPath == "" {
		s.log.Warn("rebuild requested but --world.content-path is not configured; nothing to pack")
		return
	}
	s.dispatchRebuildRequest()
}

// dispatchRebuildRequest is the single non-blocking-send helper used by
// both the ::rebuild handler and the contentWatcher. Sets rebuildPending
// under rebuildMu, then tries a non-blocking send on rebuildReq. The
// pending flag + chan together implement TS DevThread's
// active/processNextQueue/processNextTimeout coalescing.
func (s *Server) dispatchRebuildRequest() {
	s.rebuildMu.Lock()
	s.rebuildPending = true
	s.rebuildMu.Unlock()

	select {
	case s.rebuildReq <- struct{}{}:
	default:
	}
}

// runRebuildWorker is the body of the long-lived pack worker goroutine.
// Exits when s.quit is closed. Mirrors TS DevThread.processChangedFiles.
func (s *Server) runRebuildWorker() {
	for {
		select {
		case <-s.quit:
			return
		case <-s.rebuildReq:
		}

		s.rebuildMu.Lock()
		s.rebuildBusy = true
		s.rebuildPending = false
		s.rebuildMu.Unlock()

		start := time.Now()
		res, err := s.runPack()
		elapsed := time.Since(start)

		// Blocking send + s.quit select: back-pressure ensures tick
		// drains and runs Reload before worker accepts the next
		// request. Worst-case wait ≈ 1 tick.
		select {
		case s.rebuildResult <- rebuildResult{pack: res, err: err, duration: elapsed, startedAt: start}:
		case <-s.quit:
			return
		}

		s.rebuildMu.Lock()
		s.rebuildBusy = false
		pending := s.rebuildPending
		s.rebuildPending = false
		s.rebuildMu.Unlock()

		if pending {
			select {
			case s.rebuildReq <- struct{}{}:
			default:
			}
		}
	}
}

// runPack calls packFn and reports a panic inside it as the pack's error.
// TS's dev thread wraps the build in try/catch and posts `dev_failure` for
// whatever is thrown (DevThread.ts, run); the world broadcasts it and keeps
// running on the old cache. Left to unwind,
// a panic on this goroutine would end the server.
func (s *Server) runPack() (res packall.Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("rebuild: pack panicked", "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("%v", r)
		}
	}()
	return s.packFn(s.cfg.ContentPath, s.cfg.CachePath, s.cfg.CachePath, "data/raw")
}

// drainRebuildEvents runs at the top of each tick and hands over the result of
// a pack that has finished.
func (s *Server) drainRebuildEvents() {
	select {
	case r := <-s.rebuildResult:
		s.handleRebuildResult(r)
	default:
	}
}

// handleRebuildResult runs on the tick goroutine. It is the end of the TS dev
// thread's run (DevThread.ts @fba2f4a3) and the world's handling of the
// messages it posts (World.ts:1818-1848).
//
// What players see of a rebuild, every one of them (broadcastMes): "Packed in
// <n>ms" once it is done, nothing if nothing had changed, or the first line of
// the error, with "Check the console for more information." if there is more of
// it. A reload that fails is logged and tells nobody.
//
//	if (changed.size > 0 || maps.size > 0) {
//	    const text = `Packed in ${time}`;
//	    postMessage({ type: 'dev_progress', broadcast: text });
//	    postMessage({ type: 'dev_reload', changed: Array.from(changed), maps: Array.from(maps) });
//	}
//
// TS says it to the console only for a rebuild that a changed file under pack/
// alone set off. goscape's watcher does not look at pack/.
func (s *Server) handleRebuildResult(r rebuildResult) {
	if r.err != nil {
		s.log.Error("rebuild: pack failed", "err", r.err)
		first, _, more := strings.Cut(strings.ReplaceAll(packErrorText(r.err), s.cfg.ContentPath+"/", ""), "\n")
		s.broadcast(first)
		if more {
			s.broadcast("Check the console for more information.")
		}
		return
	}
	if !r.pack.Empty() {
		text := fmt.Sprintf("Packed in %dms", r.duration.Milliseconds())
		s.log.Info(text, "changed", slices.Sorted(maps.Keys(r.pack.Changed)), "maps", len(r.pack.Maps))
		s.broadcast(text)

		err := s.reloadFn(true, r.pack.Changed)
		// The map edits go in whether or not the reload worked (`finally`).
		s.applyMapChanges(r.pack.Maps)
		if err != nil {
			s.log.Error("rebuild: reload failed", "err", err)
			return
		}
	}
	if err := writePackStamp(filepath.Join(s.cfg.CachePath, ".pack-stamp"), r.startedAt); err != nil {
		s.log.Warn("rebuild: writePackStamp failed", "err", err)
		// continue — next session triggers one spurious replay, self-heals.
	}
}

// packErrorText is the message of a failed pack as TS's packer throws it: the
// errors of the scripts one to a line, and no word of which stage failed.
func packErrorText(err error) string {
	if e, ok := errors.AsType[*compiler.ScriptErrors](err); ok {
		return strings.Join(e.Lines, "\n")
	}
	if e, ok := errors.AsType[*packall.StageError](err); ok {
		return e.Err.Error()
	}
	return err.Error()
}
