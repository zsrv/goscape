package world

import (
	"strings"
	"testing"
	"time"

	"github.com/zsrv/goscape/pkg/inventory"
	"github.com/zsrv/goscape/pkg/io/packet"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/script"
	util "github.com/zsrv/goscape/pkg/util/jstring"
)

// The tests in this file pin the boolean each packet handler reports — the Go
// form of what TS ClientGameMessageHandler.handle() returns — path by path.
// The expected value of every case is read off the pinned handler source
// (network/game/client/handler/*.ts @e1dea19f; the line cited is the `return
// false` / `return true` the case reaches). It is the only input the per-tick
// packet limits take from a handler (see readPacket), and before U08-D1 was
// closed no handler reported it at all.

// handlerResult runs one handler call and checks the boolean it reports.
func handlerResult(t *testing.T, want bool, ts string) func(bool, error) {
	t.Helper()
	return func(got bool, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("handler returned an error: %v", err)
		}
		if got != want {
			t.Errorf("handled: got %v, want %v (TS %s)", got, want, ts)
		}
	}
}

func be16(vs ...int) []byte {
	out := make([]byte, 0, 2*len(vs))
	for _, v := range vs {
		out = append(out, byte(v>>8), byte(v))
	}
	return out
}

func TestHandlerResult_Unconditional(t *testing.T) {
	t.Run("CloseModal", func(t *testing.T) {
		p, _ := newTestPlayer(t)
		handlerResult(t, true, "CloseModalHandler.ts:14")(handleCloseModal(p, nil))
	})
	t.Run("ChatSetMode", func(t *testing.T) {
		p, _ := commonSocialListSetup(t)
		p.socialProtect = true // not consulted
		handlerResult(t, true, "ChatSetModeHandler.ts:13")(handleChatSetMode(p, []byte{1, 2, 1}))
	})
	t.Run("IdleTimer", func(t *testing.T) {
		p, _ := newTestPlayer(t)
		p.client.server = newTestServer(t)
		handlerResult(t, true, "IdleTimerHandler.ts:13")(handleIdleTimer(p, nil))
		p.client.server.cfg.NodeDebug = true
		handlerResult(t, true, "IdleTimerHandler.ts:13 (debug world)")(handleIdleTimer(p, nil))
	})
}

// TestHandlerResult_EventTracking: the one handler with a `return true` in
// the middle — a report from a player whose details are not being recorded is
// still an accepted report.
func TestHandlerResult_EventTracking(t *testing.T) {
	fresh := func() *Player {
		p, _ := newTestPlayer(t)
		s := newTestServer(t)
		s.currentTick = 100
		p.client.server = s
		p.input = &InputTracking{player: p, startTrackingAt: 90, endTrackingAt: 150}
		return p
	}
	blob := []byte{1, 2, 3}

	p := fresh()
	handlerResult(t, true, "EventTrackingHandler.ts:19 (seen, not recorded)")(handleEventTracking(p, blob))
	if !p.input.hasSeenReport || len(p.input.recordedBlobs) != 0 {
		t.Errorf("hasSeenReport %v, %d blobs; want the report seen and nothing recorded", p.input.hasSeenReport, len(p.input.recordedBlobs))
	}

	p = fresh()
	p.submitInput = true
	p.client.server.cfg.NodeLimitBytesPerTrackingSession = 10
	handlerResult(t, true, "EventTrackingHandler.ts:27 (recorded)")(handleEventTracking(p, blob))
	p.input.recordedBlobsSizeTotal = 11
	handlerResult(t, false, "EventTrackingHandler.ts:24 (session cap)")(handleEventTracking(p, blob))

	handlerResult(t, false, "EventTrackingHandler.ts:10 (empty)")(handleEventTracking(fresh(), nil))
	handlerResult(t, false, "EventTrackingHandler.ts:10 (more than 500 bytes)")(handleEventTracking(fresh(), make([]byte, 501)))
	handlerResult(t, true, "EventTrackingHandler.ts:19 (exactly 500 bytes)")(handleEventTracking(fresh(), make([]byte, 500)))

	p = fresh()
	p.client.server.currentTick = 151
	handlerResult(t, false, "EventTrackingHandler.ts:13 (tracking not active)")(handleEventTracking(p, blob))
}

func TestHandlerResult_RebuildGetMaps(t *testing.T) {
	p, _, s := newMapDataPlayer(t)
	one := buildGetMapsPayload(packEntry(0, 50, 51))
	// A mapsquare outside the build area is skipped, not refused.
	handlerResult(t, true, "RebuildGetMapsHandler.ts:68")(handleRebuildGetMaps(p, one))
	handlerResult(t, true, "RebuildGetMapsHandler.ts:68 (no maps asked for)")(handleRebuildGetMaps(p, nil))

	entries := make([]uint32, 19)
	handlerResult(t, false, "RebuildGetMapsHandler.ts:26 (more than 18 maps)")(handleRebuildGetMaps(p, buildGetMapsPayload(entries...)))
	handlerResult(t, true, "RebuildGetMapsHandler.ts:68 (exactly 18 maps)")(handleRebuildGetMaps(p, buildGetMapsPayload(entries[:18]...)))

	s.currentTick = p.buildArea.lastBuild + 10
	handlerResult(t, true, "RebuildGetMapsHandler.ts:68 (10 ticks after the build)")(handleRebuildGetMaps(p, one))
	s.currentTick = p.buildArea.lastBuild + 11
	handlerResult(t, false, "RebuildGetMapsHandler.ts:19 (more than 10 ticks after the build)")(handleRebuildGetMaps(p, one))
}

func TestHandlerResult_SocialLists(t *testing.T) {
	handlers := map[string]gameHandler{
		"FriendListAdd": handleFriendListAdd,
		"FriendListDel": handleFriendListDel,
		"IgnoreListAdd": handleIgnoreListAdd,
		"IgnoreListDel": handleIgnoreListDel,
	}
	bob := payloadG8(util.ToBase37("bob"))
	for name, h := range handlers {
		t.Run(name, func(t *testing.T) {
			p, _ := commonSocialListSetup(t)
			handlerResult(t, true, name+"Handler.ts:15")(h(p, bob))
			// The accepted call set socialProtect.
			handlerResult(t, false, name+"Handler.ts:10 (socialProtect)")(h(p, bob))

			p, _ = commonSocialListSetup(t)
			handlerResult(t, false, name+"Handler.ts:10 (invalid_name)")(h(p, payloadG8(0)))
		})
	}
}

