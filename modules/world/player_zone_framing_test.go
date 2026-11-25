package world

import (
	"slices"
	"testing"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/zone"
)

// zoneOpcodes splits a stream of fixed-size zone packets into its opcodes,
// undoing the ISAAC opcode offset with a cipher seeded like the one
// newZoneTestPlayer gives the client.
func zoneOpcodes(t *testing.T, slot int, stream []byte) []uint8 {
	t.Helper()
	sizes := map[uint8]int{}
	for _, op := range []gameserver.Op{
		gameserver.OpUpdateZoneFullFollows, gameserver.OpUpdateZonePartialFollows,
		gameserver.OpObjAdd, gameserver.OpLocAddChange, gameserver.OpLocDel,
	} {
		sizes[op.Opcode] = op.PayloadSize
	}
	cipher := io2.New([4]uint32{uint32(slot), 2, 3, 4})
	var ops []uint8
	for len(stream) > 0 {
		op := uint8(int(stream[0]) - int(cipher.GetNext()))
		size, ok := sizes[op]
		if !ok || len(stream) < 1+size {
			t.Fatalf("unexpected opcode %d with %d bytes left (decoded so far: %v)", op, len(stream), ops)
		}
		ops = append(ops, op)
		stream = stream[1+size:]
	}
	return ops
}

// TestWriteFullFollows_Framing pins the packet sequence of a zone replay to
// TS Zone.writeFullFollows (Zone.ts:132-163 @9aadcec4), read off the source:
//
//	player.write(new UpdateZoneFullFollows(...));
//	for (const obj of this.getAllObjsUnsafe()) {
//	    if (updatedThisTick || not for this player) continue;
//	    player.write(new UpdateZonePartialFollows(...));   // every obj, before the checks below
//	    if (obj.lifecycle === DESPAWN && obj.isActive) player.write(new ObjAdd(...));
//	    else if (obj.lifecycle === RESPAWN && obj.isActive) player.write(new ObjAdd(...));
//	}
//	for (const loc of this.getAllLocsUnsafe()) {
//	    ...                                                // no UpdateZonePartialFollows
//	    player.write(new LocAddChange(...)) / player.write(new LocDel(...))
//	}
//
// goscape used to send one UpdateZonePartialFollows, lazily, in front of the
// first replayed obj or loc.
func TestWriteFullFollows_Framing(t *testing.T) {
	const slot = 5
	full := gameserver.OpUpdateZoneFullFollows.Opcode
	partial := gameserver.OpUpdateZonePartialFollows.Opcode
	objAdd := gameserver.OpObjAdd.Opcode
	locAdd := gameserver.OpLocAddChange.Opcode
	locDel := gameserver.OpLocDel.Opcode

	newObj := func(lifecycle entitypkg.Lifecycle, active bool, receiver int) *entitypkg.Obj {
		obj := entitypkg.NewObj(0, 3094, 3106, lifecycle, 526, 1)
		obj.IsActive = active
		obj.ReceiverID = receiver
		return obj
	}

	tests := []struct {
		name  string
		setup func(z *zone.Zone, uid int)
		want  []uint8
	}{
		{
			name:  "empty zone",
			setup: func(*zone.Zone, int) {},
			want:  []uint8{full},
		},
		{
			name: "a header in front of every obj",
			setup: func(z *zone.Zone, uid int) {
				z.Objs = append(z.Objs,
					newObj(entitypkg.LifecycleDespawn, true, zone.PublicReceiver),
					newObj(entitypkg.LifecycleRespawn, true, zone.PublicReceiver),
					newObj(entitypkg.LifecycleDespawn, true, uid))
			},
			want: []uint8{full, partial, objAdd, partial, objAdd, partial, objAdd},
		},
		{
			name: "an obj that is not on the ground still gets its header",
			setup: func(z *zone.Zone, uid int) {
				z.Objs = append(z.Objs,
					newObj(entitypkg.LifecycleRespawn, false, zone.PublicReceiver),
					newObj(entitypkg.LifecycleDespawn, true, zone.PublicReceiver))
			},
			want: []uint8{full, partial, partial, objAdd},
		},
		{
			name: "someone else's private obj gets nothing",
			setup: func(z *zone.Zone, uid int) {
				z.Objs = append(z.Objs, newObj(entitypkg.LifecycleDespawn, true, uid+1))
			},
			want: []uint8{full},
		},
		{
			name: "locs get no header",
			setup: func(z *zone.Zone, uid int) {
				up := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 5, 2)
				up.IsActive = true
				z.Locs = append(z.Locs, up)
				gone := entitypkg.NewLoc(0, 3095, 3106, 1, 1, entitypkg.LifecycleRespawn, 42, 0, 0)
				z.AddStaticLoc(gone)
				z.RemoveLoc(gone)
				changed := entitypkg.NewLoc(0, 3096, 3106, 1, 1, entitypkg.LifecycleRespawn, 43, 0, 0)
				z.AddStaticLoc(changed)
				changed.Change(99, 1, 2)
			},
			want: []uint8{full, locAdd, locDel, locAdd},
		},
		{
			name: "objs then locs",
			setup: func(z *zone.Zone, uid int) {
				z.Objs = append(z.Objs, newObj(entitypkg.LifecycleDespawn, true, zone.PublicReceiver))
				up := entitypkg.NewLoc(0, 3094, 3106, 1, 1, entitypkg.LifecycleDespawn, 100, 5, 2)
				up.IsActive = true
				z.Locs = append(z.Locs, up)
			},
			want: []uint8{full, partial, objAdd, locAdd},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newZoneTestServer(t)
			p, cc := newZoneTestPlayer(t, s, slot, 3094, 3106, 0)
			p.uid = composeUID(1, slot)
			z := s.zoneMap.Get(0, 3094, 3106)
			tt.setup(z, p.uid)
			// A loc removed or changed in setup must not count as "this
			// tick": replay at a later tick.
			const tick = 50

			received := drainConn(t, cc)
			p.writeFullFollows(z, tick)
			p.client.flushWrite()
			got := zoneOpcodes(t, slot, <-received)
			if !slices.Equal(got, tt.want) {
				t.Errorf("packet opcodes %v, want %v", got, tt.want)
			}
		})
	}
}
