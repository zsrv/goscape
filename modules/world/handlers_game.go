package world

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"
	"uuid"

	jstring "github.com/zsrv/goscape/pkg/util/jstring"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/zsrv/goscape/pkg/coordgrid"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/eventspb"
	"github.com/zsrv/goscape/pkg/io/packet"
	gameclient "github.com/zsrv/goscape/pkg/io/protocol/game/client"
	"github.com/zsrv/goscape/pkg/io/protocol/revision"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/pathfinder/loc"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/script"
	"github.com/zsrv/goscape/pkg/telemetry"
	"github.com/zsrv/goscape/pkg/util/jsnum"
	"github.com/zsrv/goscape/pkg/util/random"
	"github.com/zsrv/goscape/pkg/wordenc/wordpack"
)

// gameHandler handles one decoded client packet. It is the Go form of TS
// ClientGameMessageHandler.handle(message, player): boolean
// (network/game/client/ClientGameMessageHandler.ts @1d25566c).
//
// handled is that boolean, path for path: false where the TS handler returns
// false — the packet was refused (a delayed player, a component that is not
// visible, an item that is not in the slot, ...) — and true where it returns
// true. Its one consumer is the per-tick packet accounting in readPacket,
// exactly as in TS, where NetworkPlayer.read() is the only caller of handle().
// goscape-only guards with no TS counterpart (a fixture without a Server, a
// payload shorter than the packet table says it is) report false.
//
// DEVIATION U08-D2 (deliberate): a variable-length packet shorter than its
// decoder reads. TS decodes every packet out of one static buffer shared by
// all players (NetworkPlayer.inBuf, NetworkPlayer.ts:82, filled at :129-130)
// and its decoders read their fixed fields without looking at the length, so
// for a short packet they read on into whatever the buffer still holds from
// the packet before it — any player's. Run under bun against the pinned
// decoders: an empty MOVE_GAMECLICK decodes to the previous packet's first
// five bytes as its ctrl flag and start tile; a 1-byte MESSAGE_PUBLIC takes
// its effect from the previous packet's second byte; a 3-byte
// MESSAGE_PRIVATE takes five bytes of its recipient from it; a CLIENT_CHEAT
// with no terminator runs on through the old bytes to the next newline. The
// handler then acts on that. goscape does not reproduce it — it would act on
// another player's bytes — and each handler is given exactly its own
// payload: the three packets with fixed fields are dropped (handled ==
// false) when shorter than those fields, and an unterminated cheat is read
// to the end of what was sent. Only the four variable-length packets with a
// decoder that reads fixed fields can be short at all (MOVE_*, MESSAGE_PUBLIC,
// MESSAGE_PRIVATE, CLIENT_CHEAT); a fixed-length packet always arrives with
// the table's length, so the length guards in the other handlers are
// unreachable from the wire.
//
// err is a real failure — the connection cannot go on — and is NOT the same
// thing as handled == false: a refused packet is ordinary play. No handler
// returns one today; a payload that cannot be decoded panics in pkg/io/packet
// and is recovered per player by the tick (recoverPlayer), the counterpart of
// the try/catch around TS World.processClientsIn.
type gameHandler func(p *Player, payload []byte) (handled bool, err error)

// gameHandlers is indexed by decrypted game opcode. An entry is set for
// exactly the packets TS ClientGameProtRepository binds a decoder for (every
// bind there has a handler too, at every pin). Nil means the packet is in the
// table (gameclient.Ops) but TS has no decoder for it — NO_TIMEOUT,
// MAP_BUILD_COMPLETE and the ANTICHEAT_* family at this pin: readPacket reads
// and drops it and it counts against no per-tick limit
// (TestGameHandlersMatchTSDecoders pins the set).
var gameHandlers [256]gameHandler

func init() {
	gameHandlers[gameclient.OpcIdleTimer] = handleIdleTimer // IDLE_TIMER

	gameHandlers[gameclient.OpcMoveGameClick] = handleMoveGameClick       // MOVE_GAMECLICK (opClick=false)
	gameHandlers[gameclient.OpcMoveOpClick] = handleMoveOpClick           // MOVE_OPCLICK (opClick=true)
	gameHandlers[gameclient.OpcMoveMinimapClick] = handleMoveMinimapClick // MOVE_MINIMAPCLICK

	gameHandlers[gameclient.OpcClientCheat] = handleClientCheat // CLIENT_CHEAT

	gameHandlers[gameclient.OpcOpNpc1] = handleOpNpc1 // OPNPC1
	gameHandlers[gameclient.OpcOpNpc2] = handleOpNpc2 // OPNPC2
	gameHandlers[gameclient.OpcOpNpc3] = handleOpNpc3 // OPNPC3
	gameHandlers[gameclient.OpcOpNpc4] = handleOpNpc4 // OPNPC4
	gameHandlers[gameclient.OpcOpNpc5] = handleOpNpc5 // OPNPC5

	gameHandlers[gameclient.OpcOpLoc1] = handleOpLoc1 // OPLOC1
	gameHandlers[gameclient.OpcOpLoc2] = handleOpLoc2 // OPLOC2
	gameHandlers[gameclient.OpcOpLoc3] = handleOpLoc3 // OPLOC3
	gameHandlers[gameclient.OpcOpLoc4] = handleOpLoc4 // OPLOC4
	gameHandlers[gameclient.OpcOpLoc5] = handleOpLoc5 // OPLOC5
	gameHandlers[gameclient.OpcOpLocT] = handleOpLocT // OPLOCT
	gameHandlers[gameclient.OpcOpLocU] = handleOpLocU // OPLOCU

	gameHandlers[gameclient.OpcOpNpcT] = handleOpNpcT // OPNPCT
	gameHandlers[gameclient.OpcOpNpcU] = handleOpNpcU // OPNPCU

	gameHandlers[gameclient.OpcOpPlayer1] = handleOpPlayer1 // OPPLAYER1
	gameHandlers[gameclient.OpcOpPlayer2] = handleOpPlayer2 // OPPLAYER2
	gameHandlers[gameclient.OpcOpPlayer3] = handleOpPlayer3 // OPPLAYER3
	gameHandlers[gameclient.OpcOpPlayer4] = handleOpPlayer4 // OPPLAYER4
	gameHandlers[gameclient.OpcOpPlayer5] = handleOpPlayer5 // OPPLAYER5 (254)
	gameHandlers[gameclient.OpcOpPlayerT] = handleOpPlayerT // OPPLAYERT
	gameHandlers[gameclient.OpcOpPlayerU] = handleOpPlayerU // OPPLAYERU

	gameHandlers[gameclient.OpcOpObj1] = handleOpObj1 // OPOBJ1
	gameHandlers[gameclient.OpcOpObj2] = handleOpObj2 // OPOBJ2
	gameHandlers[gameclient.OpcOpObj3] = handleOpObj3 // OPOBJ3
	gameHandlers[gameclient.OpcOpObj4] = handleOpObj4 // OPOBJ4
	gameHandlers[gameclient.OpcOpObj5] = handleOpObj5 // OPOBJ5
	gameHandlers[gameclient.OpcOpObjT] = handleOpObjT // OPOBJT
	gameHandlers[gameclient.OpcOpObjU] = handleOpObjU // OPOBJU

	gameHandlers[gameclient.OpcOpHeld1] = handleOpHeld1 // OPHELD1
	gameHandlers[gameclient.OpcOpHeld2] = handleOpHeld2 // OPHELD2
	gameHandlers[gameclient.OpcOpHeld3] = handleOpHeld3 // OPHELD3
	gameHandlers[gameclient.OpcOpHeld4] = handleOpHeld4 // OPHELD4
	gameHandlers[gameclient.OpcOpHeld5] = handleOpHeld5 // OPHELD5
	gameHandlers[gameclient.OpcOpHeldT] = handleOpHeldT // OPHELDT
	gameHandlers[gameclient.OpcOpHeldU] = handleOpHeldU // OPHELDU

	gameHandlers[gameclient.OpcChatSetmode] = handleChatSetMode     // CHAT_SETMODE
	gameHandlers[gameclient.OpcFriendlistAdd] = handleFriendListAdd // FRIENDLIST_ADD
	gameHandlers[gameclient.OpcFriendlistDel] = handleFriendListDel // FRIENDLIST_DEL
	gameHandlers[gameclient.OpcIgnorelistAdd] = handleIgnoreListAdd // IGNORELIST_ADD
	gameHandlers[gameclient.OpcIgnorelistDel] = handleIgnoreListDel // IGNORELIST_DEL
	gameHandlers[gameclient.OpcReportAbuse] = handleReportAbuse     // REPORT_ABUSE

	// Client event packets (introduced at 254 to replace the EVENT_TRACKING
	// upload; at 274 the EVENT_TRACKING row itself was DELETED from the prot
	// table — TS ClientGameProt.ts @dee467c8 — so its old opcode is now a
	// protocol error like any other unknown opcode).
	gameHandlers[gameclient.OpcEventMouseClick] = handleEventMouseClick         // EVENT_MOUSE_CLICK
	gameHandlers[gameclient.OpcEventMouseMove] = handleEventMouseMove           // EVENT_MOUSE_MOVE
	gameHandlers[gameclient.OpcEventAppletFocus] = handleEventAppletFocus       // EVENT_APPLET_FOCUS
	gameHandlers[gameclient.OpcEventCameraPosition] = handleEventCameraPosition // EVENT_CAMERA_POSITION

	gameHandlers[gameclient.OpcMessagePrivate] = handleMessagePrivate // MESSAGE_PRIVATE
	gameHandlers[gameclient.OpcMessagePublic] = handleMessagePublic   // MESSAGE_PUBLIC

	gameHandlers[gameclient.OpcResumePauseButton] = handleResumePauseButton  // RESUME_PAUSEBUTTON
	gameHandlers[gameclient.OpcResumePCountdialog] = handleResumeCountDialog // RESUME_P_COUNTDIALOG

	gameHandlers[gameclient.OpcCloseModal] = handleCloseModal               // CLOSE_MODAL
	gameHandlers[gameclient.OpcTutorialClickSide] = handleTutorialClickSide // TUTORIAL_CLICKSIDE

	gameHandlers[gameclient.OpcIfButton] = handleIfButton                 // IF_BUTTON
	gameHandlers[gameclient.OpcInvButton1] = invButtonHandler(1)          // INV_BUTTON1
	gameHandlers[gameclient.OpcInvButton2] = invButtonHandler(2)          // INV_BUTTON2
	gameHandlers[gameclient.OpcInvButton3] = invButtonHandler(3)          // INV_BUTTON3
	gameHandlers[gameclient.OpcInvButton4] = invButtonHandler(4)          // INV_BUTTON4
	gameHandlers[gameclient.OpcInvButton5] = invButtonHandler(5)          // INV_BUTTON5
	gameHandlers[gameclient.OpcInvButtonD] = handleInvButtonD             // INV_BUTTOND
	gameHandlers[gameclient.OpcIfPlayerDesign] = handleIfPlayerDesignGame // IF_PLAYERDESIGN
}