func TestHandlerResult_Messages(t *testing.T) {
	bob := util.ToBase37("bob")

	t.Run("MessagePrivate", func(t *testing.T) {
		p, _ := commonMessagePrivateSetup(t)
		handlerResult(t, true, "MessagePrivateHandler.ts:34")(handleMessagePrivate(p, packMessagePayload(bob, "hi")))
		handlerResult(t, false, "MessagePrivateHandler.ts:14 (socialProtect)")(handleMessagePrivate(p, packMessagePayload(bob, "hi")))

		p, _ = commonMessagePrivateSetup(t)
		long := append(payloadG8(bob), make([]byte, 101)...)
		handlerResult(t, false, "MessagePrivateHandler.ts:14 (input.length > 100)")(handleMessagePrivate(p, long))

		p, _ = commonMessagePrivateSetup(t)
		p.mutedUntil = time.Now().Add(time.Hour)
		handlerResult(t, false, "MessagePrivateHandler.ts:19 (muted)")(handleMessagePrivate(p, packMessagePayload(bob, "hi")))

		p, _ = commonMessagePrivateSetup(t)
		handlerResult(t, false, "MessagePrivateHandler.ts:24 (invalid_name)")(handleMessagePrivate(p, packMessagePayload(0, "hi")))
	})

	t.Run("MessagePublic", func(t *testing.T) {
		fresh := func() *Player {
			p, _ := newTestPlayer(t)
			p.client.server = newTestServer(t)
			return p
		}
		text := []byte{0x12, 0x34, 0x56}
		msg := func(colour, effect byte, input []byte) []byte { return append([]byte{colour, effect}, input...) }

		p := fresh()
		handlerResult(t, true, "MessagePublicHandler.ts:43")(handleMessagePublic(p, msg(2, 1, text)))
		handlerResult(t, false, "MessagePublicHandler.ts:15 (socialProtect)")(handleMessagePublic(p, msg(2, 1, text)))

		handlerResult(t, true, "MessagePublicHandler.ts:43 (colour 11, effect 2)")(handleMessagePublic(fresh(), msg(11, 2, text)))
		handlerResult(t, false, "MessagePublicHandler.ts:15 (colour > 11)")(handleMessagePublic(fresh(), msg(12, 0, text)))
		handlerResult(t, false, "MessagePublicHandler.ts:15 (effect > 2)")(handleMessagePublic(fresh(), msg(0, 3, text)))
		handlerResult(t, false, "MessagePublicHandler.ts:15 (input.length > 100)")(handleMessagePublic(fresh(), msg(0, 0, make([]byte, 101))))

		p = fresh()
		p.mutedUntil = time.Now().Add(time.Hour)
		handlerResult(t, false, "MessagePublicHandler.ts:20 (muted)")(handleMessagePublic(p, msg(2, 1, text)))
	})
}

func TestHandlerResult_ReportAbuse(t *testing.T) {
	bob := util.ToBase37("bob")

	p, _ := reportAbuseSetup(t)
	handlerResult(t, true, "ReportAbuseHandler.ts:27")(handleReportAbuse(p, reportAbusePayload(bob, ReportAbuseItemScamming, false)))
	handlerResult(t, false, "ReportAbuseHandler.ts:11 (reportAbuseProtect)")(handleReportAbuse(p, reportAbusePayload(bob, ReportAbuseItemScamming, false)))

	p, _ = reportAbuseSetup(t)
	handlerResult(t, false, "ReportAbuseHandler.ts:16 (reason out of range)")(handleReportAbuse(p, reportAbusePayload(bob, ReportAbuseRealWorldTrading+1, false)))
}

func TestHandlerResult_MoveClick(t *testing.T) {
	for name, tc := range map[string]struct {
		h       gameHandler
		trailer int
	}{
		"MoveGameClick":    {handleMoveGameClick, 0},
		"MoveOpClick":      {handleMoveOpClick, 0},
		"MoveMinimapClick": {handleMoveMinimapClick, 14},
	} {
		t.Run(name, func(t *testing.T) {
			fresh := func() *Player {
				p, _ := newTestPlayer(t)
				p.client.server = newTestServer(t)
				return p
			}
			payload := func(ctrl, x, z int) []byte {
				return append(buildMovePayload(ctrl, x, z), make([]byte, tc.trailer)...)
			}

			p := fresh()
			handlerResult(t, true, "MoveClickHandler.ts:57")(tc.h(p, payload(0, p.x, p.z)))
			handlerResult(t, true, "MoveClickHandler.ts:57 (ctrl held)")(tc.h(p, payload(1, p.x, p.z)))

			p = fresh()
			p.delayed = true
			handlerResult(t, false, "MoveClickHandler.ts:13 (delayed)")(tc.h(p, payload(0, p.x, p.z)))

			p = fresh()
			handlerResult(t, false, "MoveClickHandler.ts:20 (ctrlHeld > 1)")(tc.h(p, payload(2, p.x, p.z)))
			handlerResult(t, false, "MoveClickHandler.ts:20 (start more than 104 tiles away)")(tc.h(p, payload(0, p.x+105, p.z)))
			handlerResult(t, true, "MoveClickHandler.ts:57 (start exactly 104 tiles away)")(tc.h(p, payload(0, p.x+104, p.z)))
		})
	}
}

