package world

import (
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
)

// sendUpdatePid writes one UPDATE_PID packet. TS UpdatePidEncoder (244):
// p2(pid) pbool(members). TS passes p.pid and p.members at
// Player.ts:501 via `new UpdatePid(this.pid, this.members)` — pid is
// the player's slot/protocol-identity field; members is the player's own
// membership flag. NAI-182; extended in rev-244 B2 Task 3.
func sendUpdatePid(p *Player, pid int, members bool) {
	buf := packet.NewPacket(nil)
	buf.P2(uint16(pid))
	if members {
		buf.P1(1)
	} else {
		buf.P1(0)
	}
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

// onLogin is TS Player.onLogin (Player.ts:478-520 @3c16994c): the packets a
// player who has just been given a pid is sent, in TS's order, then the
// [login] script.
//
//	REBUILD_NORMAL
//	CHAT_FILTER_SETTINGS
//	UPDATE_IGNORELIST([])      only without a friends server
//	IF_CLOSE
//	UPDATE_PID                 (TS UpdateUid192 at this pin)
//	RESET_CLIENT_VARCACHE
//	VARP_SMALL / VARP_LARGE for every transmitted varp
//	RESET_ANIMS
//	whatever the [login] script writes
//
// There is no FRIENDLIST_LOADED in the burst at this pin; later revisions
// add it. TS's write() puts each packet on the socket as it is called
// (Player.ts:2160-2166), so this is the wire order.
func onLogin(s *Server, p *Player) {
	// `this.buildArea.rebuildNormal()`. A new player's origin is -1, so the
	// reload test always fires: REBUILD_NORMAL is the first game packet a
	// client receives. processInfo calls rebuildNormal again later this
	// tick and finds nothing to do unless the [login] script moved the
	// player out of the area.
	p.buildArea.rebuildNormal()

	sendChatFilterSettings(p, p.publicChat, p.privateChat, p.tradeDuel)

	// "todo: exact order" upstream (Player.ts:495-498 @3c16994c):
	//
	//	if (!Environment.FRIEND_SERVER) { this.write(new UpdateIgnoreList([])); }
	//
	// The gate mirrors TS Environment.FRIEND_SERVER: s.friendsClient is
	// non-nil iff FriendsServerEnabled and the client dialed. With a friends
	// server nothing is sent here and the relayed lists arrive later;
	// without one the client gets the empty ignore list at once. (goscape
	// used to skip this emit altogether, DEVIATION-NAI-182-D5, on the
	// ground that it always runs with a friends server.)
	if s.friendsClient == nil {
		sendUpdateIgnoreList(p, nil)
	}

	// `this.write(new IfClose())` — unconditional, whatever the modal
	// state.
	p.writeOut(gameserver.OpIfClose, nil)

	// `new UpdateUid192(this.pid, this.members)` — the UPDATE_PID packet.
	sendUpdatePid(p, p.pid, p.members)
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
// Player.onReconnect (Player.ts:522-562 @3c16994c).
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

	// (k) No mask resync at this pin (the FACE_ENTITY / APPEARANCE lines at
	// the end of onReconnect are a later addition).
	// (l) `this.tele = true; this.jump = true;` are applied by the caller,
	// reconnectPlayer. `this.moveSpeed = MoveSpeed.INSTANT` (Player.ts:559
	// @3c16994c):
	p.moveSpeed = MoveSpeedInstant
}
