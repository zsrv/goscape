package world

import (
	"fmt"
	"strings"
	"time"

	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/script"
)

// scriptLineValidator returns the LineValidator wired into all script
// state-init sites and into serverNpcLookup's huntvisGate (Prong B of
// the NAI-33-D1 retire). Lookup order: lineValidatorOverride (test
// seam) → gamemap.Pathfinder.LineValidator → nil. Production callers
// always have gamemap set via New(); the test seam is for fixtures
// that need a stub validator without a real gamemap. Distance + HuntAll
// passesFilter and huntvisGate all pessimistically allow on a nil
// return, so the test path degrades gracefully. NAI-35-T3.
func (s *Server) scriptLineValidator() script.LineValidator {
	if s.lineValidatorOverride != nil {
		return s.lineValidatorOverride
	}
	if s.gamemap == nil {
		return nil
	}
	return s.gamemap.Pathfinder.LineValidator
}

// buildPlayerScriptState initialises a ScriptState for a player-anchored
// fresh run. Pure — no side effects on server state — so callers can
// test the target-dispatch logic in isolation.
//
// NAI-39: target may be nil (the common case — no secondary entity), or
// a concrete value satisfying one of the Active* interfaces. The
// type-switch wires the matching ScriptState field and pointer flag,
// mirroring buildNpcScriptState's NAI-11 shape (npc_script.go:225-261)
// and the TS ScriptRunner.init target-dispatch at ScriptRunner.ts:84-116.
//
// case script.ActivePlayer is the secondary-binding arm consumed by
// the OPPLAYER<N>/APPLAYER<N> player→player trigger family
// (player_interaction_trigger.go). Sets state.Self2 = target +
// PtrActivePlayer2 when the second arg is a *Player. Mirrors TS
// ScriptRunner.ts:84-87 _activePlayer2 dispatch (self=Player &&
// target=Player → _activePlayer2=target). NAI-40 closure of the
// activePlayer2 substrate; NAI-70 realigned the call sites in
// player_interaction_trigger.go to TS-true binding.
func (s *Server) buildPlayerScriptState(
	sf *script.ScriptFile,
	self script.ActivePlayer,
	target any,
	trigger script.ServerTriggerType,
	protect bool,
	intArgs []int,
	stringArgs []string,
) *script.ScriptState {
	state := script.Init(sf, self, protect, intArgs, stringArgs)
	state.Trigger = trigger
	state.NodeDebug = s.cfg.NodeDebug
	state.Log = s.log
	state.Provider = s.scriptProvider
	state.World = s.worldVars
	state.Configs = s.configsView
	state.Inv = s.invLookup
	state.LocOps = s.locOps
	state.Npcs = s.npcLookup
	state.PlayerLookup = s
	state.LineValidator = s.scriptLineValidator()

	switch t := target.(type) {
	case nil:
		// No secondary pointer.
	case script.ActivePlayer:
		// TS: self=Player, target=Player → _activePlayer2 = target,
		// PtrActivePlayer2 (ScriptRunner.ts:84-87).
		state.Self2 = t
		state.Pointers |= script.PtrActivePlayer2
	case script.ActiveNpc:
		state.ActiveNpc = t
		state.Pointers |= script.PtrActiveNpc
	case script.ActiveLoc:
		state.ActiveLoc = t
		state.Pointers |= script.PtrActiveLoc
	case script.ActiveObj:
		state.ActiveObj = t
		state.Pointers |= script.PtrActiveObj
	}

	return state
}