// handleResumePauseButton is the package-level adapter that wires the
// []byte-payload gameHandlers dispatch into the Server method of the
// same name (see resume_dialog.go). Looks up the Server via
// p.client.server, matching existing handlers in this file.
func handleResumePauseButton(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	return p.client.server.handleResumePauseButton(p, packet.NewPacket(payload))
}

func handleResumeCountDialog(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	return p.client.server.handleResumeCountDialog(p, packet.NewPacket(payload))
}

// handleCloseModal handles client opcode 187 (CLOSE_MODAL). Zero-byte
// payload. Sets requestModalClose so processPlayerQueue closes the modal
// before queue scripts run this tick.
// Mirrors TS CloseModalHandler.ts — the modal is NOT closed directly here.
func handleCloseModal(p *Player, _ []byte) (bool, error) {
	p.requestModalClose = true
	return true, nil
}

func handleTutorialClickSide(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	return p.client.server.handleTutorialClickSide(p, payload)
}

// handleIfButton is the package-level adapter that wires the []byte-payload
// gameHandlers dispatch into the Server method of the same name
// (see handler_interface.go). Looks up the Server via p.client.server.
func handleIfButton(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	return p.client.server.handleIfButton(p, payload)
}

// invButtonHandler returns the gameHandlers adapter for INV_BUTTON<n>
// (n=1..5). Looks up the Server via p.client.server, matching handleIfButton
// and the other Server-method adapters in this file. Replaces five
// byte-identical handleInvButton1..5 adapters that differed only by the
// trailing int literal passed to (*Server).handleInvButton.
func invButtonHandler(n int) gameHandler {
	return func(p *Player, payload []byte) (bool, error) {
		if p.client == nil || p.client.server == nil {
			return false, nil
		}
		return p.client.server.handleInvButton(p, payload, n)
	}
}

func handleInvButtonD(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	return p.client.server.handleInvButtonD(p, payload)
}

func handleIfPlayerDesignGame(p *Player, payload []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	return p.client.server.handleIfPlayerDesign(p, payload)
}

// handleIdleTimer is IDLE_TIMER (opcode 146). The Java client sends it after
// 4500 idle input-cycles; TS IdleTimerHandler sets requestIdleLogout=true so
// the next processLogouts pass tears the player down (unless NODE_DEBUG, which
// keeps developers logged in). Mirrors Engine-TS IdleTimerHandler.ts:8-12.
//
// M23: previously routed to a no-op, so idle clients were never logged
// out via their explicit idle signal. requestIdleLogout is consumed by
// processLogouts (tick.go) exactly as the InputTracking kick branch sets it.
func handleIdleTimer(p *Player, _ []byte) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	if !p.client.server.cfg.NodeDebug {
		p.requestIdleLogout = true
		p.setCloseReason(closeReasonCodeTimeout)
	}
	return true, nil
}

// handleMoveGameClick is the dispatch entry for MOVE_GAMECLICK (opcode 63).
func handleMoveGameClick(p *Player, payload []byte) (bool, error) {
	return moveClickInner(p, payload, false, 0)
}

// handleMoveOpClick is the dispatch entry for MOVE_OPCLICK (opcode 167).
func handleMoveOpClick(p *Player, payload []byte) (bool, error) {
	return moveClickInner(p, payload, true, 0)
}

// moveClickInner is the shared move-click implementation for all three
// move opcodes — MOVE_GAMECLICK (63), MOVE_OPCLICK (167), and
// MOVE_MINIMAPCLICK (56) — mirroring TS, which binds all three to a
// single MoveClickHandler (ClientGameProtRepository.ts:125-127).
// Mirrors TS MoveClickHandler.ts:11-57 at the rev-254 pin (rewritten by
// f0ccbe8a).
//
// Wire payload (per TS MoveClickDecoder.ts):
//
//	byte 0:    ctrlHeld (G1, expected 0 or 1)
//	bytes 1-2: startX (G2)
//	bytes 3-4: startZ (G2)
//	bytes 5+:  up to 24 waypoints, each 2 bytes (dx:G1B, dz:G1B)
//	[trailer]: trailingBytes content-irrelevant bytes (14 for minimap
//	           click only — the camera/compass trailer; 0 otherwise).
//	           Mirrors TS MoveClickDecoder.ts:16 offset. The trailer is
//	           not required to be there: it is only subtracted from the
//	           length when the waypoints are counted.
//
// Flow per the pinned handler:
//  1. p.delayed → write UnsetMapFlag (no waypoint clear), no-op (TS L13-16).
//  2. ctrlHeld out of [0,1] OR DistanceToSW(player, start) > 104 →
//     unsetMapFlag (clearWaypoints + write) + clear userPath, no-op
//     (TS L20-25).
//  3. ClearPendingAction — gated on !opClick (TS L26-32 @4c95f87e): a
//     MOVE_OPCLICK is always paired with a following op packet that
//     clears+sets the interaction itself, so clearing here would drop the
//     target in the gap when the per-tick user packet limit splits the pair
//     across ticks.
//  4. tempRun = ctrlHeld; override to 0 if runenergy<100 && ctrlHeld==1
//     (TS L30-35).
//  5. Routefinder on (TS L36-50 @dee467c8): rebuild userPath from the client
//     path and queueWaypoints directly — including a single-tile own-tile
//     click (upstream #100 deleted the click-own-tile AllowRepath.NONE arm,
//     the "I can't reach that!" fix). processWalktrigger fires
//     unconditionally after.
//     Routefinder off (TS L51-54): server-side findPath to the last coord.
//     userPath is NOT touched on this branch (TS-faithful).
func moveClickInner(p *Player, payload []byte, opClick bool, trailingBytes int) (bool, error) {
	if p.client == nil || p.client.server == nil {
		return false, nil
	}
	s := p.client.server

	if p.delayed {
		sendUnsetMapFlag(p)
		return false, nil
	}

	// DEVIATION U08-D2 (see gameHandler): TS MoveClickDecoder.ts:12-14 reads
	// the ctrl flag and the start tile whatever the length, i.e. out of the
	// previous packet's bytes when this one has fewer than five.
	if len(payload) < 5 {
		return false, nil
	}

	r := packet.NewPacket(payload)
	ctrlHeld := int(r.G1())
	startX := int(r.G2())
	startZ := int(r.G2())

	// Validate input (TS L20-25).
	if ctrlHeld < 0 || ctrlHeld > 1 || coordgrid.DistanceToSW(p.x, p.z, startX, startZ) > 104 {
		sendUnsetMapFlag(p)
		p.waypointIndex = -1 // TS Player.unsetMapFlag → clearWaypoints
		p.userPath = nil
		return false, nil
	}

	// TS MoveClickDecoder.ts:16-27 @1d25566c:
	//
	//	const offset = this.prot === ClientGameProt.MOVE_MINIMAPCLICK ? 14 : 0;
	//	const waypoints = (length - buf.pos - offset) / 2;
	//	for (let index = 1; index <= waypoints && index < 25; index++) { ... }
	//
	// The trailer only shortens the waypoint count; it is not a minimum
	// length. A MOVE_MINIMAPCLICK of 5..18 bytes has a count below zero, so
	// the loop does not run and the click is one on its start tile. (goscape
	// required 5 + 14 bytes and dropped anything shorter.)
	waypointCount := max(0, min((len(payload)-5-trailingBytes)/2, 24))
	packed := make([]int, 0, waypointCount+1)
	packed = append(packed, coordgrid.PackCoord(p.level, startX, startZ))
	for range waypointCount {
		ddx := int(r.G1B())
		ddz := int(r.G1B())
		packed = append(packed, coordgrid.PackCoord(p.level, startX+ddx, startZ+ddz))
	}

	p.client.log.Debug("move click", "ctrl_held", ctrlHeld, "dest_packed", packed[len(packed)-1], "op_click", opClick)

	// Clear previous interaction — but not for op-click moves (TS
	// MoveClickHandler.ts:26-32 @4c95f87e, upstream #103): a MOVE_OPCLICK is
	// always paired with a following op packet that clears+sets the
	// interaction itself; clearing here would drop the target in the gap when
	// the per-tick user packet limit splits the pair across ticks.
	if !opClick {
		p.ClearPendingAction()
	}

	// Handle ctrl run (TS L30-35).
	if p.runenergy < 100 && ctrlHeld == 1 {
		p.tempRun = 0
	} else {
		p.tempRun = ctrlHeld
	}

	// Set new path (TS MoveClickHandler.ts:36-54 @dee467c8).
	if s.cfg.NodeClientRoutefinder {
		// Upstream #100 deleted the click-own-tile special case (it set
		// AllowRepath.NONE and froze the player → "I can't reach that!").
		// The client path is now rebuilt into userPath + queued
		// unconditionally, including a single-tile own-tile click.
		p.userPath = append(p.userPath[:0], packed...)
		p.queueWaypoints(p.userPath)
		// TS L50 — fires regardless of opClick or hasWaypoints.
		p.processWalktrigger()
	} else {
		// TS L51-54: server-side pathfind to the clicked destination.
		// userPath deliberately untouched (TS-faithful).
		dest := coordgrid.UnpackCoord(packed[len(packed)-1])
		pf := s.pathfinder()
		if pf == nil {
			// (goscape defensive; TS skips this check)
			p.queueWaypoint(dest.X, dest.Z)
			return true, nil
		}
		route := pf.FindPathPlain(p.level, p.x, p.z, dest.X, dest.Z)
		p.queueWaypoints(routeToPacked(route))
	}

	return true, nil
}

