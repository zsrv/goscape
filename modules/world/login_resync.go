package world

import (
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/script"
)

// sendUpdatePid writes one UPDATE_PID packet. Mirrors TS
// UpdatePidEncoder (`buf.p2(message.uid)`); TS passes p.slot at
// Player.ts:495 via `new UpdatePid(this.slot)` — slot is the int
// field, not the composed uid. NAI-182.
func sendUpdatePid(p *Player, slot int) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(slot))
	p.writeOut(gameserver.OpUpdatePid, buf.Bytes())
}

// sendResetClientVarCache writes one RESET_CLIENT_VARCACHE packet
// (0-byte payload). NAI-182.
func sendResetClientVarCache(p *Player) {
	p.writeOut(gameserver.OpResetClientVarCache, nil)
}

// sendResetAnims writes one RESET_ANIMS packet (0-byte payload). NAI-182.
func sendResetAnims(p *Player) {
	p.writeOut(gameserver.OpResetAnims, nil)
}

// onLogin is TS Player.onLogin (Player.ts:472-514 @e1dea19f): the packets a
// player who has just been given a slot is sent, in TS's order, then the
// [login] script.
//
//	REBUILD_NORMAL
//	CHAT_FILTER_SETTINGS
//	UPDATE_IGNORELIST([])        only without a friends server
//	IF_CLOSE
//	UPDATE_PID
//	RESET_CLIENT_VARCACHE
//	VARP_SMALL / VARP_LARGE for every transmitted varp
//	RESET_ANIMS
//	whatever the [login] script writes
//
// TS's write() puts each packet on the socket as it is called
// (Player.ts:2161-2167, NetworkPlayer.ts:191-232), so this is the wire
// order. This pin has no FRIENDLIST_LOADED packet.
func onLogin(s *Server, p *Player) {
	// `this.buildArea.rebuildNormal()`. A new player's origin is -1, so the
	// reload test always fires: REBUILD_NORMAL is the first game packet a
	// client receives. processInfo calls rebuildNormal again later this
	// tick and finds nothing to do unless the [login] script moved the
	// player out of the area.
	p.buildArea.rebuildNormal()

	sendChatFilterSettings(p, p.publicChat, p.privateChat, p.tradeDuel)

	// "todo: exact order" upstream (Player.ts:489-492):
	//
	//	if (!Environment.FRIEND_SERVER) {
	//	    this.write(new UpdateIgnoreList([]));
	//	}
	//
	// s.friendsClient is non-nil iff FriendsServerEnabled and the client
	// dialed. goscape used to leave this packet out on the grounds that a
	// friends server is always there; a world configured without one sends
	// it, as TS does.
	if s.friendsClient == nil {
		sendUpdateIgnoreList(p, nil)
	}

	// `this.write(new IfClose())` — unconditional, whatever the modal
	// state.
	p.writeOut(gameserver.OpIfClose, nil)

	// `new UpdatePid(this.slot)` (Player.ts:495).
	sendUpdatePid(p, p.slot)
	sendResetClientVarCache(p)
	if s.varpTypes != nil {
		for i, vt := range s.varpTypes.Configs {
			if vt != nil && vt.Transmit {
				p.writeVarp(i, p.varps[i])
			}
		}
	}
	sendResetAnims(p)

	// DEVIATION SEC1-D1: TS has no per-player catch here (a throw reaches
	// cycle()'s catch and the process exits). goscape contains the panic
	// to this player: recoverPlayer logs, flags requestLogout and closes
	// the socket, so one corrupt save/script cannot take the world down.
	// Closure so the deferred recover runs per player.
	if s.scriptProvider != nil {
		func() {
			defer recoverPlayer(p, "loginTrigger", s.logTick)
			sf := s.scriptProvider.GetByTrigger(script.TriggerLogin, -1, -1)
			s.runScriptFn(sf, p, nil, script.TriggerLogin, true, nil, nil)
		}()
	}

	// `this.lastStepX = this.x - 1; this.lastStepZ = this.z;` — an
	// imaginary previous step from the west, so followX/Z reads a valid
	// coord before the player takes a first step. A follower's
	// pathToPathingTarget reads the leader's followX/Z; without this a
	// stationary just-logged-in leader has (-1, -1) and followers walk
	// south-west (NAI-174).
	p.lastStepX = p.x - 1
	p.lastStepZ = p.z

	// `this.isActive = true;` — the last statement of Player.onLogin. Until
	// here the player has a slot and stands in its zone but is not valid
	// (Player.isValid ends in Entity.isValid, the flag): the [login] script
	// above runs with a player that the zone's "safe" player list leaves
	// out and that no interaction accepts as a target. goscape used to set
	// the flag when the slot was given.
	p.active = true
}