func TestHandlerResult_OpNpc(t *testing.T) {
	t.Run("OpNpc", func(t *testing.T) {
		_, p, _ := makeOpNpcFixture(t)
		handlerResult(t, true, "OpNpcHandler.ts:50")(handleOpNpc1(p, p2Payload(1)))
		handlerResult(t, true, "OpNpcHandler.ts:50 (op 5)")(handleOpNpc5(p, p2Payload(1)))

		_, p, _ = makeOpNpcFixture(t)
		p.delayed = true
		handlerResult(t, false, "OpNpcHandler.ts:19 (delayed)")(handleOpNpc1(p, p2Payload(1)))

		_, p, _ = makeOpNpcFixture(t)
		handlerResult(t, false, "OpNpcHandler.ts:26 (no such npc)")(handleOpNpc1(p, p2Payload(7)))

		_, p, npc := makeOpNpcFixture(t)
		npc.delayed = true
		handlerResult(t, false, "OpNpcHandler.ts:30 (npc delayed)")(handleOpNpc1(p, p2Payload(1)))

		s, p, npc := makeOpNpcFixture(t)
		unseen := NewNpc(2, 0, 100, 100, 0, npc.typ)
		unseen.nid = 2
		s.npcs[2] = unseen
		handlerResult(t, false, "OpNpcHandler.ts:36 (npc not on the client)")(handleOpNpc1(p, p2Payload(2)))

		_, p, npc = makeOpNpcFixture(t)
		npc.typ.Op[0] = "hidden"
		npc.typ.Op[1] = ""
		handlerResult(t, false, "OpNpcHandler.ts:43 (op is 'hidden')")(handleOpNpc1(p, p2Payload(1)))
		handlerResult(t, false, "OpNpcHandler.ts:43 (op is null)")(handleOpNpc2(p, p2Payload(1)))
		handlerResult(t, true, "OpNpcHandler.ts:50 (another op of the same npc)")(handleOpNpc3(p, p2Payload(1)))
	})

	const com = 4242
	t.Run("OpNpcT", func(t *testing.T) {
		fresh := func() *Player {
			s, p, _ := makeOpNpcFixture(t)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, ActionTarget: objtype.ComActionTargetNpc}})
			p.tabs[0] = com
			return p
		}
		handlerResult(t, true, "OpNpcTHandler.ts:53")(handleOpNpcT(fresh(), be16(1, com)))
		handlerResult(t, false, "OpNpcTHandler.ts:37 (no such npc)")(handleOpNpcT(fresh(), be16(7, com)))
		p := fresh()
		p.delayed = true
		handlerResult(t, false, "OpNpcTHandler.ts:19 (delayed)")(handleOpNpcT(p, be16(1, com)))
	})

	t.Run("OpNpcU", func(t *testing.T) {
		fresh := func() (*Server, *Player) {
			s, p, _ := makeOpNpcFixture(t)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, Usable: true}})
			p.tabs[0] = com
			seedListenerWithItem(t, s, p, com, 3, 555)
			return s, p
		}
		_, p := fresh()
		handlerResult(t, true, "OpNpcUHandler.ts:83")(handleOpNpcU(p, be16(1, 555, 3, com)))

		_, p = fresh()
		handlerResult(t, false, "OpNpcUHandler.ts:50 (item not in that slot)")(handleOpNpcU(p, be16(1, 556, 3, com)))
		handlerResult(t, false, "OpNpcUHandler.ts:46 (slot out of range)")(handleOpNpcU(p, be16(1, 555, 28, com)))
		handlerResult(t, false, "OpNpcUHandler.ts:57 (no such npc)")(handleOpNpcU(p, be16(7, 555, 3, com)))

		s, p := fresh()
		s.objTypes = &objtype.ObjTypeConfigs{Configs: make([]*objtype.ObjType, 600)}
		s.objTypes.Configs[555] = &objtype.ObjType{ID: 555, DebugName: "members_obj", Members: true}
		s.cfg.NodeMembers = false
		handlerResult(t, false, "OpNpcUHandler.ts:75 (members obj on a free world)")(handleOpNpcU(p, be16(1, 555, 3, com)))
		s.cfg.NodeMembers = true
		handlerResult(t, true, "OpNpcUHandler.ts:83 (members world)")(handleOpNpcU(p, be16(1, 555, 3, com)))
	})
}

func TestHandlerResult_OpLoc(t *testing.T) {
	t.Run("OpLoc", func(t *testing.T) {
		_, p, _, _ := makeOpLocFixture(t)
		handlerResult(t, true, "OpLocHandler.ts:48")(handleOpLoc1(p, p2x3Payload(100, 100, 42)))

		_, p, _, _ = makeOpLocFixture(t)
		p.delayed = true
		handlerResult(t, false, "OpLocHandler.ts:17 (delayed)")(handleOpLoc1(p, p2x3Payload(100, 100, 42)))

		_, p, _, _ = makeOpLocFixture(t)
		handlerResult(t, false, "OpLocHandler.ts:27 (tile outside the build area)")(handleOpLoc1(p, p2x3Payload(153, 100, 42)))
		handlerResult(t, false, "OpLocHandler.ts:34 (no such loc)")(handleOpLoc1(p, p2x3Payload(101, 100, 42)))

		s, p, _, _ := makeOpLocFixture(t)
		s.locTypes.Configs[42].Op[0] = "hidden"
		s.locTypes.Configs[42].Op[1] = ""
		handlerResult(t, false, "OpLocHandler.ts:41 (op is 'hidden')")(handleOpLoc1(p, p2x3Payload(100, 100, 42)))
		handlerResult(t, false, "OpLocHandler.ts:41 (op is null)")(handleOpLoc2(p, p2x3Payload(100, 100, 42)))
		handlerResult(t, true, "OpLocHandler.ts:48 (another op of the same loc)")(handleOpLoc3(p, p2x3Payload(100, 100, 42)))
	})

	const com = 4244
	t.Run("OpLocT", func(t *testing.T) {
		fresh := func() *Player {
			s, p, _, _ := makeOpLocFixture(t)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, ActionTarget: objtype.ComActionTargetLoc}})
			p.tabs[0] = com
			return p
		}
		handlerResult(t, true, "OpLocTHandler.ts:51")(handleOpLocT(fresh(), be16(100, 100, 42, com)))
		handlerResult(t, false, "OpLocTHandler.ts:38 (tile outside the build area)")(handleOpLocT(fresh(), be16(153, 100, 42, com)))
		handlerResult(t, false, "OpLocTHandler.ts:45 (no such loc)")(handleOpLocT(fresh(), be16(101, 100, 42, com)))
		p := fresh()
		p.delayed = true
		handlerResult(t, false, "OpLocTHandler.ts:17 (delayed)")(handleOpLocT(p, be16(100, 100, 42, com)))
	})

	t.Run("OpLocU", func(t *testing.T) {
		fresh := func() (*Server, *Player) {
			s, p, _, _ := makeOpLocFixture(t)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, Usable: true}})
			p.tabs[0] = com
			seedListenerWithItem(t, s, p, com, 3, 555)
			return s, p
		}
		_, p := fresh()
		handlerResult(t, true, "OpLocUHandler.ts:81")(handleOpLocU(p, be16(100, 100, 42, 555, 3, com)))

		_, p = fresh()
		handlerResult(t, false, "OpLocUHandler.ts:36 (no such loc)")(handleOpLocU(p, be16(101, 100, 42, 555, 3, com)))
		handlerResult(t, false, "OpLocUHandler.ts:65 (item not in that slot)")(handleOpLocU(p, be16(100, 100, 42, 556, 3, com)))
		p.delayed = true
		handlerResult(t, false, "OpLocUHandler.ts:19 (delayed)")(handleOpLocU(p, be16(100, 100, 42, 555, 3, com)))

		s, p := fresh()
		s.objTypes = &objtype.ObjTypeConfigs{Configs: make([]*objtype.ObjType, 600)}
		s.objTypes.Configs[555] = &objtype.ObjType{ID: 555, DebugName: "members_obj", Members: true}
		s.cfg.NodeMembers = false
		handlerResult(t, false, "OpLocUHandler.ts:73 (members obj on a free world)")(handleOpLocU(p, be16(100, 100, 42, 555, 3, com)))
	})
}

