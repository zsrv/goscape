package world

import (
	"github.com/zsrv/goscape/pkg/script"
)

// worldScriptQueueEntry is one suspended script and the tick it runs on — TS
// WorldQueue (WorldQueue.ts @fba2f4a3).
type worldScriptQueueEntry struct {
	script *script.ScriptState
	// executionTick is the first world tick processWorldQueue may run the
	// script on.
	executionTick int
	// seq is the entry's identity for linkListWalk (assigned on first sight).
	seq uint64
}

// EnqueueWorldScript queues a script to run `delay + 1` ticks from now. Called
// by:
//   - resumeOrFinish (player path) when a player-bound script returned
//     WorldSuspended; the caller pops the delay off the script's int stack.
//   - resumeOrFinishNpc (npc path), the same.
//   - processWorldQueue (through resumeOrFinishWorld) when a world-queued
//     script suspends itself with world_delay again.
//
// TS World.enqueueScript (World.ts:1307-1309 @fba2f4a3):
//
//	this.queue.addTail(new WorldQueue(script, this.currentTick + delay + 1));
func (s *Server) EnqueueWorldScript(state *script.ScriptState, delay int) {
	s.worldScriptQueue = append(s.worldScriptQueue, worldScriptQueueEntry{
		script:        state,
		executionTick: s.currentTick + delay + 1,
	})
}

// processWorldQueue runs the entries of s.worldScriptQueue whose tick has come,
// each via fireWorldScript (script.Execute through resumeOrFinishWorld), and
// dispatches the post-execute state. TS World.processWorld (World.ts:545-575
// @fba2f4a3):
//
//	for (const request of this.queue.all()) {
//	    if (this.currentTick < request.executionTick) {
//	        continue;
//	    }
//	    const state = ScriptRunner.execute(request.script);
//	    request.unlink();
//	    if (state === ScriptState.WORLD_SUSPENDED)
//	        this.enqueueScript(script, script.popInt());   // addTail, tick + delay + 1
//	    ...
//	}
//
// The entry carries the tick it runs on, so world_delay(N) always means "N + 1
// ticks from the tick that queued it", whoever queued it and wherever it sits
// in the queue. Until upstream's sync of 2026-12-12 it carried a countdown that
// every pass decremented, which made the wait one tick longer for a script
// queued after the pass (from a player's or npc's turn) and for one that
// re-queued itself as the last entry: a world_delay(0) loop alone in the queue
// ran every second tick, and with another entry behind it every tick.
//
// The queue is a LinkList and the loop has LinkList cursor semantics
// (linkListWalk): the successor of an entry is read BEFORE its script runs, so
// a script that re-queues itself may be reached again in the same pass. That is
// harmless now, because its tick is always a later one.
//
// Fire-then-remove-on-clean: an entry is removed only after a non-panicking
// fire. On a panic the entry is LEFT queued so it retries next tick. This
// mirrors TS World.ts:542-558, where request.unlink() runs AFTER
// ScriptRunner.execute and a throw skips the unlink. Normal script errors are
// caught INSIDE execute (→ ABORTED → resumeOrFinishWorld returns cleanly →
// removed here); only a genuine Go panic takes the retry path. ARCH-1
// (closes NAI-37-D-WORLDQUEUE-NO-PANIC-RECOVERY).
func (s *Server) processWorldQueue() {
	seq := func(e *worldScriptQueueEntry) *uint64 { return &e.seq }
	all := func(*worldScriptQueueEntry) bool { return true }
	linkListWalk(&s.worldScriptQueue, seq, all, func(entry *worldScriptQueueEntry, _ bool) {
		if s.currentTick < entry.executionTick {
			return
		}
		// entry points into the slice the fire is about to append to: take
		// what is needed first.
		state, id := entry.script, entry.seq
		// Reset Execution=Running so script.Execute resumes the loop from the
		// post-WORLD_DELAY PC. Mirrors the player-path resume convention at
		// tick.go:211. TS ScriptRunner.execute resets internally
		// (ScriptRunner.ts:130); goscape leaves the reset to callers.
		state.Execution = script.Running

		if s.fireWorldScript(state) {
			// Panicked: leave the entry queued so it retries next tick.
			return
		}
		// Clean return (incl. an inline-handled script error): remove. A
		// re-suspended script has already been appended as a new entry.
		linkListRemove(&s.worldScriptQueue, seq, id)
	})
}

// fireWorldScript resumes one world-queued script under a recover. Returns
// panicked=true when execution panicked (the caller leaves the entry queued
// for a next-tick retry, mirroring TS World.ts where a throw skips unlink).
// A normal return — including an inline-handled script error that
// resumeOrFinishWorld logged and routed — yields panicked=false (caller
// removes the entry). ARCH-1.
func (s *Server) fireWorldScript(state *script.ScriptState) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			panicked = true
			logWorldScriptPanic(state, r, s.log)
		}
	}()
	s.resumeOrFinishWorld(state)
	return false
}