// runScript initialises a ScriptState for a fresh invocation and routes
// the result via resumeOrFinish. Safe to call with a nil scriptFile
// (no-op) so callers don't have to nil-check the trigger lookup.
//
// If the script suspends (Execution == Suspended), the state is stored
// on the active player and the tick loop will resume it when the
// player's delay expires via processActiveScripts.
//
// NAI-39: target is the secondary-entity binding for triggers that
// dispatch through an active_player2 / active_npc / active_loc /
// active_obj slot. Pass nil when there is no secondary binding (the
// common case — engine-dispatched timers, queue runs, login).
func (s *Server) runScript(
	sf *script.ScriptFile,
	self script.ActivePlayer,
	target any,
	trigger script.ServerTriggerType,
	protect bool,
	intArgs []int,
	stringArgs []string,
) {
	if sf == nil {
		return
	}
	// Protected-access guard — TS Player.runScript (Player.ts:2094):
	//   if (!force && protect && (this.protect || this.delayed)) return -1;
	// A fresh protected script cannot acquire protected access while the
	// player already holds it (a protected script suspended on a chat/
	// choice dialogue keeps protectedScriptActive() true) or is delayed.
	// Resumes bypass runScript — they call resumeOrFinish directly, the
	// force=true path — so no `force` parameter is needed here. Without
	// this guard an opheld/opheldu/opheldt/if_button/inv_button fired
	// mid-dialogue would execute, enabling item dupes against the
	// consume-after-yield content pattern (drop the input during the
	// dialogue; the post-resume inv_del removes nothing but the reward
	// is still granted). The immediate-run handlers reach this method
	// without an upstream CanAccess gate, so the guard lives here.
	if protect {
		if p, ok := self.(*Player); ok && (p.protectedScriptActive() || p.delayed) {
			return
		}
	}
	state := s.buildPlayerScriptState(sf, self, target, trigger, protect, intArgs, stringArgs)
	// TS Player.ts:2103 — set this.protect = true at the start of a
	// protected script execution. The post-Execute clear lives in
	// resumeOrFinish so that the re-set/preserve logic for
	// Suspended/PauseButton/CountDialog can read state.Pointers&PAP at
	// dispatch. NAI-111-D1.
	if protect {
		if p, ok := self.(*Player); ok {
			p.protect = true
		}
	}
	s.resumeOrFinish(state, self, protect)
}

// releaseProtected applies script.ReleaseProtected: the pointers go, and the
// protect flag of each player they were held on is cleared.
func releaseProtected(state *script.ScriptState) {
	primary, secondary := state.ReleaseProtected()
	if p, ok := primary.(*Player); ok {
		p.protect = false
	}
	if p, ok := secondary.(*Player); ok {
		p.protect = false
	}
}

// runScriptDiscardingSuspend is TS Player.runScript(script, true)
// (Player.ts:2170-2199 @1d25566c) called on its own, the way
// Player.processWalktrigger does. executeScript is runScript PLUS the
// bookkeeping that parks a suspended script on its player, npc or the world
// queue; a bare runScript has none of it. A walktrigger that suspends
// (p_delay and the like) therefore takes effect up to that point — the
// player IS delayed — and its continuation is simply dropped.
//
// goscape ran walktriggers through runScript/resumeOrFinish, which stored
// the suspended script as the player's activeScript and resumed it later.
func (s *Server) runScriptDiscardingSuspend(sf *script.ScriptFile, p *Player, trigger script.ServerTriggerType) {
	if sf == nil {
		return
	}
	// `if (!force && protect && (this.protect || this.delayed)) return -1;`
	if p.protectedScriptActive() || p.delayed {
		return
	}
	state := s.buildPlayerScriptState(sf, p, nil, trigger, true, nil, nil)
	p.protect = true
	if err := s.executeScript(state, p); err != nil {
		s.logScriptExecuteError("script execute error", state, err, "username", p.Username())
		s.handlePlayerScriptError(state, p, err)
	}
	// `if (protect) this.protect = false;` plus the pointer-driven clears.
	p.protect = false
	releaseProtected(state)
	if state.Execution == script.Finished || state.Execution == script.Aborted {
		script.Release(state)
	}
	// Any other state: not stored anywhere.
}