func TestHandlerResult_OpObj(t *testing.T) {
	t.Run("OpObj", func(t *testing.T) {
		_, p, _, _ := makeOpObjFixture(t)
		handlerResult(t, true, "OpObjHandler.ts:48")(handleOpObj1(p, p2x3ObjPayload(100, 100, 42)))

		_, p, _, _ = makeOpObjFixture(t)
		p.delayed = true
		handlerResult(t, false, "OpObjHandler.ts:17 (delayed)")(handleOpObj1(p, p2x3ObjPayload(100, 100, 42)))

		_, p, _, _ = makeOpObjFixture(t)
		handlerResult(t, false, "OpObjHandler.ts:27 (tile outside the build area)")(handleOpObj1(p, p2x3ObjPayload(100, 153, 42)))
		handlerResult(t, false, "OpObjHandler.ts:34 (no such obj)")(handleOpObj1(p, p2x3ObjPayload(101, 100, 42)))

		s, p, _, _ := makeOpObjFixture(t)
		s.objTypes.Configs[42].Op[0] = "hidden"
		s.objTypes.Configs[42].Op[1] = ""
		handlerResult(t, false, "OpObjHandler.ts:41 (op is 'hidden')")(handleOpObj1(p, p2x3ObjPayload(100, 100, 42)))
		handlerResult(t, false, "OpObjHandler.ts:41 (op is null)")(handleOpObj2(p, p2x3ObjPayload(100, 100, 42)))
		handlerResult(t, true, "OpObjHandler.ts:48 (another op of the same obj)")(handleOpObj3(p, p2x3ObjPayload(100, 100, 42)))
	})

	const com = 4243
	t.Run("OpObjT", func(t *testing.T) {
		fresh := func() *Player {
			s, p, _, _ := makeOpObjFixture(t)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, ActionTarget: objtype.ComActionTargetObj}})
			p.tabs[0] = com
			return p
		}
		handlerResult(t, true, "OpObjTHandler.ts:51")(handleOpObjT(fresh(), be16(100, 100, 42, com)))
		handlerResult(t, false, "OpObjTHandler.ts:45 (no such obj)")(handleOpObjT(fresh(), be16(101, 100, 42, com)))
		p := fresh()
		p.delayed = true
		handlerResult(t, false, "OpObjTHandler.ts:17 (delayed)")(handleOpObjT(p, be16(100, 100, 42, com)))
	})

	t.Run("OpObjU", func(t *testing.T) {
		fresh := func() *Player {
			s, p, _, _ := makeOpObjFixture(t)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, Usable: true}})
			p.tabs[0] = com
			seedListenerWithItem(t, s, p, com, 3, 42)
			return p
		}
		handlerResult(t, true, "OpObjUHandler.ts:81")(handleOpObjU(fresh(), be16(100, 100, 42, 42, 3, com)))
		handlerResult(t, false, "OpObjUHandler.ts:36 (no such obj)")(handleOpObjU(fresh(), be16(101, 100, 42, 42, 3, com)))
		handlerResult(t, false, "OpObjUHandler.ts:65 (item not in that slot)")(handleOpObjU(fresh(), be16(100, 100, 42, 42, 4, com)))
		p := fresh()
		p.delayed = true
		handlerResult(t, false, "OpObjUHandler.ts:19 (delayed)")(handleOpObjU(p, be16(100, 100, 42, 42, 3, com)))
	})
}

func TestHandlerResult_OpPlayer(t *testing.T) {
	t.Run("OpPlayer", func(t *testing.T) {
		s, clicker, other, _ := makeOpPlayerFixture(t)
		handlerResult(t, false, "OpPlayerHandler.ts:31 (player not on the client)")(handleOpPlayer1(clicker, p2Payload(other.slot)))
		rsbufSeesPlayer(t, s, clicker.slot, other.slot)
		handlerResult(t, true, "OpPlayerHandler.ts:40")(handleOpPlayer1(clicker, p2Payload(other.slot)))
		handlerResult(t, true, "OpPlayerHandler.ts:40 (op 4)")(handleOpPlayer4(clicker, p2Payload(other.slot)))
		handlerResult(t, false, "OpPlayerHandler.ts:25 (no such player)")(handleOpPlayer1(clicker, p2Payload(9)))
		clicker.delayed = true
		handlerResult(t, false, "OpPlayerHandler.ts:18 (delayed)")(handleOpPlayer1(clicker, p2Payload(other.slot)))
	})

	const com = 4245
	t.Run("OpPlayerT", func(t *testing.T) {
		s, clicker, other, _ := makeOpPlayerFixture(t)
		rsbufSeesPlayer(t, s, clicker.slot, other.slot)
		seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, ActionTarget: objtype.ComActionTargetPlayer}})
		clicker.tabs[0] = com
		handlerResult(t, true, "OpPlayerTHandler.ts:49")(handleOpPlayerT(clicker, opPlayerTPayload(other.slot, com)))
		handlerResult(t, false, "OpPlayerTHandler.ts:37 (no such player)")(handleOpPlayerT(clicker, opPlayerTPayload(9, com)))
		clicker.delayed = true
		handlerResult(t, false, "OpPlayerTHandler.ts:19 (delayed)")(handleOpPlayerT(clicker, opPlayerTPayload(other.slot, com)))
	})

	t.Run("OpPlayerU", func(t *testing.T) {
		s, clicker, other, _ := makeOpPlayerFixture(t)
		rsbufSeesPlayer(t, s, clicker.slot, other.slot)
		seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: {RootLayer: com, Usable: true}})
		clicker.tabs[0] = com
		seedOpPlayerUInv(t, s, clicker, 93, com, 555, 3)
		handlerResult(t, true, "OpPlayerUHandler.ts:79")(handleOpPlayerU(clicker, opPlayerUPayload(other.slot, 555, 3, com)))
		handlerResult(t, false, "OpPlayerUHandler.ts:50 (item not in that slot)")(handleOpPlayerU(clicker, opPlayerUPayload(other.slot, 556, 3, com)))
		handlerResult(t, false, "OpPlayerUHandler.ts:57 (no such player)")(handleOpPlayerU(clicker, opPlayerUPayload(9, 555, 3, com)))
		clicker.delayed = true
		handlerResult(t, false, "OpPlayerUHandler.ts:21 (delayed)")(handleOpPlayerU(clicker, opPlayerUPayload(other.slot, 555, 3, com)))
	})
}