// handleMessagePublic decodes a MESSAGE_PUBLIC packet (opcode 171) and sets
// MaskChat on the sender so the per-tick encoder propagates chat to tracked
// observers via HighDefWithChatOf (NAI-32 Task 3 swap surface).
//
// Wire format (per Client-Java client.java:2903-2909):
//
//	byte 0: color (0..11)
//	byte 1: effect (0=none, 1=wave, 2=scroll)
//	bytes 2+: word-packed text (raw bytes; server transports unchanged,
//	          receiving Java client decodes via WordPack.unpack).
//
// Rights: passed through from p.staffModLevel so staff/admin chat gets
// the priority bit on the receiving client (var15 > 1 in client.java:10520
// routes to addMessage type 1 vs type 2).
func handleMessagePublic(p *Player, payload []byte) (bool, error) {
	// DEVIATION U08-D2 (see gameHandler): TS MessagePublicDecoder.ts:10-11
	// reads colour and effect whatever the length, i.e. out of the previous
	// packet's bytes when this one has fewer than two.
	if len(payload) < 2 {
		return false, nil
	}
	color := int(payload[0])
	effect := int(payload[1])
	rawPacked := payload[2:]

	// TS MessagePublicHandler.ts:14 — gate on socialProtect, color (0..11),
	// effect (0..2), and packed-input length (≤100). Reject silently on any.
	if p.socialProtect || color < 0 || color > 11 || effect < 0 || effect > 2 || len(rawPacked) > 100 {
		return false, nil
	}

	// TS MessagePublicHandler.ts:18-21 — drop chat while muted.
	if !p.mutedUntil.IsZero() && p.mutedUntil.After(time.Now()) {
		return false, nil
	}

	// Unpack raw word-packed text first — needed for both wordenc filtering
	// (TS MessagePublicHandler.ts:26) and audit-log (TS line 32).
	pk := packet.NewPacket(bytes.Clone(rawPacked))
	decoded := wordpack.Unpack(pk, len(rawPacked))

	// Apply WordEnc.filter and repack for the wire — mirrors TS lines 34-39.
	// NewServer always populates s.wordenc; newTestServer injects encfilter.Empty().
	// Tests that construct a Player directly must wire p.client.server = newTestServer(t).
	filtered := p.client.server.wordenc.Filter(decoded)
	out := packet.NewPacket(nil)
	wordpack.Pack(out, filtered)

	// TS-DRIFT-1: clamp rights to min(staffModLevel, 2) per
	// MessagePublicHandler.ts:31 — Rev 244 mod-crown visibility caps the
	// rendered crown level at 2 (any staff level >2 still displays as 2).
	rights := min(int(p.staffModLevel), 2)
	p.Chat(color, effect, rights, out.Bytes())

	// Chat is Kafka-only (documented TS divergence, spec
	// docs/superpowers/specs/2026-07-07-chat-kafka-only-design.md). TS
	// stores player.logMessage (UNFILTERED, MessagePublicHandler.ts:32,
	// BEFORE filter), drains it once per tick (World.ts:630 @2e3bcf43)
	// and persists {session_uuid, coord, message} to public_chat via the
	// friend server (World.ts:1567-1574). goscape emits one
	// PublicChatEvent inline instead — same tuple, same
	// no-session-gate posture ('headless' sessions emit too,
	// World.ts:629-631); the public_chat table and the friends-server
	// audit-log RPC are retired.
	{
		s := p.client.server
		coord := coordgrid.PackCoord(p.level, p.x, p.z)
		telemetry.Get().EmitWorld(&eventspb.WorldEnvelope{
			SchemaVersion: 1,
			EventId:       uuid.New().String(),
			Ts:            timestamppb.Now(),
			WorldId:       int32(s.cfg.NodeID),
			AccountId:     p.accountID,
			Revision:      revision.Expected,
			Profile:       s.cfg.NodeProfile,
			Payload: &eventspb.WorldEnvelope_PublicChat{
				PublicChat: &eventspb.PublicChatEvent{
					Text:        decoded,
					SessionUuid: p.sessionOrHeadless(),
					Coord:       int32(coord),
				},
			},
		})
	}

	// TS MessagePublicHandler.ts:42 — set socialProtect after a successful
	// emit so further chat in the same tick is gated. Reset in processCleanup.
	p.socialProtect = true
	return true, nil
}

// parseDebugprocCoord is the COORD arm of the debugproc parameter loop, TS
// ClientCheatHandler.ts:114-125 @1d25566c:
//
//	const args2 = cheat.split('_');
//	const level = parseInt(args2[0].slice(6));
//	const mx = parseInt(args2[1]);  const mz = parseInt(args2[2]);
//	const lx = parseInt(args2[3]);  const lz = parseInt(args2[4]);
//	params[i] = CoordGrid.packCoord(level, (mx << 6) + lx, (mz << 6) + lz);
//
// The whole cheat is split on '_' — it is not one of the space-separated
// arguments — and the level is whatever follows the cheat's sixth character
// in the first piece (the "0" of "~coord0_50_50_32_32"; for any other
// spelling, usually nothing parseInt can read).
//
// The numbers are JavaScript's. parseInt reads a leading integer and
// accepts 0x ("32abc" is 32, "0x10" is 16); a piece that is missing or
// unreadable is NaN, and NaN goes through the arithmetic as it does in JS:
// `mx << 6` is 0, but `+ lx` with lx NaN makes the whole sum NaN, and
// packCoord's `& 0x3fff` / `& 0x3` turn a NaN into 0. So an unreadable level
// is level 0, an unreadable local coordinate zeroes that whole axis, and a
// cheat with fewer than five pieces still packs what it has.
//
// goscape parsed with strconv.Atoi and its own defaults — level -1 (which
// PackCoord masks to level 3), 0 for each other piece separately, and -1
// for the whole coord when there were fewer than five pieces — under a note
// (NAI-189-D1) that this mirrored TS. Run under bun it did not: for
// "~coord_0_50_50_32_32" TS packs level 0, goscape packed level 3.
func parseDebugprocCoord(cheat string) int {
	parts := strings.Split(cheat, "_")
	piece := func(i int) float64 {
		if i >= len(parts) {
			return math.NaN() // parseInt(undefined)
		}
		return jsnum.ParseInt(parts[i])
	}
	toInt32 := func(f float64) int32 { return int32(uint32(jsnum.ToInt(f))) }

	head := ""
	if len(parts[0]) > 6 {
		head = parts[0][6:]
	}
	level := jsnum.ParseInt(head)
	x := float64(toInt32(piece(1))<<6) + piece(3)
	z := float64(toInt32(piece(2))<<6) + piece(4)
	return coordgrid.PackCoord(int(toInt32(level)), int(toInt32(x)), int(toInt32(z)))
}

