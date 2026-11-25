package world

import "github.com/zsrv/goscape/pkg/script"

// Phase drivers.
//
// Production runs the player turn player-major: Server.processPlayers calls
// processPlayerTurn once per player, and each player does ALL of their
// steps before the next player starts (TS World.processPlayers). The
// methods below run ONE step of that turn for every player. They exist only
// so that tests can exercise a step in isolation; nothing in production
// calls them, and no test should rely on the cross-player order they imply.

// processActiveScripts: delay expiry + suspended-script resume + queues.
func (s *Server) processActiveScripts() {
	for _, p := range s.snapshotPlayers() {
		func(p *Player) {
			defer recoverPlayer(p, "processActiveScripts", s.log)
			s.resumePlayerScript(p)
			s.processPlayerQueue(p)
		}(p)
	}
}

// processPlayerTimers: NORMAL then SOFT timers (skipped while logging out).
func (s *Server) processPlayerTimers() {
	for _, p := range s.snapshotPlayers() {
		func(p *Player) {
			defer recoverPlayer(p, "processPlayerTimers", s.log)
			if p.loggingOut {
				return
			}
			s.processPlayerTimersOf(p, script.TimerNormal)
			s.processPlayerTimersOf(p, script.TimerSoft)
		}(p)
	}
}

// processPlayerEngineQueues: the engine queue.
func (s *Server) processPlayerEngineQueues() {
	for _, p := range s.snapshotPlayers() {
		func(p *Player) {
			defer recoverPlayer(p, "processPlayerEngineQueues", s.log)
			s.processPlayerEngineQueue(p)
		}(p)
	}
}

// processPlayerFacing: setFaceEntity (TS World.ts:707-708 @2e3bcf43; this
// pin has no reorientEntity in the turn).
func (s *Server) processPlayerFacing() {
	for _, p := range s.snapshotPlayers() {
		p.setFaceEntity()
	}
}

// processInteractionsPreMove: the part of processInteraction before movement.
func (s *Server) processInteractionsPreMove() {
	for _, p := range s.snapshotPlayers() {
		func(p *Player) {
			defer recoverPlayer(p, "processInteractionPreMove", s.log)
			p.processInteractionPreMove()
		}(p)
	}
}

// processInteractions: the part of processInteraction after movement.
func (s *Server) processInteractions() {
	for _, p := range s.snapshotPlayers() {
		func(p *Player) {
			defer recoverPlayer(p, "processInteractionPostMove", s.log)
			p.processInteractionPostMove()
		}(p)
	}
}

// processValidateDistanceWalked: the jump-snap at the end of the turn.
func (s *Server) processValidateDistanceWalked() {
	for _, p := range s.snapshotPlayers() {
		if p.masks&MaskExactMove == 0 {
			p.validateDistanceWalked()
		}
	}
}