func TestHandlerResult_OpHeld(t *testing.T) {
	t.Run("OpHeld", func(t *testing.T) {
		s, p := setupOpHeldServer(t)
		// No [opheld1,_] script: TS still returns true.
		handlerResult(t, true, "OpHeldHandler.ts:75")(handleOpHeld1(p, opHeldPayload(555, 3, 149)))
		handlerResult(t, false, "OpHeldHandler.ts:48 (iop is null)")(handleOpHeld2(p, opHeldPayload(555, 3, 149)))
		handlerResult(t, false, "OpHeldHandler.ts:42 (item not in that slot)")(handleOpHeld1(p, opHeldPayload(556, 3, 149)))
		handlerResult(t, false, "OpHeldHandler.ts:39 (slot out of range)")(handleOpHeld1(p, opHeldPayload(555, 28, 149)))
		handlerResult(t, false, "OpHeldHandler.ts:24 (no such component)")(handleOpHeld1(p, opHeldPayload(555, 3, 150)))

		seedComponentTypes(t, s, map[int]*objtype.ComponentType{149: {RootLayer: 149, Usable: true}})
		handlerResult(t, false, "OpHeldHandler.ts:24 (component not operable)")(handleOpHeld1(p, opHeldPayload(555, 3, 149)))

		_, p = setupOpHeldServer(t)
		p.tabs[0] = -1
		p.modalMain = -1
		handlerResult(t, false, "OpHeldHandler.ts:27 (component not visible)")(handleOpHeld1(p, opHeldPayload(555, 3, 149)))

		_, p = setupOpHeldServer(t)
		p.delayed = true
		handlerResult(t, false, "OpHeldHandler.ts:18 (delayed)")(handleOpHeld1(p, opHeldPayload(555, 3, 149)))
	})

	t.Run("OpHeldT", func(t *testing.T) {
		_, p := setupOpHeldTServer(t)
		// No [opheldt,_] script: "Nothing interesting happens." and true.
		handlerResult(t, true, "OpHeldTHandler.ts:75")(handleOpHeldT(p, opHeldTPayload(555, 3, 149, 200)))
		handlerResult(t, false, "OpHeldTHandler.ts:51 (item not in that slot)")(handleOpHeldT(p, opHeldTPayload(556, 3, 149, 200)))
		handlerResult(t, false, "OpHeldTHandler.ts:24 (no such spell component)")(handleOpHeldT(p, opHeldTPayload(555, 3, 149, 201)))
		p.delayed = true
		handlerResult(t, false, "OpHeldTHandler.ts:18 (delayed)")(handleOpHeldT(p, opHeldTPayload(555, 3, 149, 200)))
	})

	t.Run("OpHeldU", func(t *testing.T) {
		s, p := setupOpHeldUServer(t)
		handlerResult(t, true, "OpHeldUHandler.ts:130")(handleOpHeldU(p, opHeldUPayload(555, 3, 149, 777, 5, 149)))
		handlerResult(t, false, "OpHeldUHandler.ts:23 (different components)")(handleOpHeldU(p, opHeldUPayload(555, 3, 149, 777, 5, 150)))
		handlerResult(t, false, "OpHeldUHandler.ts:58 (item not in that slot)")(handleOpHeldU(p, opHeldUPayload(556, 3, 149, 777, 5, 149)))
		handlerResult(t, false, "OpHeldUHandler.ts:75 (use item not in that slot)")(handleOpHeldU(p, opHeldUPayload(555, 3, 149, 778, 5, 149)))

		s.objTypes.Configs[777].Members = true
		s.cfg.NodeMembers = false
		handlerResult(t, false, "OpHeldUHandler.ts:92 (members obj on a free world)")(handleOpHeldU(p, opHeldUPayload(555, 3, 149, 777, 5, 149)))

		_, p = setupOpHeldUServer(t)
		p.delayed = true
		handlerResult(t, false, "OpHeldUHandler.ts:18 (delayed)")(handleOpHeldU(p, opHeldUPayload(555, 3, 149, 777, 5, 149)))
	})
}

func TestHandlerResult_InvButtons(t *testing.T) {
	t.Run("InvButton", func(t *testing.T) {
		fresh := func() (*Server, *Player) {
			s, p := setupInvButtonServer(t)
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{
				149: {RootLayer: 149, Iop: []string{"option1", "", "", "", ""}},
			})
			p.tabs[0] = 149
			return s, p
		}
		s, p := fresh()
		// No [inv_button1,_] script: TS still returns true.
		handlerResult(t, true, "InvButtonHandler.ts:60")(s.handleInvButton(p, invButtonPayload(555, 3, 149), 1))
		// A blank option is '' in TS, not null: accepted.
		handlerResult(t, true, "InvButtonHandler.ts:60 (blank option)")(s.handleInvButton(p, invButtonPayload(555, 3, 149), 2))
		handlerResult(t, false, "InvButtonHandler.ts:45 (item not in that slot)")(s.handleInvButton(p, invButtonPayload(556, 3, 149), 1))
		handlerResult(t, false, "InvButtonHandler.ts:42 (slot out of range)")(s.handleInvButton(p, invButtonPayload(555, 28, 149), 1))
		handlerResult(t, false, "InvButtonHandler.ts:22 (no such component)")(s.handleInvButton(p, invButtonPayload(555, 3, 150), 1))

		p.tabs[0] = -1
		handlerResult(t, false, "InvButtonHandler.ts:25 (component not visible)")(s.handleInvButton(p, invButtonPayload(555, 3, 149), 1))

		s, p = fresh()
		seedComponentTypes(t, s, map[int]*objtype.ComponentType{149: {RootLayer: 149}})
		handlerResult(t, false, "InvButtonHandler.ts:30 (component has no options)")(s.handleInvButton(p, invButtonPayload(555, 3, 149), 1))

		s, p = fresh()
		p.invStopListenOnCom(149)
		handlerResult(t, false, "InvButtonHandler.ts:37 (inventory not transmitted)")(s.handleInvButton(p, invButtonPayload(555, 3, 149), 1))

		s, p = fresh()
		p.delayed = true
		handlerResult(t, false, "InvButtonHandler.ts:16 (delayed)")(s.handleInvButton(p, invButtonPayload(555, 3, 149), 1))
	})

	t.Run("InvButtonD", func(t *testing.T) {
		fresh := func(com *objtype.ComponentType) (*Server, *Player) {
			s, p := setupInvButtonServer(t)
			com.RootLayer = 149
			seedComponentTypes(t, s, map[int]*objtype.ComponentType{149: com})
			p.tabs[0] = 149
			return s, p
		}
		s, p := fresh(&objtype.ComponentType{Draggable: true})
		// No [inv_buttond,_] script: TS still returns true.
		handlerResult(t, true, "InvButtonDHandler.ts:57")(s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)))
		handlerResult(t, false, "InvButtonDHandler.ts:34 (target slot out of range)")(s.handleInvButtonD(p, invButtonDPayload(149, 3, 28)))
		handlerResult(t, false, "InvButtonDHandler.ts:37 (source slot empty)")(s.handleInvButtonD(p, invButtonDPayload(149, 4, 5)))
		handlerResult(t, false, "InvButtonDHandler.ts:19 (no such component)")(s.handleInvButtonD(p, invButtonDPayload(150, 3, 5)))
		p.delayed = true
		handlerResult(t, false, "InvButtonDHandler.ts:43 (delayed: the client visual is reverted)")(s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)))

		s, p = fresh(&objtype.ComponentType{})
		handlerResult(t, false, "InvButtonDHandler.ts:19 (not draggable)")(s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)))

		s, p = fresh(&objtype.ComponentType{Draggable: true})
		p.tabs[0] = -1
		handlerResult(t, false, "InvButtonDHandler.ts:22 (component not visible)")(s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)))

		s, p = fresh(&objtype.ComponentType{Draggable: true})
		p.invStopListenOnCom(149)
		handlerResult(t, false, "InvButtonDHandler.ts:29 (inventory not transmitted)")(s.handleInvButtonD(p, invButtonDPayload(149, 3, 5)))
	})
}