// marshalDebugprocArgs walks sf.ParamTypes byte-by-byte, casts each to
// objtype.ScriptVarType, and appends to intArgs or stringArgs per the
// 12 TS arms in ClientCheatHandler.ts:69-140. Missing tokens degrade
// per-TS-arm:
//   - STRING → "" (TS `?? ”`)
//   - INT → 0 (TS `parseInt(v ?? '0', 10) | 0`; radix 10, wrapped to int32)
//   - ByName-lookup arms → -1 (TS `getId(”)` returns -1)
//   - STAT → -1 (TS `PlayerStatMap.get(undefined)` returns undefined)
//
// The COORD arm re-parses rawCheat (TS :114-125); see parseDebugprocCoord.
//
// NAI-189.
func (s *Server) marshalDebugprocArgs(sf *script.ScriptFile, args []string, rawCheat string) ([]int, []string) {
	// TS takes each parameter with `args.shift()` off the cheat's own
	// argument array — split on every single space, so an empty argument
	// (two spaces in a row) is taken like any other and reads as '' / 0 / -1.
	tokens := args
	take := func() string {
		if len(tokens) == 0 {
			return ""
		}
		t := tokens[0]
		tokens = tokens[1:]
		return t
	}

	intArgs := make([]int, 0, len(sf.ParamTypes))
	stringArgs := make([]string, 0, len(sf.ParamTypes))

	for _, pt := range sf.ParamTypes {
		switch objtype.ScriptVarType(pt) {
		case objtype.ScriptVarTypeString:
			stringArgs = append(stringArgs, take())
		case objtype.ScriptVarTypeInt:
			// TS :78-81: `params[i] = parseInt(value ?? '0', 10) | 0`.
			// Radix 10 — "0x10" is 0, not 16 — and `| 0` is ToInt32: what
			// cannot be read is 0, and a value outside int32 wraps
			// ("2147483648" is -2147483648). A missing argument reads as ""
			// here, which is 0 like TS's '0'.
			intArgs = append(intArgs, int(int32(uint32(jsnum.ToInt(jsnum.ParseIntRadix(take(), 10))))))
		case objtype.ScriptVarTypeObj, objtype.ScriptVarTypeNamedObj:
			if t := s.objTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		case objtype.ScriptVarTypeNPC:
			if t := s.npcTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		case objtype.ScriptVarTypeLoc:
			if t := s.locTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		case objtype.ScriptVarTypeSeq:
			if t := s.seqTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		case objtype.ScriptVarTypeStat:
			// TS :103-107: `params[i] = PlayerStatMap.get(name.toUpperCase())`
			// — a Map lookup, so a name that is no stat is `undefined`, not
			// -1 (every other type goes through a getId that returns -1).
			// ScriptState's constructor then files each argument by
			// `typeof arg === 'number'` (ScriptState.ts:135-145): undefined
			// is not a number and goes to the STRING locals. So the script
			// gets NO int for this parameter — the int parameters after it
			// move down one place and the last reads as 0 — and one extra
			// string local, which reads as an unset one.
			//
			// RUN against Engine-TS 1d25566c (tools/serverdiff `debugproc`):
			// `~minstat nosuchstat` drains ATTACK (stat 0) to nothing;
			// `~stat_drain nosuchstat 1 50` drains DEFENCE (stat 1) by 50.
			// With -1 in the slot goscape answered both with "script error:
			// … stat id out of range".
			tok := strings.ToUpper(take())
			if stat, ok := objtype.PlayerStatMap[tok]; ok {
				intArgs = append(intArgs, stat)
			} else {
				stringArgs = append(stringArgs, "")
			}
		case objtype.ScriptVarTypeInv:
			if t := s.invTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		case objtype.ScriptVarTypeCoord:
			// TS :114-125 re-parses the whole cheat by underscore; see
			// parseDebugprocCoord.
			intArgs = append(intArgs, parseDebugprocCoord(rawCheat))
		case objtype.ScriptVarTypeInterface:
			if t := s.componentTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		case objtype.ScriptVarTypeSpotanim:
			if t := s.spotanimTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		case objtype.ScriptVarTypeIdkit:
			if t := s.idkTypes.ByName(take()); t != nil {
				intArgs = append(intArgs, t.ID)
			} else {
				intArgs = append(intArgs, -1)
			}
		default:
			// TS has no default; any unrecognised type leaves the slot at -1.
			intArgs = append(intArgs, -1)
		}
	}

	return intArgs, stringArgs
}

// debugprocScriptName is the test that makes a cheat a debugproc, and the
// script it is then looked up under — TS ClientCheatHandler.ts:60-62
// @1d25566c:
//
//	if (cmd[0] === Environment.node.debugProcChar) {
//	    const script = ScriptProvider.getByName(`[debugproc,${cmd.slice(1)}]`);
//
// `cmd[0]` is ONE character and it is compared with the WHOLE configured
// string, so the comparison can only hold when node_debugproc_char is
// exactly one character long. Configured as "~~" — or as "" — no cheat is a
// debugproc at all: "~~foo" goes on to the ordinary commands, matches none
// and is answered true. And what is cut off the command is that one
// character, whatever the setting's length. (goscape tested a string
// prefix: with "~~" it ran [debugproc,foo] for "~~foo".)
//
// "One character" is one byte here: cmd holds the cheat's bytes, which are
// TS's characters one for one. A setting above U+007F is one character in
// TS and two bytes in this configuration string, and is not matched.
func debugprocScriptName(cmd, char string) (name string, ok bool) {
	if len(char) != 1 || cmd == "" || cmd[0] != char[0] {
		return "", false
	}
	return "[debugproc," + cmd[1:] + "]", true
}

// dispatchDebugproc looks the debugproc script up by the name
// debugprocScriptName gave and runs it via s.runScript with arguments
// marshaled per the script's ParamTypes. Mirrors TS
// ClientCheatHandler.ts:62-148.
//
// args is the cheat's argument array (the lowered input split on every
// space, less the command). rawCheat is the full cheat as typed (needed by
// the COORD arm).
//
// It reports whether the script exists: TS :63-65 is `if (!script) { return
// false; }`, and a script that is found runs and the handler goes on to
// `return true`. ByName misses in the arguments are -1 in their slot and the
// dispatch continues (TS :74-139).
//
// NAI-189.
func (s *Server) dispatchDebugproc(p *Player, scriptName string, args []string, rawCheat string) bool {
	if s.scriptProvider == nil {
		return false
	}
	sf := s.scriptProvider.GetByName(scriptName)
	if sf == nil {
		return false
	}
	intArgs, stringArgs := s.marshalDebugprocArgs(sf, args, rawCheat)
	s.runScript(sf, p, nil, script.TriggerDebugProc, false, intArgs, stringArgs)
	return true
}

// splitCheat is the head of TS ClientCheatHandler.handle
// (ClientCheatHandler.ts:47-48 @1d25566c):
//
//	const args: string[] = cheat.toLowerCase().split(' ');
//	const cmd: string | undefined = args.shift();
//
// The input is lowercased and split on every single space; cmd is the first
// piece (empty when the input is empty or begins with a space) and args the
// rest, empty pieces included. The cheat is a Latin-1 string in TS, so it is
// lowercased as one (jstring.LowerLatin1): strings.ToLower turned every byte
// of 0x80 and above into U+FFFD.
func splitCheat(input string) (cmd string, args []string) {
	args = strings.Split(jstring.LowerLatin1(input), " ")
	return args[0], args[1:]
}

// cheatArgInt is TS tryParseInt(args[i], def) (util/TryParse.ts:11-26): a
// missing argument (undefined) or one parseInt cannot read gives def.
func cheatArgInt(args []string, i, def int) int {
	if i >= len(args) {
		return def
	}
	return parseIntOr(args[i], def)
}