// resumeOrFinish is the shared post-Execute handler for both fresh runs
// (from runScript) and resumed runs (from processActiveScripts). It
// drives the state-store / state-clear decision in one place so the
// tick loop doesn't need to type-assert back to *Player.
//
// It is TS Player.executeScript(script, protect, force) from the point where
// runScript has decided to run (Player.ts:2171-2227 @1d25566c):
//
//	if (protect) { script.pointerAdd(ProtectedActivePlayer); this.protect = true; }
//	const state = ScriptRunner.execute(script);
//	if (protect) { this.protect = false; }
//	if (script.pointerGet(ProtectedActivePlayer) && script._activePlayer) {
//	    script.pointerRemove(ProtectedActivePlayer); script._activePlayer.protect = false;
//	}
//	(the same for ProtectedActivePlayer2 / _activePlayer2)
//	... and, suspended on a player:
//	script.activePlayer.activeScript = script;
//	script.activePlayer.protect = protect;
//
// protect is the caller's argument: what the trigger grants for a fresh run,
// true for every resume of a script suspended on a player.
//
// goscape kept the protected pointers on a suspended state and derived the
// player's protect flag from them. RUN against the reference
// (tools/serverdiff/ts/lift/protect.ts) that is wrong wherever something
// other than the player resumes the script: after world_delay or npc_delay a
// protected varp or inv write aborts the script there ("pop_varp %mcannon
// requires protected access") and went through here; p_finduid of the
// script's own player takes the canAccess path there (0 while the player has
// a modal open) and the short cut here (1); and the SECONDARY pointer does
// not survive a p_delay there.
func (s *Server) resumeOrFinish(state *script.ScriptState, self script.ActivePlayer, protect bool) {
	runner, _ := self.(*Player)
	// TS Player.executeScript (Player.ts:2209-2214 @fba2f4a3):
	//
	//	// clear weakqueue here instead of later so weakqueues added by resumed
	//	// script arent dropped in closeModal
	//	if (script === this.activeScript && (this.modalState & ModalState.MAIN) === ModalState.NONE) {
	//	    this.weakQueue.clear();
	//	}
	if runner != nil && runner.activeScript == state && runner.modalState&modalStateMain == modalStateNone {
		runner.clearWeakQueue()
	}
	if protect {
		state.GrantProtected(false)
		if runner != nil {
			runner.protect = true
		}
	}
	if err := s.executeScript(state, self); err != nil {
		// 2e3bcf43 (254 pin-advance): TS ScriptRunner.ts logs the player
		// error console line by username only —
		// `printError("Player script error - username:${username}")` —
		// the 244-era pid attr is gone. Goscape folds this into the
		// structured warn log attrs via the variadic extra path. Nil
		// guard mirrors handlePlayerScriptError's (production callers
		// always pass a live player; defensive only).
		var extra []any
		if self != nil {
			extra = []any{"username", self.Username()}
		}
		s.logScriptExecuteError("script execute error", state, err, extra...)
		s.reportScriptError(state, err, self, nil)
		// NAI-55: fall through. script.Execute sets state.Execution =
		// Aborted on every error path (pkg/script/runner.go:54-83),
		// so the switch routes via OnScriptFinishedOrAborted —
		// match-guarded, identical to a clean Aborted. Mirrors TS
		// ScriptRunner.execute setting state.execution = ABORTED on
		// throw (ScriptRunner.ts:228), then Player.executeScript
		// re-entering the (script === this.activeScript) guard
		// (Player.ts:2143-2148). Closes NAI-54-F1.
	}
	// `if (protect) this.protect = false;` — only then: an unprotected run
	// (a soft timer, if_close, a debugproc) leaves the flag of a player who
	// is waiting in a protected script alone.
	if protect && runner != nil {
		runner.protect = false
	}
	releaseProtected(state)
	switch state.Execution {
	case script.Finished, script.Aborted:
		// NAI-54: TS Player.ts:2143-2148 — only nulls activeScript when
		// state matches, and additionally fires CloseModal(false) on
		// no-MAIN-modal. Both behaviors live in OnScriptFinishedOrAborted.
		self.OnScriptFinishedOrAborted(state)
		// PERF-3: terminal — the identity guard above has already cleared
		// any matching activeScript, so the state is provably
		// unreferenced; recycle its stack buffers. Suspend arms must
		// never do this.
		script.Release(state)
	case script.Suspended, script.PauseButton, script.CountDialog:
		// TS Player.executeScript (Player.ts:2216-2218 @1d25566c):
		//
		//	script.activePlayer.activeScript = script;
		//	script.activePlayer.protect = protect;
		//
		// script.activePlayer is the operand-resolved player of the
		// suspending instruction, NOT necessarily the player who ran the
		// script: after `.p_delay(4)` (pvp_dragon_spear.rs2) or `.p_delay(1)`
		// (gnomeball_pass.rs2) the continuation belongs to the DELAYED
		// player, who resumes it when their delay ends. goscape parked it on
		// the runner, who is not delayed and so resumed it on the very next
		// tick — and sat protected (input dropped) in between.
		holder := state.SuspendPlayer()
		if holder == nil {
			holder = self
		}
		holder.StoreActiveScript(state)
		// `script.activePlayer.protect = protect`: an assignment, of the
		// run's own argument — false after an unprotected run that took
		// the player with p_finduid and delayed them.
		if p, ok := holder.(*Player); ok {
			p.protect = protect
		}
	case script.WorldSuspended:
		// NAI-37 T10 / NAI-155: player-bound script suspended to world
		// queue. Pop the wakeup-tick (pushed before WORLD_DELAY — see
		// handlers_server.go:87-108) and enqueue.
		//
		// Clear p.activeScript (via self.ClearActiveScript) BEFORE
		// enqueue. TS Player.executeScript:2135-2136 does NOT assign
		// script.activePlayer.activeScript in the WORLD_SUSPENDED arm —
		// neither does it set this.protect — so the player's protect
		// boolean remains false during the world-queue wait window.
		// Goscape's NAI-44 divergence (hold the pointer for "safe
		// resume") was incorrect: it made protectedScriptActive() return
		// true for the entire wait window, blocking CanAccess and all
		// interactions. The resume gate (tick.go:281) is doubly guarded
		// (non-nil AND Execution==Suspended), so a nil activeScript
		// produces no false-resume. Retiring NAI-44-D-WORLDSUSPENDED-HOLD.
		self.ClearActiveScript()
		delay := state.PopInt()
		s.EnqueueWorldScript(state, delay)
	case script.NpcSuspended:
		// TS Player.executeScript (Player.ts:2220-2221):
		//   } else if (state === ScriptState.NPC_SUSPENDED) {
		//       script.activeNpc.activeScript = script;
		// A player-anchored script can carry an ActiveNpc (every opnpc /
		// apnpc trigger does — buildPlayerScriptState binds target → state
		// .ActiveNpc), so NPC_DELAY / NPC_ARRIVEDELAY transition it to
		// NpcSuspended. The continuation is stored ON THE ACTIVE NPC, not
		// the player: Npc.turn() (npc_ai.go:20-25, mirroring Npc.ts:116-118)
		// resumes it when the NPC's delay expires. The player's own
		// activeScript and protect are intentionally left untouched — TS
		// only rebinds activePlayer in the player-suspend else-arm.
		//
		// This was previously dropped by the default arm (whose comment
		// wrongly assumed "player-side scripts cannot reach NpcSuspended").
		// The drop broke every opnpc/apnpc that delays-then-acts on its NPC.
		// Visible symptom: the Strange Plant (triffid) random event —
		// macro_event_triffid.rs2's [opnpc1] pick handler ends with
		// `npc_delay(22); npc_del;`; dropping the continuation left the plant
		// delayed-but-never-deleted, so its hostile ai_timer resumed and
		// attacked the player after they had picked the fruit.
		if holder := state.SuspendNpc(); holder != nil {
			holder.StoreActiveScript(state)
		} else {
			s.logScript.Warn("player script reached NpcSuspended with nil ActiveNpc; dropping",
				"script", state.Script.Name)
		}
	default:
		// Unhandled non-terminal Execution value (Running, or any
		// future-added state). WorldSuspended/NpcSuspended/Suspended/
		// PauseButton/CountDialog all have explicit arms above.
		s.logScript.Warn("script in unsupported execution state",
			"script", state.Script.Name, "execution", state.Execution)
		self.ClearActiveScript()
	}
}