// onReconnect runs the resync sequence for a player whose session a
// reconnecting client has just taken over (reconnectPlayer). Mirrors TS
// Player.onReconnect (Player.ts:516-558 @e1dea19f).
func onReconnect(s *Server, p *Player) {
	// (a) RESET_CLIENT_VARCACHE
	sendResetClientVarCache(p)

	// (b) varp transmit-loop
	if s.varpTypes != nil {
		for i, vt := range s.varpTypes.Configs {
			if vt != nil && vt.Transmit {
				p.writeVarp(i, p.varps[i])
			}
		}
	}

	// (c) `this.buildArea.clear(true); this.buildArea.rebuildNormal(true);`
	// clear(true) is a no-op. rebuildNormal(true) writes REBUILD_NORMAL
	// here, between the varps and the reboot timer; p.reconnecting (set by
	// reconnectPlayer) is goscape's `reconnect` argument and is consumed by
	// the call. goscape used to leave it for processInfo, which put the
	// packet after everything else the tick wrote.
	p.buildArea.rebuildNormal()

	// (d) reboot-timer if pending
	if s.shutdownTick != -1 {
		sendUpdateRebootTimer(p, s.shutdownTick-s.currentTick)
	}

	// (e) closeModal() — mirrors TS Player.onReconnect (Player.ts:543).
	// TS calls `this.closeModal()` with no args; the default
	// `clearWeakQueue=true` (Player.ts:741) drops any pre-disconnect
	// QueueWeak entries so the resync starts with a clean weak queue.
	// Per-slot IF_CLOSE dispatch fires only when the player still had a
	// modal open across the disconnect (modalState != None). player-net-2.
	p.CloseModal(true)

	// (f) per-tab IF_SETTAB resync: every tab, whatever it holds —
	//
	//	for (let i = 0; i < this.tabs.length; i++) {
	//	    this.write(new IfSetTab(this.tabs[i], i));
	//	}
	//
	// An unset tab is -1 and goes out as 0xFFFF. goscape used to leave out
	// a tab that holds component 0.
	for tab, com := range p.tabs {
		p.IfSetTab(com, tab)
	}

	// (g) refreshInvs — flip every invListener's FirstSeen back to true
	// so the NEXT updateInvs tick re-emits each as UpdateInvFull.
	// Map-value addressability dance mirrors player.go:884-888.
	for _, com := range p.invListenerComs() {
		l := p.invListeners[com]
		l.FirstSeen = true
		p.invListeners[com] = l
	}

	// (h) per-stat UPDATE_STAT for all 21 skills.
	for i := range objtype.PlayerStatCount {
		sendUpdateStat(p, i, int(p.stats[i]), int(p.levels[i]))
	}

	// (i) UPDATE_RUN_ENERGY.
	sendUpdateRunEnergy(p, p.runenergy)

	// (j) RESET_ANIMS.
	sendResetAnims(p)

	// (k) masks |= entitymask | appearance — resync face_entity AND
	// appearance on the next mask block. Mirrors TS Player.onReconnect
	// (Player.ts:554-555). The appearance OR is load-bearing for
	// newly-visible observers post-resync — without it, an appearance
	// change that occurred just before the disconnect (or between login
	// and reconnect) would not propagate, since the mask-block emitter
	// gates the appearance payload on this bit. player-net-3.
	p.masks |= p.entitymask
	p.masks |= rsbuf.MaskAppearance

	// (l) `this.tele = true; this.jump = true;` (Player.ts:557-558) are
	// applied by the caller, reconnectPlayer. `this.moveSpeed =
	// MoveSpeed.INSTANT` (Player.ts:556):
	p.moveSpeed = MoveSpeedInstant
}