func TestHandlerResult_Interface(t *testing.T) {
	t.Run("IfButton", func(t *testing.T) {
		const com = 42
		fresh := func(ct *objtype.ComponentType) (*Server, *Player) {
			s := newTestServer(t)
			s.scriptProvider = script.NewProvider()
			p, _ := newTestPlayer(t)
			p.client.server = s
			if ct != nil {
				ct.RootLayer = com
				seedComponentTypes(t, s, map[int]*objtype.ComponentType{com: ct})
			}
			p.tabs[0] = com
			return s, p
		}
		s, p := fresh(&objtype.ComponentType{ButtonType: objtype.Button})
		// No [if_button,_] script: TS still returns true.
		handlerResult(t, true, "IfButtonHandler.ts:40")(s.handleIfButton(p, []byte{0, com}))
		// A resume button with no script paused on it: still true.
		p.resumeButtons = [5]int{com, -1, -1, -1, -1}
		handlerResult(t, true, "IfButtonHandler.ts:40 (resume button, nothing paused)")(s.handleIfButton(p, []byte{0, com}))
		p.tabs[0] = -1
		handlerResult(t, false, "IfButtonHandler.ts:21 (component not visible)")(s.handleIfButton(p, []byte{0, com}))

		s, p = fresh(nil)
		handlerResult(t, false, "IfButtonHandler.ts:18 (no such component)")(s.handleIfButton(p, []byte{0, com}))

		s, p = fresh(&objtype.ComponentType{ButtonType: objtype.ButtonNone})
		handlerResult(t, false, "IfButtonHandler.ts:18 (NO_BUTTON)")(s.handleIfButton(p, []byte{0, com}))
	})

	t.Run("IdkSaveDesign", func(t *testing.T) {
		fresh := func() (*Server, *Player) {
			s := newTestServer(t)
			p, _ := newTestPlayer(t)
			p.client.server = s
			p.allowDesign = true
			p.appearanceInv = 0
			s.idkTypes = buildIdkTypes(14)
			return s, p
		}
		male := [7]byte{0, 1, 2, 3, 4, 5, 6}
		female := [7]byte{7, 8, 9, 10, 11, 12, 13}
		colours := [5]byte{0, 1, 2, 0, 0}

		s, p := fresh()
		handlerResult(t, true, "IdkSaveDesignHandler.ts:56 (male)")(s.handleIdkSaveDesign(p, idkPayload(0, male, colours)))
		handlerResult(t, true, "IdkSaveDesignHandler.ts:56 (female)")(s.handleIdkSaveDesign(p, idkPayload(1, female, colours)))
		handlerResult(t, true, "IdkSaveDesignHandler.ts:56 (female, no jaw)")(s.handleIdkSaveDesign(p, idkPayload(1, [7]byte{7, 255, 9, 10, 11, 12, 13}, colours)))
		handlerResult(t, false, "IdkSaveDesignHandler.ts:15 (gender > 1)")(s.handleIdkSaveDesign(p, idkPayload(2, male, colours)))
		handlerResult(t, false, "IdkSaveDesignHandler.ts:38 (idkit of the wrong type)")(s.handleIdkSaveDesign(p, idkPayload(1, male, colours)))
		handlerResult(t, false, "IdkSaveDesignHandler.ts:38 (male, no jaw)")(s.handleIdkSaveDesign(p, idkPayload(0, [7]byte{0, 255, 2, 3, 4, 5, 6}, colours)))
		handlerResult(t, false, "IdkSaveDesignHandler.ts:49 (colour out of range)")(s.handleIdkSaveDesign(p, idkPayload(0, male, [5]byte{12, 0, 0, 0, 0})))

		s.idkTypes.Configs[3].Disable = true
		handlerResult(t, false, "IdkSaveDesignHandler.ts:38 (disabled idkit)")(s.handleIdkSaveDesign(p, idkPayload(0, male, colours)))

		s, p = fresh()
		p.allowDesign = false
		handlerResult(t, false, "IdkSaveDesignHandler.ts:11 (design not allowed)")(s.handleIdkSaveDesign(p, idkPayload(0, male, colours)))
	})

	t.Run("TutClickSide", func(t *testing.T) {
		s := newTestServer(t)
		s.scriptProvider = script.NewProvider()
		p, _ := newTestPlayer(t)
		p.client.server = s
		// No [tutorial,_] script: TS still returns true.
		handlerResult(t, true, "TutClickSideHandler.ts:21")(s.handleTutClickSide(p, []byte{0}))
		handlerResult(t, true, "TutClickSideHandler.ts:21 (tab 13)")(s.handleTutClickSide(p, []byte{13}))
		handlerResult(t, false, "TutClickSideHandler.ts:13 (tab > 13)")(s.handleTutClickSide(p, []byte{14}))
	})
}

func TestHandlerResult_Resume(t *testing.T) {
	paused := func(t *testing.T, op script.Opcode) (*Server, *Player) {
		t.Helper()
		s := newTestServer(t)
		s.scriptProvider = script.NewProvider()
		s.configsView = serverConfigsView{s: s}
		s.invLookup = invLookupView{s: s}
		s.npcLookup = serverNpcLookup{s: s}
		p, _ := newTestPlayer(t)
		p.client.server = s
		sf := &script.ScriptFile{
			Name:             "[proc,pause]",
			Opcodes:          []script.Opcode{op, script.OpReturn},
			IntOperands:      []int32{0, 0},
			StringOperands:   []string{"", ""},
			InstructionCount: 2,
		}
		s.runScript(sf, p, nil, script.TriggerProc, true, nil, nil)
		if p.activeScript == nil {
			t.Fatal("setup: the script did not suspend")
		}
		return s, p
	}

	t.Run("ResumePauseButton", func(t *testing.T) {
		s, p := paused(t, script.OpPPauseButton)
		handlerResult(t, true, "ResumePauseButtonHandler.ts:13")(s.handleResumePauseButton(p, packet.NewPacket([]byte{0, 0})))
		// The script has finished: nothing is paused any more.
		handlerResult(t, false, "ResumePauseButtonHandler.ts:9 (no active script)")(s.handleResumePauseButton(p, packet.NewPacket([]byte{0, 0})))

		s, p = paused(t, script.OpPCountDialog)
		handlerResult(t, false, "ResumePauseButtonHandler.ts:9 (paused on something else)")(s.handleResumePauseButton(p, packet.NewPacket([]byte{0, 0})))
	})

	t.Run("ResumePCountDialog", func(t *testing.T) {
		s, p := paused(t, script.OpPCountDialog)
		handlerResult(t, true, "ResumePCountDialogHandler.ts:16")(s.handleResumeCountDialog(p, packet.NewPacket([]byte{0, 0, 0, 42})))
		handlerResult(t, false, "ResumePCountDialogHandler.ts:11 (no active script)")(s.handleResumeCountDialog(p, packet.NewPacket([]byte{0, 0, 0, 42})))

		s, p = paused(t, script.OpPPauseButton)
		handlerResult(t, false, "ResumePCountDialogHandler.ts:11 (paused on something else)")(s.handleResumeCountDialog(p, packet.NewPacket([]byte{0, 0, 0, 42})))
	})
}