// resumeOrFinishWorld dispatches the post-Execute state for a script
// run from the world-script queue (called by processWorldQueue after
// removing the entry).
//
// Dispatch table mirrors TS World.processWorld (World.ts:530-560):
//   - Finished, Aborted: clean exit (entry already unlink()'d).
//   - WorldSuspended: re-enqueue (self-loop). Pops the wakeup-tick from
//     the script's int stack and re-appends to worldScriptQueue.
//   - Suspended: rebind to state.Self.activeScript (TS L548-549).
//   - NpcSuspended: rebind to state.ActiveNpc.activeScript (TS L550-552).
//   - PauseButton, CountDialog: silent fall-through (TS World.processWorld
//     has no branch for these; matches TS behavior).
//   - default (Running, future-added): warn+drop.
//
// NAI-44 closure of NAI-37-D-WORLDQUEUE-CROSS-CONTEXT-DROP.
func (s *Server) resumeOrFinishWorld(state *script.ScriptState) {
	if err := s.executeScript(state, state.Self); err != nil {
		// 2e3bcf43 (254 pin-advance): TS's username-only printError
		// (`Player script error - username:${username}`) sits in the
		// SHARED catch and fires for any player-anchored script —
		// including world-queue resumes routed through here. The 244-era
		// pid attr is gone.
		var extra []any
		if state.Self != nil {
			extra = []any{"username", state.Self.Username()}
		}
		s.logScriptExecuteError("world script execute error", state, err, extra...)
		// World-queue scripts can be either player- or npc-anchored
		// (resumeOrFinishWorld is the shared post-Execute path for both
		// suspension classes). Route the side-effects on the anchor
		// type. Mirrors TS ScriptRunner.ts:188-213 — the catch block
		// branches on `state.self instanceof Player` /
		// `state.self instanceof Npc` independently of where the script
		// resumed from.
		s.reportScriptError(state, err, state.Self, state.ActiveNpc)
		return
	}
	switch state.Execution {
	case script.Finished, script.Aborted:
		// Clean exit; nothing to do (entry already removed by caller).
		// PERF-3: recycle the terminal state's stack buffers.
		script.Release(state)
	case script.WorldSuspended:
		delay := state.PopInt()
		s.EnqueueWorldScript(state, delay)
	case script.Suspended:
		// TS World.ts:548-549 — bind to script.activePlayer.activeScript.
		// The "(probably not needed)" TS comment notes this case isn't
		// expected from world-queued scripts in practice, but the binding
		// exists for completeness.
		if holder := state.SuspendPlayer(); holder != nil {
			holder.StoreActiveScript(state)
		} else {
			s.logScript.Warn("world-queue script Suspended with nil Self; dropping",
				"script", state.Script.Name)
		}
	case script.NpcSuspended:
		// TS World.ts:550-552 — bind to script.activeNpc.activeScript.
		if holder := state.SuspendNpc(); holder != nil {
			holder.StoreActiveScript(state)
		} else {
			s.logScript.Warn("world-queue script NpcSuspended with nil ActiveNpc; dropping",
				"script", state.Script.Name)
		}
	case script.PauseButton, script.CountDialog:
		// TS World.processWorld (World.ts:530-560) has no branch for these
		// states. request.unlink() at L545 already removed the entry, so
		// they are silently dropped. Match TS by intentionally falling
		// through with no rebind and no warn.
	default:
		// Running, or any future-added Execution value.
		s.logScript.Warn("world-queue script in unexpected execution state",
			"script", state.Script.Name, "execution", state.Execution)
	}
}