func handleClientCheat(p *Player, payload []byte) (bool, error) {
	r := packet.NewPacket(payload)
	// TS ClientCheatDecoder.decode reads ONLY gjstr() — there is no leading
	// control byte. The Java client sends p1isaac(4), p1(len) [the var-size
	// length prefix consumed by the framing layer], then pjstr(substring(2)).
	// So the payload here is purely the cheat string; reading a G1() first
	// would eat the command's first character.
	//
	// DEVIATION U08-D2 (see gameHandler): Packet.gjstr (Packet.ts:267-276)
	// stops at a newline or at the end of the BUFFER, not of the packet, so
	// a cheat sent without its terminator runs on in TS through whatever the
	// shared buffer still holds. Here the string ends where the payload ends
	// (GJStr drops that last byte, as TS does at the end of its buffer).
	raw := r.GJStrLF()
	// TS ClientCheatHandler.ts:41-51 @1d25566c:
	//
	//	if (message.input.length > 80) { return false; }
	//	const { input: cheat } = message;
	//	const args: string[] = cheat.toLowerCase().split(' ');
	//	const cmd: string | undefined = args.shift();
	//	if (cmd === undefined || cmd.length <= 0) { return false; }
	//
	// The Java client strips the `::` prefix before sending the CLIENT_CHEAT
	// packet, so `raw` never includes it.
	//
	// args is TS's array, element for element: the lowercased input split on
	// EVERY single space, less the command. Two spaces in a row therefore
	// make an empty argument, and a trailing space makes a last argument of
	// "" — both count towards args.length, which is what every command's
	// usage check tests. (goscape used to keep "everything after the first
	// space" as one string and re-split it per command, each a little
	// differently; `::speed ` with a trailing space was a usage error here
	// and sets the speed to 20ms in TS, `::getvar foo bar` looked up the
	// variable "foo bar", and `::locadd` followed by two spaces indexed an
	// empty slice.)
	if len(raw) > 80 {
		return false, nil
	}
	cmd, args := splitCheat(raw)
	if cmd == "" {
		return false, nil
	}
	argInt := func(i, def int) int { return cheatArgInt(args, i, def) }
	// NAI-189-D1 / NAI-REBUILD-ASYNC: the ::rebuild cheat dispatches
	// asynchronously via rebuildWorker; see rebuild_worker.go and the
	// case "rebuild": arm below. Spec
	// docs/superpowers/specs/2026-05-18-rebuild-async-fsnotify-design.md.
	// NAI-190 retired ::reload (TS L149-150). World.reload() is
	// ported as (*Server).Reload(clearInvs bool) error in
	// modules/world/reload.go. Three DEVIATION tags live in the
	// method doc-comment:
	//   D1-GAMEMAP-RE-INJECT — glue-only: TS reads package
	//     singletons, goscape re-injects loc/obj types into the
	//     GameMap struct via SetLocTypes/SetObjTypes.
	//   D2-HALF-SWAP — TS-parity: TS does not roll back on
	//     mid-pipeline errors. Post-step-3 errors leave s.*
	//     partially mutated. Pinned via skip-with-pin in
	//     reload_test.go.
	//   D3-CANDIDATE-VARSHARED-CLOBBER — TS L259-267 clobbers
	//     copied values; mirrored verbatim per true-to-TS gate.
	//   D4-NO-CATEGORYTYPES — goscape has no CategoryType loader;
	//     TS L216 has no analog.
	// NAI-189 retired DEBUGPROC dispatch (TS L59-148). See
	// dispatchDebugproc/marshalDebugprocArgs/parseDebugprocCoord.
	// NAI-188 retired ::speed (TS L154-167). The tickRate
	// package-level const at modules/world/tick.go:15 was promoted
	// to Server.tickRate.
	// NAI-187 retired the admin spawn/interface cluster (locadd /
	// npcadd / openmain).
	// TS ClientCheatHandler.ts:52-54 — addSessionLog tier. Logs every
	// cheat invocation from staffModLevel >= 2 to the MODERATOR session
	// log channel. Ported via Player.AddSessionLog (modules/world/player.go).
	// Join semantics: "Ran cheat" + " " + cheat. NAI-183.
	//
	// TS logs `cheat`, which is the input AS TYPED (`const { input: cheat }
	// = message`); only the args used for dispatch are lowercased
	// (ClientCheatHandler.ts:44-54 @1d25566c). goscape logged the
	// lowercased string.
	if p.staffModLevel >= 2 {
		p.AddSessionLog(LoggerEventTypeModerator, "Ran cheat", raw)
	}

	// TS ClientCheatHandler.ts:56 — developer block. Gated on
	// `!Environment.NODE_PRODUCTION && staffModLevel >= 4`. Goscape
	// reads s.cfg.NodeProduction (modules/world/config.go:43, default
	// false). NAI-183.
	if !p.client.server.cfg.NodeProduction && p.staffModLevel >= 4 {
		// TS ClientCheatHandler.ts:60 — the debugproc test comes BEFORE the
		// fixed-cmd ladder. Cmd-form is `<node_debugproc_char><scriptname>`
		// (default "~scriptname"). NAI-189.
		if scriptName, ok := debugprocScriptName(cmd, p.client.server.cfg.NodeDebugprocChar); ok {
			// The COORD arm splits `cheat` — the input as typed, not the
			// lowercased copy the arguments come from (TS :45, :115).
			return p.client.server.dispatchDebugproc(p, scriptName, args, raw), nil
		}
		switch cmd {
		case "fly":
			// TS L168-175 — toggles between Fly and Smart strategies and
			// emits a MessageGame describing the current state.
			if p.moveStrategy == MoveStrategyFly {
				p.moveStrategy = MoveStrategySmart
			} else {
				p.moveStrategy = MoveStrategyFly
			}
			if p.moveStrategy == MoveStrategyFly {
				p.MessageGame("Changed move strategy: fly")
			} else {
				p.MessageGame("Changed move strategy: smart")
			}
		case "naive":
			// TS L176-183 — toggles between Naive and Smart.
			if p.moveStrategy == MoveStrategyNaive {
				p.moveStrategy = MoveStrategySmart
			} else {
				p.moveStrategy = MoveStrategyNaive
			}
			if p.moveStrategy == MoveStrategyNaive {
				p.MessageGame("Naive move strategy: naive")
			} else {
				p.MessageGame("Naive move strategy: smart")
			}
		case "random":
			// TS L184-186 — primes the AFK event for the next tick.
			p.afkEventReady = true
		case "speed":
			// TS ClientCheatHandler.ts:154-167. NAI-188.
			//   args.length < 1 → "Usage: ::speed <ms>"; return false.
			//   tryParseInt(args.shift(), 20) < 20 → "::speed input was too
			//                     low."; return false.
			//   else            → "World speed was changed to {ms}ms".
			// An argument parseInt cannot read — including the empty one a
			// trailing space leaves — is 20. Per spec §6, no lock: this runs
			// on the tick goroutine, same as the loop that reads s.tickRate.
			if len(args) < 1 {
				p.MessageGame("Usage: ::speed <ms>")
				return false, nil
			}
			speed := argInt(0, 20)
			if speed < 20 {
				p.MessageGame("::speed input was too low.")
				return false, nil
			}
			p.MessageGame(fmt.Sprintf("World speed was changed to %dms", speed))
			p.client.server.tickRate = time.Duration(speed) * time.Millisecond
		case "reload":
			// TS ClientCheatHandler.ts:149-150 — World.reload() default
			// clearInvs=true. NAI-190.
			if err := p.client.server.Reload(true); err != nil {
				// TS dispatches via try/catch on uncaught throws; goscape
				// surfaces explicitly. DEVIATION-NAI-190-D2-HALF-SWAP
				// documents the half-swap risk on post-step-3 errors.
				p.client.server.log.Error("reload cheat failed", "err", err)
				p.MessageGame("Reload failed: see server log.")
			}
			return true, nil
		case "rebuild":
			// TS ClientCheatHandler.ts:151-153 @1d25566c:
			//
			//	player.messageGame('Rebuilding scripts...');
			//	World.rebuild();
			//
			// The line goes to the player who typed the cheat and nobody
			// else, whether or not anything can be rebuilt. The pack runs
			// on rebuildWorker; what it broadcasts is in rebuild_worker.go.
			p.MessageGame("Rebuilding scripts...")
			p.client.server.rebuild()
			return true, nil
		}
	}

	// TS ClientCheatHandler.ts:189 — admin block. Gated on
	// staffModLevel >= 3. NAI-184 T2 added this outer guard and
	// relocated reboot/slowreboot/serverdrop here from the dev block
	// (NAI-183 misclassified them — see spec §2.1).
	if p.staffModLevel >= 3 {
		switch cmd {
		case "reboot":
			// TS L360-364. Production-only via inner && NodeProduction;
			// under default NodeProduction=false, this arm is dead.
			if p.client.server.cfg.NodeProduction {
				p.client.server.rebootTimer(0)
			}
		case "slowreboot":
			// TS L417-425. Production-only via the outer `&& NodeProduction`
			// arm selector; goscape mirrors with an inner `if NodeProduction`.
			// `args.length < 1` → return false; otherwise
			// rebootTimer(ceil(tryParseInt(args[0], 30) * 1000 / 600)) — an
			// argument parseInt cannot read is 30 seconds.
			if p.client.server.cfg.NodeProduction {
				if len(args) < 1 {
					return false, nil
				}
				seconds := argInt(0, 30)
				ticks := int(math.Ceil(float64(seconds) * 1000.0 / 600.0))
				p.client.server.rebootTimer(ticks)
			}
		case "serverdrop":
			// TS L374-376 player.terminate(). No NP gate — fires at >=3
			// regardless of NodeProduction. Closes the TCP conn without
			// removing the player from s.players; the next reconnect hits
			// this player's slot and runs the onReconnect path.
			if p.client != nil && p.client.conn != nil {
				p.client.closeConn()
			}
		case "setstat":
			// TS L453-466 — setstat <skill> <level> via PlayerStatMap.
			if len(args) < 2 {
				return false, nil
			}
			stat, ok := objtype.PlayerStatMap[strings.ToUpper(args[0])]
			if !ok {
				return false, nil
			}
			// TS :466: `player.setLevel(stat, parseInt(args[1]))` — a bare
			// parseInt, not tryParseInt: an argument it cannot read is NaN,
			// and setLevel makes NaN a base and current level of 0 (see
			// setLevelJS), not the level 1 a default of 0 would clamp to.
			p.recordXP(stat, xpByCommand("setstat"), func() {
				p.setLevelJS(stat, jsnum.ParseInt(args[1]))
			})
		case "advancestat":
			// TS L415-431 — zero stats/baseLevels/levels then AddXP to
			// reach `level`. AddXP fires [changestat,X] and [advancestat,X]
			// triggers on level-up.
			if len(args) < 1 {
				return false, nil
			}
			stat, ok := objtype.PlayerStatMap[strings.ToUpper(args[0])]
			if !ok {
				return false, nil
			}
			// TS :480-483:
			//
			//	player.stats[stat] = 0;
			//	player.baseLevels[stat] = 1;
			//	player.levels[stat] = 1;
			//	player.addXp(stat, getExpByLevel(parseInt(args[1])), false);
			//
			// parseInt(args[1]) is NaN when the level is missing or
			// unreadable, and getExpByLevel is a bare array read: it has a
			// value for levels 2..100 and is undefined for everything else
			// (objtype.ExpByLevelJS).
			level := math.NaN()
			if len(args) > 1 {
				level = jsnum.ParseInt(args[1])
			}
			p.recordXP(stat, xpByCommand("advancestat"), func() {
				p.stats[stat] = 0
				p.baseLevels[stat] = 1
				p.levels[stat] = 1
				if xp, ok := objtype.ExpByLevelJS(level); ok {
					// allowMulti=false: the exact xp of the level, whatever
					// node_xp_rate is (M7).
					p.AddXP(stat, xp, false)
				} else {
					// addXp(stat, undefined, false) (Player.ts:1819-1893).
					// Neither `xp < 0` nor `xp == 0` holds for undefined, so
					// neither early exit is taken; `stats[stat] += undefined *
					// 1` stores NaN in the Int32Array as 0; the level stays 1;
					// and the combat-level check that ends addXp runs — on a
					// base level this arm has just set to 1.
					p.recomputeCombatLevel(true)
				}
			})
		case "give":
			// TS L288-302 — give <obj> [count]. Count clamps to
			// [1, 0x7fffffff] (default 1). Routes through Player.InvAdd
			// (the bare entity helper) with assureFullInsertion=false.
			if len(args) < 1 {
				return false, nil
			}
			objType := p.client.server.objTypes.ByName(args[0])
			if objType == nil {
				return false, nil
			}
			count := clampCount(args, 1)
			p.InvAdd(p.client.server.invTypes.Inv, objType.ID, count)
		case "givemany":
			// TS L339-352 — givemany <obj>. Fixed count = 1000.
			if len(args) < 1 {
				return false, nil
			}
			objType := p.client.server.objTypes.ByName(args[0])
			if objType == nil {
				return false, nil
			}
			p.InvAdd(p.client.server.invTypes.Inv, objType.ID, 1000)
		case "minme":
			// TS L432-440 — set every stat to 1 except HITPOINTS=10.
			// TS iterates indices [0, PlayerStatEnabled.length); it does
			// NOT filter on PlayerStatEnabled value. STAT18/STAT19 are
			// reserved/unused so the call has no in-game effect, but
			// TS-fidelity requires the SetStat invocation.
			for i := range objtype.PlayerStatCount {
				level := 1
				if i == objtype.PlayerStatHitpoints {
					level = 10
				}
				p.recordXP(i, xpByCommand("minme"), func() { p.SetStat(i, level) })
			}
		case "locadd":
			// TS L441-452 — admin spawn. Resolves LocType by debugname,
			// spawns a CENTREPIECE_STRAIGHT loc with angle=WEST=0,
			// duration=500 ticks. Mirrors TS:
			//   World.addLoc(new Loc(player.level, player.x, player.z,
			//                        type.width, type.length,
			//                        EntityLifeCycle.DESPAWN, type.id,
			//                        LocShape.CENTREPIECE_STRAIGHT,
			//                        LocAngle.WEST), 500);
			if len(args) < 1 {
				return false, nil
			}
			name := args[0]
			lt := p.client.server.locTypes.ByName(name)
			if lt == nil {
				return false, nil
			}
			l := entitypkg.NewLoc(
				p.level, p.x, p.z,
				lt.Width, lt.Length,
				entitypkg.LifecycleDespawn,
				lt.ID,
				int(loc.ShapeCentrepieceStraight),
				0, // LocAngle.WEST
			)
			p.client.server.AddLoc(l, 500)
			p.MessageGame(fmt.Sprintf("Loc Added: %s (ID: %d)", name, lt.ID))
		case "npcadd":
			// TS L453-463 — admin spawn. Resolves NpcType by debugname,
			// constructs a DESPAWN npc at (p.x, p.z, p.level) with
			// duration=500 ticks. nid is allocated inside s.addNpc
			// (firstSpawn=true). TS has no MessageGame on success.
			// Mirrors TS:
			//   World.addNpc(new Npc(player.level, player.x, player.z,
			//                        type.size, type.size,
			//                        EntityLifeCycle.DESPAWN,
			//                        World.getNextNid(), type.id,
			//                        type.moverestrict, type.blockwalk), 500);
			if len(args) < 1 {
				return false, nil
			}
			name := args[0]
			nt := p.client.server.npcTypes.ByName(name)
			if nt == nil {
				return false, nil
			}
			n := NewNpc(0 /* placeholder; allocated inside addNpc */, nt.ID, p.x, p.z, p.level, nt)
			n.lifecycle = NpcLifecycleDespawn
			_ = p.client.server.addNpc(n, 500, true)
		case "openmain":
			// TS L464-476 — admin interface routing. Resolves
			// ComponentType by debugname, gates on rootLayer == id
			// (only root layers can be main modals), routes through
			// p.OpenMain (which closes chat + side modals and sets
			// refreshModal per TS Player.openMainModal modal-mutex).
			// TS L476: player.openMainModal(type.id).
			if len(args) < 1 {
				return false, nil
			}
			name := args[0]
			ct := p.client.server.componentTypes.ByName(name)
			if ct == nil || ct.RootLayer != ct.ID {
				return false, nil
			}
			p.OpenMain(ct.ID)
		case "openoverlay":
			// TS L530-542 @43e02957 — resolves ComponentType by
			// debugname, gates on rootLayer == id (root layers only,
			// same gate as openmain), routes through p.OpenOverlay
			// (sets p.overlay; IF_OPENOVERLAY flush deferred to
			// encodeOut on overlay != lastOverlay).
			if len(args) < 1 {
				return false, nil
			}
			name := args[0]
			ct := p.client.server.componentTypes.ByName(name)
			if ct == nil || ct.RootLayer != ct.ID {
				return false, nil
			}
			p.OpenOverlay(ct.ID)
		case "closeoverlay":
			// TS L543-544 @43e02957 — player.openOverlay(-1) (clears
			// the old overlay's com listeners, then resets the field).
			p.OpenOverlay(-1)
		case "teleother":
			// TS L377-400 — teleother <username> (production-only via
			// outer arm selector; goscape mirrors with inner NP gate).
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 1 {
				return false, nil
			}
			other := lookupOrReport(p, args[0])
			if other == nil {
				return false, nil
			}
			other.CloseModal(true)
			if !other.CanAccess() {
				p.MessageGame(fmt.Sprintf("%s is busy right now.", args[0]))
				return false, nil
			}
			other.ClearInteraction()
			sendUnsetMapFlag(other)
			other.waypointIndex = -1
			other.TeleJump(p.x, p.z, p.level)
		case "snapshot":
			// TS L477-480 — writes a heap snapshot. TS uses v8's JSON
			// format; goscape uses runtime/pprof.WriteHeapProfile (Go's
			// native heap-profile format). Functional analog —
			// TS-fidelity here is dispatch behavior, not output bytes.
			path := filepath.Join(os.TempDir(), fmt.Sprintf("heap-%d.pprof", time.Now().UnixNano()))
			if f, err := os.Create(path); err == nil {
				if err := pprof.WriteHeapProfile(f); err == nil && p.client.server.log != nil {
					p.client.server.log.Info("heap snapshot written", "path", path)
				}
				f.Close()
			}
		case "setvar":
			// TS L193-246 @43e02957. Not NP-gated. setvar <name> <value>:
			// varbit-FIRST lookup (VarBitType.getByName, L205) — a hit
			// resolves the base varp via VarPlayerType.get(varbit.basevar)
			// and runs the protect gate against it (L209-219); a miss falls
			// through to VarPlayerType.getByName (L221). The original
			// protect block (L228-238) still runs after the branch — on the
			// varbit path with a protected basevar TS literally runs the
			// gate TWICE (idempotent: the 1st pass closes the modal /
			// clears the interaction the 2nd pass re-checks). Mirrored
			// as-is. Write goes through SetVarBit on the varbit path with
			// the VARBIT's debugname in the reply (L240-242), SetVarp +
			// varp debugname otherwise (L244-245).
			if len(args) < 2 {
				return false, nil
			}
			// TS L201: rev-254 moved the int32 clamp ABOVE the lookup.
			value := clampInt32(args, 1)
			var cfg *objtype.VarPlayerType
			varbit := p.client.server.varbitTypes.ByName(args[0])
			if varbit != nil {
				// TS L207 indexes configs[basevar] unguarded and would
				// throw on undefined.protect; Go's nil tolerance folds
				// that into the `if (!varp) return false` reject below.
				cfg = p.varpTypeConfig(varbit.Basevar)
				if cfg != nil && cfg.Protect {
					p.CloseModal(true)
					if !p.CanAccess() {
						p.MessageGame("Please finish what you are doing first.")
						return false, nil
					}
					p.ClearInteraction()
					p.unsetMapFlag()
				}
			} else {
				cfg = p.client.server.varpTypes.ByName(args[0])
			}
			if cfg == nil {
				return false, nil
			}
			if cfg.Protect {
				p.CloseModal(true)
				if !p.CanAccess() {
					p.MessageGame("Please finish what you are doing first.")
					return false, nil
				}
				p.ClearInteraction()
				p.unsetMapFlag()
			}
			if varbit != nil {
				p.SetVarBit(varbit.ID, int32(value))
				p.MessageGame(fmt.Sprintf("set %s: to %d", varbit.DebugName, value))
			} else {
				p.SetVarp(cfg.ID, int32(value))
				p.MessageGame(fmt.Sprintf("set %s: to %d", cfg.DebugName, value))
			}
		case "setvarother":
			// TS L247-279 @43e02957 (shifted by the 254 varbit-aware setvar
			// block above). NP-gated via inner break (DEVIATION-NAI-185-D2).
			// setvarother <username> <name> <value>. Missing-user message
			// goes to caller; busy-target message ALSO goes to caller
			// (DEVIATION-NAI-185-D3 — TS L269 asymmetry).
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 3 {
				return false, nil
			}
			other := lookupOrReport(p, args[0])
			if other == nil {
				return false, nil
			}
			cfg := p.client.server.varpTypes.ByName(args[1])
			if cfg == nil {
				return false, nil
			}
			if cfg.Protect {
				other.CloseModal(true)
				if !other.CanAccess() {
					p.MessageGame(fmt.Sprintf("%s is busy right now.", args[0]))
					return false, nil
				}
				other.ClearInteraction()
				other.unsetMapFlag()
			}
			value := clampInt32(args, 2)
			other.SetVarp(cfg.ID, int32(value))
			// TS L278 echoes the name as typed (args[1]), not the config's.
			p.MessageGame(fmt.Sprintf("set %s: to %d on %s", args[1], value, other.username))
		case "getvar":
			// TS L280-320 @43e02957. Not NP-gated. getvar <name>:
			// varbit-FIRST lookup (L291) — a hit resolves the base varp
			// and runs the protect gate against it (L295-305, same shape
			// as setvar's varbit branch; the plain-varp path keeps its
			// historical no-gate behavior), then replies
			// `get <varbit.debugname>: <getVarBit(id)>` (L314-316).
			// A miss falls through to the varp path (L307) → caller gets
			// `get <debugname>: <value>` where value is p.Varp(id) (0
			// for unset).
			if len(args) < 1 {
				return false, nil
			}
			var cfg *objtype.VarPlayerType
			varbit := p.client.server.varbitTypes.ByName(args[0])
			if varbit != nil {
				// TS L293 indexes configs[basevar] unguarded (see setvar).
				cfg = p.varpTypeConfig(varbit.Basevar)
				if cfg != nil && cfg.Protect {
					p.CloseModal(true)
					if !p.CanAccess() {
						p.MessageGame("Please finish what you are doing first.")
						return false, nil
					}
					p.ClearInteraction()
					p.unsetMapFlag()
				}
			} else {
				cfg = p.client.server.varpTypes.ByName(args[0])
			}
			if cfg == nil {
				return false, nil
			}
			if varbit != nil {
				p.MessageGame(fmt.Sprintf("get %s: %d", varbit.DebugName, p.GetVarBit(varbit.ID)))
			} else {
				p.MessageGame(fmt.Sprintf("get %s: %d", cfg.DebugName, p.Varp(cfg.ID)))
			}
		case "getvarother":
			// TS L321-340 @43e02957. NP-gated via inner break. getvarother
			// <username> <name>. Caller gets the target's varp value
			// formatted as `get <debugname>: <value> on <other.username>`.
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 2 {
				return false, nil
			}
			other := lookupOrReport(p, args[0])
			if other == nil {
				return false, nil
			}
			cfg := p.client.server.varpTypes.ByName(args[1])
			if cfg == nil {
				return false, nil
			}
			p.MessageGame(fmt.Sprintf("get %s: %d on %s", cfg.DebugName, other.Varp(cfg.ID), other.username))
		case "giveother":
			// TS L303-322. NP-gated via inner break. giveother
			// <username> <obj> [count]. Count defaults to 1, clamps
			// to [1, 0x7fffffff].
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 2 {
				return false, nil
			}
			other := lookupOrReport(p, args[0])
			if other == nil {
				return false, nil
			}
			objType := p.client.server.objTypes.ByName(args[1])
			if objType == nil {
				return false, nil
			}
			count := clampCount(args, 2)
			other.InvAdd(p.client.server.invTypes.Inv, objType.ID, count)
		case "givecrap":
			// TS L323-338. Not NP-gated. Fills inventory with 28
			// random items filtered by NodeMembers + DummyItem + CertTemplate.
			// Retry-loop matches TS `while (random === -1)`.
			for range 28 {
				for {
					id := random.IntN(len(p.client.server.objTypes.Configs))
					obj := p.client.server.objTypes.Configs[id]
					if obj == nil {
						continue
					}
					if !p.client.server.cfg.NodeMembers && obj.Members {
						continue
					}
					if obj.DummyItem != 0 {
						continue
					}
					if obj.CertTemplate != -1 {
						continue
					}
					p.InvAdd(p.client.server.invTypes.Inv, id, 1)
					break
				}
			}
		case "broadcast":
			// TS L353-359. NP-gated via inner break. broadcast <message>.
			// DEVIATION-NAI-185-D1-DEAD-GUARD: TS L355 `args.length < 0`
			// is unreachable (array length is non-negative); not ported.
			// TS: `World.broadcastMes(cheat.substring(cmd.length + 1))`
			// (ClientCheatHandler.ts:411 @1d25566c), where `cheat` is the
			// input as typed — the announcement keeps its capitals. goscape
			// broadcast the lowercased args.
			if !p.client.server.cfg.NodeProduction {
				break
			}
			message := ""
			if n := len(cmd) + 1; n <= len(raw) {
				message = raw[n:]
			}
			p.client.server.BroadcastMes(message)
		}
	}

	// TS ClientCheatHandler.ts:483 — super-mod block. Gated on
	// staffModLevel >= 2. NAI-183.
	if p.staffModLevel >= 2 {
		switch cmd {
		case "getcoord":
			// Mirrors TS L489 — `::getcoord` displays the player's
			// current coord as level,mapX,mapZ,localX,localZ.
			p.MessageGame(coordgrid.FormatString(p.level, p.x, p.z, ","))
		case "tele":
			// Mirrors TS `::tele level,mapX,mapZ[,localX,localZ]` at
			// ClientCheatHandler.ts:491-524. Single-arg form:
			// "::tele 0,50,50,32,32".
			//
			// NAI-93 closed the prior DEVIATION block here: closeModal,
			// canAccess gate, and the unsetMapFlag bundle (sendUnsetMapFlag
			// + waypointIndex reset, per TS Player.unsetMapFlag at
			// Player.ts:2169-2172) are now wired. ClearInteraction
			// preserved.
			if len(args) < 1 {
				return false, nil
			}
			coord := strings.Split(args[0], ",")
			if len(coord) < 3 {
				return false, nil
			}

			// Pre-tele cleanup chain — order per TS lines 504-512.
			p.CloseModal(true) // TS closeModal() default-arg.
			if !p.CanAccess() {
				p.MessageGame("Please finish what you are doing first.")
				return false, nil
			}
			p.ClearInteraction()
			sendUnsetMapFlag(p)
			p.waypointIndex = -1 // TS Player.unsetMapFlag → clearWaypoints.

			level := parseIntOr(coord[0], 0)
			mx := parseIntOr(coord[1], 50)
			mz := parseIntOr(coord[2], 50)
			lx := 32
			if len(coord) > 3 {
				lx = parseIntOr(coord[3], 32)
			}
			lz := 32
			if len(coord) > 4 {
				lz = parseIntOr(coord[4], 32)
			}
			if level < 0 || level > 3 || mx < 0 || mx > 255 || mz < 0 || mz > 255 || lx < 0 || lx > 63 || lz < 0 || lz > 63 {
				return false, nil
			}
			p.TeleJump((mx<<6)+lx, (mz<<6)+lz, level)
		case "teleto":
			// TS L525-548 — teleto <username> (production-only).
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 1 {
				return false, nil
			}
			other := lookupOrReport(p, args[0])
			if other == nil {
				return false, nil
			}
			p.CloseModal(true)
			if !p.CanAccess() {
				p.MessageGame("Please finish what you are doing first.")
				return false, nil
			}
			p.ClearInteraction()
			sendUnsetMapFlag(p)
			p.waypointIndex = -1
			p.TeleJump(other.x, other.z, other.level)
		case "setvis":
			// TS ClientCheatHandler.ts:549-568 — ::setvis <level>.
			// NodeProduction-gated. NAI-186.
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 1 {
				return false, nil
			}
			switch args[0] {
			case "0":
				p.SetVisibility(rsbuf.VisibilityDefault)
			case "1":
				p.SetVisibility(rsbuf.VisibilitySoft)
			case "2":
				p.SetVisibility(rsbuf.VisibilityHard)
			default:
				return false, nil
			}
		case "ban":
			// TS ClientCheatHandler.ts:569-581 — ::ban <username> <minutes>.
			// NodeProduction-gated. Calls World.notifyPlayerBan with
			// staff=p.username (manual-staff invocation; distinct from the
			// "automated" callers at handler_reportabuse.go:50 and
			// handler_message_private.go:42). NAI-186.
			if !p.client.server.cfg.NodeProduction {
				break
			}
			// `args.length < 2` is the whole check: an EMPTY username (two
			// spaces after the command) is passed on as it is.
			if len(args) < 2 {
				p.MessageGame("Usage: ::ban <username> <minutes>")
				return false, nil
			}
			username := args[0]
			minutes := max(argInt(1, 60), 0)
			p.client.server.notifyPlayerBan(p.username, username, time.Now().Add(time.Duration(minutes)*time.Minute))
			p.MessageGame(fmt.Sprintf("Player '%s' has been banned for %d minutes.", username, minutes))
		case "mute":
			// TS ClientCheatHandler.ts:582-594 — ::mute <username> <minutes>.
			// NodeProduction-gated. Calls World.notifyPlayerMute with
			// staff=p.username. NAI-186.
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 2 {
				p.MessageGame("Usage: ::mute <username> <minutes>")
				return false, nil
			}
			username := args[0]
			minutes := max(argInt(1, 60), 0)
			p.client.server.notifyPlayerMute(p.username, username, time.Now().Add(time.Duration(minutes)*time.Minute))
			p.MessageGame(fmt.Sprintf("Player '%s' has been muted for %d minutes.", username, minutes))

		case "kick":
			// TS ClientCheatHandler.ts:595-616 — ::kick <username>.
			// NodeProduction-gated. Lookup via LookupPlayerByUsername; on
			// hit, set loggingOut=true, log the client out and close its
			// socket (TS ClientCheatHandler.ts:672-678 @1d25566c), then ack.
			//
			// The close is immediate and unconditional. loggingOut alone
			// (what goscape did, as DEVIATION-NAI-186-D1, claiming "same
			// end-state, <=1 tick defer") only removes the player once
			// processLogouts' gates pass — a target in combat
			// (preventLogoutUntil) or mid-script stayed connected and kept
			// playing after being kicked.
			//
			// NAI-186.
			if !p.client.server.cfg.NodeProduction {
				break
			}
			if len(args) < 1 {
				p.MessageGame("Usage: ::kick <username>")
				return false, nil
			}
			username := args[0]
			if other := p.client.server.LookupPlayerByUsername(username); other != nil {
				other.markLoggingOut(eventspb.LogoutEvent_REASON_KICKED)
				other.setCloseReason(closeReasonCodeKick)
				logoutAndClose(other)
				p.MessageGame(fmt.Sprintf("Player '%s' has been kicked from the game.", username))
			} else {
				p.MessageGame(fmt.Sprintf("Player '%s' does not exist or is not logged in.", username))
			}
		}
	}

	// There are no ungated cheats: every command in TS ClientCheatHandler.ts
	// sits inside a staffModLevel >= 2 / >= 3 / >= 4 block. goscape used to
	// carry an ungated `::say <text>` here (forced overhead text) on the
	// premise that TS handles it in a separate chat handler; no TS pin has
	// such a command or handler, and it let any player put text over their
	// head without the mute check, the word filter or chat logging.
	return true, nil
}

