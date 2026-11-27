package world

import (
	"github.com/zsrv/goscape/pkg/script"
)

// worldScriptQueueEntry is one suspended script awaiting its
// world-tick wakeup. delay decrements each tick by processWorldQueue;
// when it reaches 0 the script is removed and ScriptRunner.Execute
// is called via resumeOrFinishWorld, which dispatches the post-execute
// state.
type worldScriptQueueEntry struct {
	script *script.ScriptState
	delay  int
	// seq is the entry's identity for linkListWalk (assigned on first sight).
	seq uint64
}

// EnqueueWorldScript appends a script to the world-script queue with
// the given wakeup-tick countdown. Called by:
//   - resumeOrFinish (player path, T10) when a player-bound script
//     returned WorldSuspended; the caller pops the wakeup-tick from
//     the script's int stack and passes it as delay.
//   - resumeOrFinishNpc (npc path, T11) — symmetric.
//   - processWorldQueue (world self-loop via resumeOrFinishWorld, T12)
//     when a world-queued script re-suspends with WorldSuspended.
//
// Mirrors TS World.enqueueScript at World.ts:1238-1240 — stored delay
// is user-delay + 1 so that processWorldQueue's post-decrement (capture
// current, decrement, check captured>0) fires at the TS-canonical tick.
// For user world_delay N this means the entry fires on the (N+2)-th
// processWorldQueue call after enqueue (delay=0 fires on the 2nd call).
func (s *Server) EnqueueWorldScript(state *script.ScriptState, delay int) {
	s.worldScriptQueue = append(s.worldScriptQueue, worldScriptQueueEntry{
		script: state,
		delay:  delay + 1, // mirror TS World.enqueueScript at World.ts:1239
	})
}

// processWorldQueue drains ready entries from s.worldScriptQueue, firing each
// via fireWorldScript (script.Execute through resumeOrFinishWorld) and
// dispatching the post-execute state. TS World.processWorld (World.ts:561-588
// @9aadcec4):
//
//	for (let request = this.queue.head(); request; request = this.queue.next()) {
//	    const delay = request.delay--;
//	    if (delay > 0) continue;
//	    const state = ScriptRunner.execute(request.script);
//	    request.unlink();
//	    if (state === ScriptState.WORLD_SUSPENDED)
//	        this.enqueueScript(script, script.popInt());   // addTail, delay+1
//	    ...
//	}
//
// The queue is a LinkList and the loop has LinkList cursor semantics
// (linkListWalk): the successor of an entry is read BEFORE its script runs.
// So a script that suspends itself again with world_delay(0) is re-queued at
// the tail, and
//
//   - when it was the LAST entry, the new entry is not reached in this pass:
//     its delay of 1 is first counted down on the next tick and it runs the
//     tick after — every second tick;
//   - when another entry followed it, the walk carries on, reaches the new
//     entry in the same pass and counts its delay down at once, so it runs on
//     the very next tick.
//
// goscape walked the live slice by index, which is the second case always: a
// world_delay(0) loop ran every tick even when it was alone in the queue.
// Seen in the whole-server comparison as [ai_timer,iban]'s eight rounds of
// bolts (one world_delay(0) apart) landing on ticks 11,12,13,… where
// Engine-TS ran them on 11,12,14,16,18.
//
// Fire-then-remove-on-clean: an entry is removed only after a non-panicking
// fire. On a panic the entry is LEFT queued so it retries next tick. This
// mirrors TS World.ts:567-584, where request.unlink() runs AFTER
// ScriptRunner.execute and a throw skips the unlink. Normal script errors are
// caught INSIDE execute (→ ABORTED → resumeOrFinishWorld returns cleanly →
// removed here); only a genuine Go panic takes the retry path. ARCH-1
// (closes NAI-37-D-WORLDQUEUE-NO-PANIC-RECOVERY).
func (s *Server) processWorldQueue() {
	seq := func(e *worldScriptQueueEntry) *uint64 { return &e.seq }
	all := func(*worldScriptQueueEntry) bool { return true }
	// cursorLost is nil: the walk is a bare head()/next() loop at this pin,
	// but nothing a script can do iterates World.queue again, so its one
	// cursor is never clobbered by the body.
	linkListWalk(&s.worldScriptQueue, seq, all, nil, func(entry *worldScriptQueueEntry, _ bool) {
		// POST-decrement: capture current, then decrement. Mirrors TS
		// World.processWorld at World.ts:562 (`const delay = request.delay--`).
		delay := entry.delay
		entry.delay--
		if delay > 0 {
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