// scriptErrorReport is what the catch block of ScriptRunner.execute prints:
// printError's line about the entity the script was STARTED on — nothing for
// a script of nobody — then the console.error lines (ScriptRunner.ts:188-226
// @1d25566c).
func scriptErrorReport(state *script.ScriptState, err error) []string {
	var out []string
	switch {
	case state.OwnerPlayer != nil:
		out = append(out, "Player script error - username:"+state.OwnerPlayer.Username())
	case state.OwnerNpc != nil:
		if n, ok := state.OwnerNpc.(*Npc); ok {
			out = append(out, fmt.Sprintf("NPC script error - nid:%d type:%d", n.nid, n.typeId))
		}
	}
	return append(out, script.ConsoleErrorLines(state, err)...)
}

// logScriptExecuteError emits a structured warn log for a script.Execute
// fault. The Message string is the legacy "[…] script execute error" key
// that existing tests pin (e.g. modules/world/nai128_rat_loot_test.go);
// extending with further fields is purely additive. "report" is what the
// reference prints, line for line (scriptErrorReport).
//
// extra is a variadic slog attr list (key, value, key, value …). The
// player call sites (resumeOrFinish / resumeOrFinishWorld) pass "username"
// to mirror TS ScriptRunner.ts @2e3bcf43:
// `printError("Player script error - username:${username}")` (the 244-era
// pid attr was dropped upstream). NPC and world call sites pass nothing
// extra (TS does not add a username for those paths).
//
// The same report also leaves the process as a ScriptErrorEvent
// (emitScriptError): every script failure is logged here, so this is the one
// place that sees them all.
func (s *Server) logScriptExecuteError(msg string, state *script.ScriptState, err error, extra ...any) {
	report := strings.Join(scriptErrorReport(state, err), "\n")
	attrs := []any{
		"script", state.Script.Name,
		"file", state.Script.FileName,
		"pc", state.PC,
		"err", err,
		"report", report,
	}
	attrs = append(attrs, extra...)
	s.logScript.Warn(msg, attrs...)
	s.emitScriptError(state, err, report)
}