// clampCount parses args[idx] as an item count for the give/giveother cheat
// handlers, clamping to [1, 0x7fffffff]. Missing arg (len(args) <= idx)
// defaults to 1, matching TS L288-302 (give) / L303-322 (giveother). The
// arg index differs between the two callers (give reads args[1], giveother
// reads args[2]), hence idx is a parameter rather than hardcoded.
func clampCount(args []string, idx int) int {
	count := 1
	if len(args) > idx {
		count = max(parseIntOr(args[idx], 1), 1)
		if count > 0x7fffffff {
			count = 0x7fffffff
		}
	}
	return count
}

// clampInt32 parses args[idx] as an integer for the setvar/setvarother cheat
// handlers, clamping to the int32 range [-0x80000000, 0x7fffffff].
// Non-numeric input defaults to 0 via parseIntOr. Callers must guarantee
// len(args) > idx: unlike clampCount, this helper does not length-guard and
// panics on a missing arg. Both callers satisfy this (setvar rejects
// len(args) < 2, setvarother rejects len(args) < 3 before calling). The arg
// index differs between the two callers (setvar reads args[1], setvarother
// reads args[2]), hence idx is a parameter rather than hardcoded.
func clampInt32(args []string, idx int) int {
	value := min(parseIntOr(args[idx], 0), 0x7fffffff)
	if value < -0x80000000 {
		value = -0x80000000
	}
	return value
}