// cheatPayload is the CLIENT_CHEAT payload for what the player typed after
// "::" — a newline-terminated string.
func cheatPayload(input string) []byte {
	return append([]byte(input), 10)
}

// cheatArgs is the argument array TS builds for a cheat whose text after the
// command is tail: `cheat.toLowerCase().split(' ')` less the command. No
// tail at all is no arguments; an empty tail after a space would be [""].
func cheatArgs(tail string) []string {
	if tail == "" {
		return nil
	}
	return strings.Split(tail, " ")
}

func TestHandlerResult_ClientCheat(t *testing.T) {
	fresh := func(staffModLevel int32) *Player {
		p, _ := newTestPlayer(t)
		p.client.server = newTestServer(t)
		p.staffModLevel = staffModLevel
		return p
	}

	p := fresh(0)
	handlerResult(t, false, "ClientCheatHandler.ts:41 (input longer than 80)")(handleClientCheat(p, cheatPayload(strings.Repeat("a", 81))))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (80 characters, no such command)")(handleClientCheat(p, cheatPayload(strings.Repeat("a", 80))))
	handlerResult(t, false, "ClientCheatHandler.ts:49 (empty)")(handleClientCheat(p, cheatPayload("")))
	handlerResult(t, false, "ClientCheatHandler.ts:49 (begins with a space)")(handleClientCheat(p, cheatPayload(" tele 0,50,50")))
	// A player without the rank: no block runs, the handler falls through.
	handlerResult(t, true, "ClientCheatHandler.ts:619 (not staff)")(handleClientCheat(p, cheatPayload("tele 0,50,50")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (not staff, would be a usage error)")(handleClientCheat(p, cheatPayload("tele")))

	p = fresh(2)
	handlerResult(t, true, "ClientCheatHandler.ts:619 (getcoord)")(handleClientCheat(p, cheatPayload("getcoord")))
	handlerResult(t, false, "ClientCheatHandler.ts:496 (tele without arguments)")(handleClientCheat(p, cheatPayload("tele")))
	handlerResult(t, false, "ClientCheatHandler.ts:501 (tele with two coordinates)")(handleClientCheat(p, cheatPayload("tele 0,50")))
	handlerResult(t, false, "ClientCheatHandler.ts:521 (tele out of range)")(handleClientCheat(p, cheatPayload("tele 4,50,50")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (tele)")(handleClientCheat(p, cheatPayload("tele 0,50,50,10,10")))
	// Production-only commands off production: the `else if` does not
	// match and the handler falls through to `return true`.
	for _, cheat := range []string{"teleto bob", "setvis 1", "setvis", "ban", "ban bob 5", "mute", "kick", "kick bob"} {
		handlerResult(t, true, "ClientCheatHandler.ts:619 (production-only, off production: "+cheat+")")(handleClientCheat(p, cheatPayload(cheat)))
	}
	// An admin command from a super-moderator: the admin block does not run.
	handlerResult(t, true, "ClientCheatHandler.ts:619 (setvar below admin)")(handleClientCheat(p, cheatPayload("setvar")))

	p = fresh(2)
	p.client.server.cfg.NodeProduction = true
	handlerResult(t, false, "ClientCheatHandler.ts:553 (setvis without arguments)")(handleClientCheat(p, cheatPayload("setvis")))
	handlerResult(t, false, "ClientCheatHandler.ts:567 (setvis 3)")(handleClientCheat(p, cheatPayload("setvis 3")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (setvis 1)")(handleClientCheat(p, cheatPayload("setvis 1")))
	handlerResult(t, false, "ClientCheatHandler.ts:574 (ban usage)")(handleClientCheat(p, cheatPayload("ban bob")))
	handlerResult(t, false, "ClientCheatHandler.ts:587 (mute usage)")(handleClientCheat(p, cheatPayload("mute bob")))
	handlerResult(t, false, "ClientCheatHandler.ts:600 (kick usage)")(handleClientCheat(p, cheatPayload("kick")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (kick, nobody by that name)")(handleClientCheat(p, cheatPayload("kick bob")))
	handlerResult(t, false, "ClientCheatHandler.ts:535 (teleto, not logged in)")(handleClientCheat(p, cheatPayload("teleto bob")))

	p = fresh(3)
	p.client.server.invs = map[int]*inventory.Inventory{}
	handlerResult(t, false, "ClientCheatHandler.ts:197 (setvar with one argument)")(handleClientCheat(p, cheatPayload("setvar foo")))
	handlerResult(t, false, "ClientCheatHandler.ts:202 (setvar, no such variable)")(handleClientCheat(p, cheatPayload("setvar no_such_var 1")))
	handlerResult(t, false, "ClientCheatHandler.ts:258 (getvar without arguments)")(handleClientCheat(p, cheatPayload("getvar")))
	handlerResult(t, false, "ClientCheatHandler.ts:263 (getvar, no such variable)")(handleClientCheat(p, cheatPayload("getvar no_such_var")))
	handlerResult(t, false, "ClientCheatHandler.ts:293 (give without arguments)")(handleClientCheat(p, cheatPayload("give")))
	handlerResult(t, false, "ClientCheatHandler.ts:298 (give, no such obj)")(handleClientCheat(p, cheatPayload("give no_such_obj")))
	handlerResult(t, false, "ClientCheatHandler.ts:344 (givemany without arguments)")(handleClientCheat(p, cheatPayload("givemany")))
	handlerResult(t, false, "ClientCheatHandler.ts:406 (setstat with one argument)")(handleClientCheat(p, cheatPayload("setstat attack")))
	handlerResult(t, false, "ClientCheatHandler.ts:411 (setstat, no such stat)")(handleClientCheat(p, cheatPayload("setstat no_such_stat 5")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (setstat)")(handleClientCheat(p, cheatPayload("setstat attack 5")))
	handlerResult(t, false, "ClientCheatHandler.ts:420 (advancestat without arguments)")(handleClientCheat(p, cheatPayload("advancestat")))
	handlerResult(t, false, "ClientCheatHandler.ts:425 (advancestat, no such stat)")(handleClientCheat(p, cheatPayload("advancestat no_such_stat 5")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (minme)")(handleClientCheat(p, cheatPayload("minme")))
	handlerResult(t, false, "ClientCheatHandler.ts:444 (locadd without arguments)")(handleClientCheat(p, cheatPayload("locadd")))
	handlerResult(t, false, "ClientCheatHandler.ts:456 (npcadd without arguments)")(handleClientCheat(p, cheatPayload("npcadd")))
	handlerResult(t, false, "ClientCheatHandler.ts:466 (openmain without arguments)")(handleClientCheat(p, cheatPayload("openmain")))
	// Not a command at this pin (254 adds it): nothing matches.
	handlerResult(t, true, "ClientCheatHandler.ts:619 (openoverlay)")(handleClientCheat(p, cheatPayload("openoverlay")))
	// Production-only admin commands off production fall through.
	for _, cheat := range []string{"setvarother", "getvarother", "giveother", "broadcast hello", "reboot", "slowreboot", "teleother"} {
		handlerResult(t, true, "ClientCheatHandler.ts:619 (production-only, off production: "+cheat+")")(handleClientCheat(p, cheatPayload(cheat)))
	}
	// A developer command from an admin: the developer block does not run.
	handlerResult(t, true, "ClientCheatHandler.ts:619 (speed below developer)")(handleClientCheat(p, cheatPayload("speed")))

	p = fresh(3)
	p.client.server.cfg.NodeProduction = true
	handlerResult(t, false, "ClientCheatHandler.ts:224 (setvarother with two arguments)")(handleClientCheat(p, cheatPayload("setvarother bob foo")))
	handlerResult(t, false, "ClientCheatHandler.ts:230 (setvarother, not logged in)")(handleClientCheat(p, cheatPayload("setvarother bob foo 1")))
	handlerResult(t, false, "ClientCheatHandler.ts:272 (getvarother with one argument)")(handleClientCheat(p, cheatPayload("getvarother bob")))
	handlerResult(t, false, "ClientCheatHandler.ts:307 (giveother with one argument)")(handleClientCheat(p, cheatPayload("giveother bob")))
	handlerResult(t, false, "ClientCheatHandler.ts:370 (slowreboot without arguments)")(handleClientCheat(p, cheatPayload("slowreboot")))
	handlerResult(t, false, "ClientCheatHandler.ts:381 (teleother without arguments)")(handleClientCheat(p, cheatPayload("teleother")))
	handlerResult(t, false, "ClientCheatHandler.ts:387 (teleother, not logged in)")(handleClientCheat(p, cheatPayload("teleother bob")))

	p = fresh(4)
	handlerResult(t, true, "ClientCheatHandler.ts:619 (fly)")(handleClientCheat(p, cheatPayload("fly")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (naive)")(handleClientCheat(p, cheatPayload("naive")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (random)")(handleClientCheat(p, cheatPayload("random")))
	handlerResult(t, false, "ClientCheatHandler.ts:157 (speed without arguments)")(handleClientCheat(p, cheatPayload("speed")))
	handlerResult(t, false, "ClientCheatHandler.ts:163 (speed too low)")(handleClientCheat(p, cheatPayload("speed 19")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (speed)")(handleClientCheat(p, cheatPayload("speed 600")))

	// On production the developer block does not run at all.
	p = fresh(4)
	p.client.server.cfg.NodeProduction = true
	handlerResult(t, true, "ClientCheatHandler.ts:619 (speed on production)")(handleClientCheat(p, cheatPayload("speed")))
	handlerResult(t, true, "ClientCheatHandler.ts:619 (debugproc on production)")(handleClientCheat(p, cheatPayload("~no_such_proc")))
}

func TestHandlerResult_ClientCheatDebugproc(t *testing.T) {
	p, _ := newTestPlayer(t)
	s := newTestServer(t)
	p.client.server = s
	p.staffModLevel = 4
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.Register(&script.ScriptFile{
		Name:             "[debugproc,noop]",
		Opcodes:          []script.Opcode{script.OpReturn},
		IntOperands:      []int32{0},
		StringOperands:   []string{""},
		InstructionCount: 1,
	})
	const prefix = "~"
	s.cfg.NodeDebugprocChar = prefix
	handlerResult(t, true, "ClientCheatHandler.ts:619 (debugproc found and run)")(handleClientCheat(p, cheatPayload(prefix+"noop")))
	handlerResult(t, false, "ClientCheatHandler.ts:63 (no such debugproc)")(handleClientCheat(p, cheatPayload(prefix+"nope")))
}

// TestHandlerResult_ShortVariableLengthPackets pins DEVIATION U08-D2 (see
// gameHandler): where this pin's TS decoder would read its fixed fields out
// of the previous packet's bytes, goscape gives the handler its own payload
// and nothing else. The TS half — what the decoders read — was established
// by running them under bun at this pin; the goscape half is this test.
func TestHandlerResult_ShortVariableLengthPackets(t *testing.T) {
	for name, h := range map[string]gameHandler{
		"MOVE_GAMECLICK":    handleMoveGameClick,
		"MOVE_OPCLICK":      handleMoveOpClick,
		"MOVE_MINIMAPCLICK": handleMoveMinimapClick,
	} {
		for size := range 5 {
			p, _ := newTestPlayer(t)
			p.client.server = newTestServer(t)
			p.userPath = []int{1}
			handlerResult(t, false, "none: "+name+" shorter than its header is dropped")(h(p, make([]byte, size)))
			if p.waypointIndex != -1 || len(p.userPath) != 1 {
				t.Errorf("%s of %d bytes touched the player's path", name, size)
			}
		}
	}

	for size := range 2 {
		p, _ := newTestPlayer(t)
		p.client.server = newTestServer(t)
		handlerResult(t, false, "none: MESSAGE_PUBLIC shorter than colour + effect is dropped")(handleMessagePublic(p, make([]byte, size)))
		if p.socialProtect {
			t.Errorf("MESSAGE_PUBLIC of %d bytes was acted on", size)
		}
	}

	// MESSAGE_PRIVATE had no guard: a short packet panicked in G8 and the
	// tick recovered it as a server fault, disconnecting the player.
	for size := range 8 {
		p, rec := commonMessagePrivateSetup(t)
		handlerResult(t, false, "none: MESSAGE_PRIVATE shorter than its recipient is dropped")(handleMessagePrivate(p, make([]byte, size)))
		if len(rec.privateMsgs) != 0 || len(rec.loginMod) != 0 || p.socialProtect {
			t.Errorf("MESSAGE_PRIVATE of %d bytes was acted on", size)
		}
	}

	// A cheat without its newline is read to the end of the payload, less
	// the last byte (what Packet.gjstr does at the end of its buffer).
	p, _ := newTestPlayer(t)
	p.client.server = newTestServer(t)
	p.staffModLevel = 4
	p.moveStrategy = MoveStrategySmart
	handlerResult(t, true, "ClientCheatHandler.ts:619")(handleClientCheat(p, []byte("fly!")))
	if p.moveStrategy != MoveStrategyFly {
		t.Error(`the unterminated cheat "fly!" was not read as "fly"`)
	}
}