// scriptCPUWarnThreshold is the run time above which a debug-profile world
// reports a script: TS `if (time > 1000)`, in microseconds
// (ScriptRunner.ts:161 @1d25566c).
var scriptCPUWarnThreshold = 1000 * time.Microsecond

// executeScript is script.Execute with the profiling TS ScriptRunner.execute
// does when Environment.node.debugProfile is set (ScriptRunner.ts:132-135,
// 159-169 @1d25566c):
//
//	if (Environment.node.debugProfile) {
//	    const time: number = (performance.now() * 1000 - start) | 0;
//	    if (time > 1000) {
//	        const message: string = `Warning [cpu time]: Script: ${state.script.name}, time: ${time}us, opcount: ${state.opcount}`;
//	        if (state.self instanceof Player) {
//	            state.self.wrappedMessageGame(message);
//	        } else {
//	            printWarning(message);
//	        }
//	    }
//	}
//
// The check sits inside TS's try, after the interpreter loop, so a script
// that throws is not reported. self is the script's subject when that is a
// player; an npc's or the world's script is reported to the log.
//
// With metrics on, the run is also added to the script-cost window
// (worldMetrics.recordScript) — every run, one that throws included: the
// time was spent either way. That part has no TS counterpart.
func (s *Server) executeScript(state *script.ScriptState, self script.ActivePlayer) error {
	if !s.cfg.NodeDebugProfile && s.metrics == nil {
		return script.Execute(state)
	}
	root, opsBefore := scriptRoot(state), state.OpCount
	start := time.Now()
	err := script.Execute(state)
	elapsed := time.Since(start)
	if s.metrics != nil {
		s.metrics.recordScript(root, elapsed, state.OpCount-opsBefore)
	}
	if err != nil {
		return err
	}
	if s.cfg.NodeDebugProfile && elapsed > scriptCPUWarnThreshold {
		message := fmt.Sprintf("Warning [cpu time]: Script: %s, time: %dus, opcount: %d",
			state.Script.Name, elapsed.Microseconds(), state.OpCount)
		if p, ok := self.(*Player); ok && p != nil {
			p.wrappedMessageGame(message)
		} else {
			s.logScript.Warn(message)
		}
	}
	return nil
}