// lookupOrReport looks up other by username for the teleother/setvarother/
// getvarother/giveother/teleto cheat handlers. On a miss it sends the
// caller the "%s is not logged in." MessageGame and returns nil; callers
// must treat a nil return as "handler done, return nil". Does NOT cover
// ::kick (handlers_game.go case "kick"), which uses a different message
// ("does not exist or is not logged in.") and if/else control flow rather
// than an early return — that site is intentionally left inline.
func lookupOrReport(p *Player, name string) *Player {
	other := p.client.server.LookupPlayerByUsername(name)
	if other == nil {
		p.MessageGame(fmt.Sprintf("%s is not logged in.", name))
		return nil
	}
	return other
}

// parseIntOr ports TS tryParseInt (src/util/TryParse.ts:11-26) used by the
// cheat handler at ClientCheatHandler.ts. tryParseInt delegates to JS
// parseInt(value) (no radix). Per the ECMAScript parseInt grammar:
// leading whitespace is skipped, optional +/- sign accepted, a leading
// "0x"/"0X" switches to base 16, otherwise the longest leading decimal-digit
// prefix is consumed and the parse stops at the first non-digit. Any input
// without parseable leading digits yields NaN, which tryParseInt maps to def.
//
// Diverges from Go's strconv.Atoi (strict — rejects trailing garbage, hex
// prefix, decimal points, even leading whitespace). Pre-fix concrete
// divergences on cheat-command args: "100ms" → TS 100 / Go def; "30s" →
// TS 30 / Go def; "0x10" → TS 16 / Go def; "  42" → TS 42 / Go def.
func parseIntOr(s string, def int) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	if s == "" {
		return def
	}
	sign := 1
	i := 0
	if s[0] == '+' {
		i = 1
	} else if s[0] == '-' {
		sign = -1
		i = 1
	}
	base := 10
	if len(s)-i >= 2 && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') {
		base = 16
		i += 2
	}
	start := i
	if base == 10 {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		for i < len(s) && isHexDigit(s[i]) {
			i++
		}
	}
	if i == start {
		return def
	}
	n, err := strconv.ParseInt(s[start:i], base, 64)
	if err != nil {
		return def
	}
	return sign * int(n)
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

// handleMoveMinimapClick is the dispatch entry for MOVE_MINIMAPCLICK
// (opcode 56). It routes to the shared inner handler with opClick=false
// — so the !opClick body fires (ClearPendingAction closes any open modal,
// e.g. the bank, when the player walks away via the minimap) — and a
// 14-byte trailer offset for the camera/compass bytes the client appends
// to this opcode only (TS MoveClickDecoder.ts:16). TS binds all three
// move opcodes to one MoveClickHandler; this mirrors that.
func handleMoveMinimapClick(p *Player, payload []byte) (bool, error) {
	return moveClickInner(p, payload, false, 14)
}
