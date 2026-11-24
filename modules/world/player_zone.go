package world

import (
	"fmt"

	"github.com/zsrv/goscape/pkg/coordgrid"
	entitypkg "github.com/zsrv/goscape/pkg/entity"
	"github.com/zsrv/goscape/pkg/io/packet"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/rsbuf"
	"github.com/zsrv/goscape/pkg/zone"
)

// writeFullFollows sends UpdateZoneFullFollows, which resets the client's
// copy of the zone to the map's defaults, and then replays what is
// currently there: every obj this player may see and every loc that
// differs from the map. Entities that changed THIS tick are skipped — the
// tick's own zone events already carry them. TS Zone.writeFullFollows
// (Zone.ts:157-188 @1d25566c).
//
// The framing is TS's, as written:
//
//   - Each obj that passes the filters gets its own UpdateZonePartialFollows
//     in front of it. The header goes out before the obj's lifecycle and
//     isActive are looked at (Zone.ts:167-172), so an obj that is not
//     currently on the ground leaves a header with nothing after it.
//   - Loc messages get no header at all (Zone.ts:174-187). They follow
//     either the last obj's header or the UpdateZoneFullFollows itself; both
//     name this zone, and the client keeps the zone it was last told.
//
// Private drops are filtered by obj.ReceiverID against p.uid (TS
// obj.receiver64 vs player.hash64); PublicReceiver drops are visible to all.
func (p *Player) writeFullFollows(z *zone.Zone, currentTick int) {
	buf := packet.NewPacket(nil)
	rsbuf.EncodeZoneFullFollows(buf, z.X, z.Z, p.originX, p.originZ)
	p.writeOut(gameserver.OpUpdateZoneFullFollows, buf.Bytes())

	for _, obj := range z.Objs {
		// Zone.ts:164-166. Engine-TS 8139461a replaced the
		// `obj.lastLifecycleTick === currentTick` test with an inspection of
		// the tick's queued obj events for this viewer: the lifecycle tick
		// only says "something happened this tick", not what or to whom, so
		// an obj added and removed in the same tick — or one whose add
		// targeted a different player — was misjudged.
		if z.UpdatedThisTick(obj, p.uid) || (obj.ReceiverID != zone.PublicReceiver && obj.ReceiverID != p.uid) {
			continue
		}
		hb := packet.NewPacket(nil)
		rsbuf.EncodeZonePartialFollows(hb, z.X, z.Z, p.originX, p.originZ)
		p.writeOut(gameserver.OpUpdateZonePartialFollows, hb.Bytes())
		// Zone.ts:168-172: two arms, DESPAWN and RESPAWN, both `&& isActive`
		// and both writing the same ObjAdd.
		if (obj.Lifecycle == entitypkg.LifecycleDespawn || obj.Lifecycle == entitypkg.LifecycleRespawn) && obj.IsActive {
			pb := packet.NewPacket(nil)
			rsbuf.EncodeObjAdd(pb, coordgrid.PackZoneCoord(obj.X, obj.Z), obj.Type, obj.Count)
			p.writeOut(gameserver.OpObjAdd, pb.Bytes())
		}
	}

	for _, loc := range z.Locs {
		if loc.LastLifecycleTick == currentTick {
			continue
		}
		switch {
		// A dynamic loc that is up.
		case loc.Lifecycle == entitypkg.LifecycleDespawn && loc.IsActive:
			pb := packet.NewPacket(nil)
			rsbuf.EncodeLocAddChange(pb, coordgrid.PackZoneCoord(loc.X, loc.Z),
				loc.Shape(), loc.Angle(), loc.Type())
			p.writeOut(gameserver.OpLocAddChange, pb.Bytes())
		// A map loc that is currently gone.
		case loc.Lifecycle == entitypkg.LifecycleRespawn && !loc.IsActive:
			pb := packet.NewPacket(nil)
			rsbuf.EncodeLocDel(pb, coordgrid.PackZoneCoord(loc.X, loc.Z),
				loc.Shape(), loc.Angle())
			p.writeOut(gameserver.OpLocDel, pb.Bytes())
		// A map loc that currently looks different.
		case loc.Lifecycle == entitypkg.LifecycleRespawn && loc.IsChanged():
			pb := packet.NewPacket(nil)
			rsbuf.EncodeLocAddChange(pb, coordgrid.PackZoneCoord(loc.X, loc.Z),
				loc.Shape(), loc.Angle(), loc.Type())
			p.writeOut(gameserver.OpLocAddChange, pb.Bytes())
		}
	}
}

// writePartialFollows iterates the zone's per-tick Follows events, filtered
// by recipient, emitting a PartialFollows header once (if any match) then
// each event as its own top-level zone-nested packet.
//
// Recipient filter compares e.ReceiverID against p.uid, matching TS
// Engine-TS Zone.ts:190 (event.receiver64 vs player.hash64). PublicReceiver
// events are delivered to all observers.
func (p *Player) writePartialFollows(z *zone.Zone) {
	hasAnyForMe := false
	for _, e := range z.Events() {
		if e.Type != zone.ZoneEventFollows || e.Bytes == nil {
			continue
		}
		if e.ReceiverID != zone.PublicReceiver && e.ReceiverID != p.uid {
			continue
		}
		if !hasAnyForMe {
			hb := packet.NewPacket(nil)
			rsbuf.EncodeZonePartialFollows(hb, z.X, z.Z, p.originX, p.originZ)
			p.writeOut(gameserver.OpUpdateZonePartialFollows, hb.Bytes())
			hasAnyForMe = true
		}
		sendZoneNested(p, e.Bytes)
	}
}

// sendZoneNested dispatches a [opcode_byte, ...payload] byte slice as a
// top-level packet using the Op{} registered for that zone-nested opcode.
func sendZoneNested(p *Player, b []byte) {
	if len(b) == 0 {
		return
	}
	p.writeOut(zoneNestedOp(b[0]), b[1:])
}

// zoneNestedOp maps a zone-nested opcode byte to its top-level Op{} entry.
// Panics on unknown opcodes — an assertion that only pkg/zone-produced
// bytes reach here.
func zoneNestedOp(op byte) gameserver.Op {
	switch op {
	case rsbuf.ZoneOpLocAddChange:
		return gameserver.OpLocAddChange
	case rsbuf.ZoneOpLocAnim:
		return gameserver.OpLocAnim
	case rsbuf.ZoneOpLocDel:
		return gameserver.OpLocDel
	case rsbuf.ZoneOpLocMerge:
		return gameserver.OpLocMerge
	case rsbuf.ZoneOpMapAnim:
		return gameserver.OpMapAnim
	case rsbuf.ZoneOpMapProjAnim:
		return gameserver.OpMapProjAnim
	case rsbuf.ZoneOpObjAdd:
		return gameserver.OpObjAdd
	case rsbuf.ZoneOpObjCount:
		return gameserver.OpObjCount
	case rsbuf.ZoneOpObjDel:
		return gameserver.OpObjDel
	case rsbuf.ZoneOpObjReveal:
		return gameserver.OpObjReveal
	}
	panic(fmt.Sprintf("unknown zone-nested opcode %d", op))
}
