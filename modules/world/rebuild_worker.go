package world

import (
	"fmt"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"
)

// rebuildResult is the completion event posted by runRebuildWorker and
// drained on the tick goroutine. Spec 2026-05-18-rebuild-async-fsnotify §3.
// startedAt is the time.Now() snapshot taken immediately before packFn;
// used by handleRebuildResult to write CachePath/.pack-stamp on the
// success path so the next runWatchSession can detect content edits made
// after this pack (spec 2026-05-18-content-watcher-replay §3.5).
type rebuildResult struct {
	err       error
	duration  time.Duration
	startedAt time.Time
}

// rebuild is TS World.rebuild (World.ts:1852-1858 @9aadcec4):
//
//	if (this.devThread) {
//	    this.devThread.postMessage({ type: 'world_rebuild' });
//	}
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

		// TS packAll opens with `parentPort.postMessage({ type:
		// 'dev_progress', broadcast: 'Packing changes' })` (PackAll.ts:
		// 28-33), which the world broadcasts (World.ts:1797-1804). Handed
		// to the tick; never blocks the worker.
		select {
		case s.rebuildProgress <- "Packing changes":
		default:
		}

		start := time.Now()
		err := s.runPack()
		elapsed := time.Since(start)

		// Blocking send + s.quit select: back-pressure ensures tick
		// drains and runs Reload before worker accepts the next
		// request. Worst-case wait ≈ 1 tick.
		select {
		case s.rebuildResult <- rebuildResult{err: err, duration: elapsed, startedAt: start}:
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
// TS DevThread.processChangedFiles wraps packAll in try/catch and posts
// `dev_failure` for whatever is thrown (DevThread.ts:23-42 @9aadcec4); the
// world broadcasts it and keeps running on the old cache. Left to unwind,
// a panic on this goroutine would end the server.
func (s *Server) runPack() (err error) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("rebuild: pack panicked", "panic", r, "stack", string(debug.Stack()))
			err = fmt.Errorf("%v", r)
		}
	}()
	return s.packFn(s.cfg.ContentPath, s.cfg.CachePath, s.cfg.CachePath, "data/raw")
}

// drainRebuildEvents runs at the top of each tick: it delivers the pack
// worker's progress line and then, if the pack has finished, its result.
// The worker posts progress before the result, so on a tick that sees both
// the progress line still comes first.
func (s *Server) drainRebuildEvents() {
	select {
	case r := <-s.rebuildResult:
		s.drainRebuildProgress()
		s.handleRebuildResult(r)
	default:
		s.drainRebuildProgress()
	}
}

// drainRebuildProgress is the `dev_progress` arm of TS's dev-thread message
// handler (World.ts:1797-1804 @9aadcec4):
//
//	if (msg.broadcast) {
//	    printDebug(msg.broadcast);
//	    this.broadcastMes(msg.broadcast);
//	}
func (s *Server) drainRebuildProgress() {
	select {
	case msg := <-s.rebuildProgress:
		s.log.Debug(msg)
		s.broadcast(msg)
	default:
	}
}

// handleRebuildResult runs on the tick goroutine: the `dev_reload` and
// `dev_failure` arms of TS's dev-thread message handler (World.ts:1788-1796
// @9aadcec4).
//
//	if (msg.type === 'dev_reload') {
//	    this.reload();
//	} else if (msg.type === 'dev_failure') {
//	    if (msg.error) {
//	        console.error(msg.error);
//	        this.broadcastMes(msg.error.replaceAll(`${Environment.BUILD_SRC_DIR}/scripts/`, ''));
//	        this.broadcastMes('Check the console for more information.');
//	    }
//	}
//
// What players see of a rebuild is therefore, to EVERY player
// (broadcastMes): "Packing changes" when the pack starts, then either
// reload()'s own "Loaded N scripts." (debug worlds only, reload.go) or the
// pack error and "Check the console for more information.". A reload that
// fails is logged and tells nobody: TS's handler catches the throw and
// console.errors it.
//
// goscape used to send its own "Rebuilt: <duration>." / "Rebuild failed:
// <error>" and only to staff (modlevel >= 4) plus the player who typed
// ::rebuild.
func (s *Server) handleRebuildResult(r rebuildResult) {
	if r.err != nil {
		s.log.Error("rebuild: PackAll failed", "err", r.err)
		s.broadcast(strings.ReplaceAll(r.err.Error(), s.cfg.ContentPath+"/scripts/", ""))
		s.broadcast("Check the console for more information.")
		return
	}
	// TS PackAll.ts:92-97 @9aadcec4: `dev_progress` with `text` only — printInfo,
	// not broadcast.
	s.log.Info("Reloading with changes", "pack_duration", r.duration.Round(time.Millisecond))
	if err := s.reloadFn(true); err != nil {
		s.log.Error("rebuild: Reload failed", "err", err)
		return
	}
	if err := writePackStamp(filepath.Join(s.cfg.CachePath, ".pack-stamp"), r.startedAt); err != nil {
		s.log.Warn("rebuild: writePackStamp failed", "err", err)
		// continue — next session triggers one spurious replay, self-heals.
	}
}