// handlePlayerScriptError applies the TS script-error reaction for a
// player-anchored script: the formatted error, file and stack backtrace are
// sent to the player, then in NodeProduction a graceful logout is triggered
// and loggingOut flagged at once. Mirrors TS ScriptRunner.ts:188-206
// @1d25566c (the `state.self instanceof Player` branch of the catch block).
//
// Every line goes through wrappedMessageGame, as in TS: a long error — an
// opcode name, a message and a path — is broken at the chat box's width
// into several MESSAGE_GAME packets instead of one line the client clips.
//
// In production the player is then sent LOGOUT and marked loggingOut, as
// TS does (see handlePlayerScriptError).
// reportScriptError is the catch of TS ScriptRunner.execute
// (ScriptRunner.ts @1d25566c): the error is the business of the entity the
// script was STARTED for — `state.self` — whoever is running it now.
//
//	if (state.self instanceof Player)   told (and logged out in production)
//	else if (state.self instanceof Npc) removed in production
//
// goscape went by who was running the script: the player whose tick resumed
// it, the npc whose turn resumed it, the active player of a script the world
// queue resumed. RUN (tools/serverdiff/ts/lift/protect.ts): a script a
// player started that throws after npc_delay is the PLAYER's error ("script
// error: pop_varp %mcannon requires protected access" — goscape told nobody,
// and in production removed the npc); one an npc started that throws after
// world_delay or after the player's p_delay is the NPC's (goscape told the
// player, and in production logged them out).
//
// player and npc are who is running it now, for a state that has no owner (a
// fixture's).
func (s *Server) reportScriptError(state *script.ScriptState, err error, player script.ActivePlayer, npc script.ActiveNpc) {
	switch {
	case state.OwnerPlayer != nil:
		s.handlePlayerScriptError(state, state.OwnerPlayer, err)
	case state.OwnerNpc != nil:
		if n, ok := state.OwnerNpc.(*Npc); ok {
			s.handleNpcScriptError(state, n, err)
		}
	case player != nil:
		s.handlePlayerScriptError(state, player, err)
	case npc != nil:
		if n, ok := npc.(*Npc); ok {
			s.handleNpcScriptError(state, n, err)
		}
	}
}

func (s *Server) handlePlayerScriptError(state *script.ScriptState, self script.ActivePlayer, err error) {
	if self == nil {
		return
	}
	mes := self.MessageGame
	if p, ok := self.(*Player); ok {
		mes = p.wrappedMessageGame
	}
	for _, line := range script.PlayerErrorLines(state, err) {
		mes(line)
	}
	if s.cfg.NodeProduction {
		p, ok := self.(*Player)
		if !ok {
			self.RequestLogout() // a fixture's player
			return
		}
		// A script the engine could not finish is a server-side fault, not
		// a player logout.
		p.setCloseReason(closeReasonCodeCrash)
		// TS ScriptRunner.execute, the catch:
		//
		//	state.self.logout();           // NetworkPlayer: writeInner(new Logout())
		//	state.self.loggingOut = true;
		//
		// The LOGOUT packet is written here and now, behind the error's
		// messages, and the player is marked as leaving. It is NOT a logout
		// request: processLogouts does not answer it with the
		// p_preventlogout message, and when it removes the player it writes
		// LOGOUT again if the client is still there (World.removePlayer).
		// goscape used to set requestLogout and send the packet at removal
		// only — ticks later for a player who cannot leave yet.
		p.logout()
		p.markLoggingOut(eventspb.LogoutEvent_REASON_SERVER_ERROR)
	}
}

// handleNpcScriptError applies the TS-faithful script-error reaction for an
// npc-anchored script: in NodeProduction the npc is despawned immediately
// (duration=0). Mirrors TS ScriptRunner.ts:207-213 (the
// `state.self instanceof Npc` branch). Non-production runs are a structured
// log-only no-op — the logging happens at the caller via
// logScriptExecuteError so the despawn site stays focused on the
// production-only side-effect.
//
// script-core-1 closure (NPC arm).
func (s *Server) handleNpcScriptError(_ *script.ScriptState, n *Npc, _ error) {
	if n == nil {
		return
	}
	if s.cfg.NodeProduction {
		s.removeNpc(n, 0)
	}
}
