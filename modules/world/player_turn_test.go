package world

import (
	"io"
	"slices"
	"testing"

	entitypkg "github.com/zsrv/goscape/pkg/entity"
	io2 "github.com/zsrv/goscape/pkg/io/isaac"
	gameserver "github.com/zsrv/goscape/pkg/io/protocol/game/server"
	"github.com/zsrv/goscape/pkg/script"
)

// TestProcessPlayerTimers_MapInsertionOrder pins the iteration order of TS
// Player.processTimers — `for (const timer of this.timers.values())` over a
// Map (Player.ts:938-954 @3c16994c) — including what a Map does when the
// timer scripts add and remove timers mid-loop. Each expected sequence was
// produced by running the same mutation against a JS Map under bun.
func TestProcessPlayerTimers_MapInsertionOrder(t *testing.T) {
	cases := []struct {
		name   string
		onFire func(p *Player, id uint32)
		want   []uint32
	}{
		{"insertion order, not id order", func(*Player, uint32) {}, []uint32{30, 10, 20}},
		{"added during the loop: visited, at the end", func(p *Player, id uint32) {
			if id == 30 {
				p.SetTimer(5, 1, nil, nil, script.TimerSoft)
			}
		}, []uint32{30, 10, 20, 5}},
		{"a later one removed: skipped", func(p *Player, id uint32) {
			if id == 30 {
				p.ClearTimer(20)
			}
		}, []uint32{30, 10}},
		{"an existing one set again: keeps its place", func(p *Player, id uint32) {
			if id == 30 {
				p.SetTimer(10, 1, nil, nil, script.TimerSoft)
			}
		}, []uint32{30, 10, 20}},
		{"removed and added back: moves to the end", func(p *Player, id uint32) {
			if id == 30 {
				p.ClearTimer(10)
				p.SetTimer(10, 1, nil, nil, script.TimerSoft)
			}
		}, []uint32{30, 20, 10}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestServer(t)
			s.scriptProvider = script.NewProvider()
			for _, id := range []uint32{5, 10, 20, 30} {
				s.scriptProvider.RegisterAt(id, buildGreetScript(id, "x"))
			}
			p, _ := newTestPlayer(t)
			p.client.server = s
			p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})

			p.SetTimer(30, 1, nil, nil, script.TimerSoft)
			p.SetTimer(10, 1, nil, nil, script.TimerSoft)
			p.SetTimer(20, 1, nil, nil, script.TimerSoft)
			// A timer the loop adds is due immediately only if its clock is
			// in the past; start the clock at 0 and fire at tick 5.
			s.currentTick = 0
			for _, tm := range p.timers {
				tm.Clock = 0
			}

			var fired []uint32
			s.runScriptFn = func(sf *script.ScriptFile, self script.ActivePlayer, _ any, _ script.ServerTriggerType, _ bool, _ []int, _ []string) {
				fired = append(fired, sf.LookupKey)
				s.currentTick = 0 // so a timer set from here gets clock 0 and is due
				tc.onFire(p, sf.LookupKey)
				s.currentTick = 5
			}
			s.currentTick = 5
			s.processPlayerTimersOf(p, script.TimerSoft)

			if !slices.Equal(fired, tc.want) {
				t.Errorf("fire order: got %v, want %v", fired, tc.want)
			}
		})
	}
}

// TestProcessInteraction_NoMovementOnPreStepSuccess pins the placement of
// updateMovement inside TS Player.processInteraction (Player.ts:1239-1256
// @3c16994c): it sits inside `if (!interacted)`. On a tick whose PRE-step
// interaction succeeds the player's movement is not processed at all.
//
// Observed through resolveMovement's speed bridge, which rewrites a
// non-INSTANT moveSpeed whenever it runs.
func TestProcessInteraction_NoMovementOnPreStepSuccess(t *testing.T) {
	t.Run("pre-step interaction succeeds: updateMovement skipped", func(t *testing.T) {
		_, p, _, _ := makeOpLocFixture(t)
		other, _ := newTestPlayer(t)
		other.x, other.z, other.level = p.x+1, p.z, 0

		if !p.SetInteraction(InteractionEngine, other, 1, -1) {
			t.Fatal("SetInteraction refused the fixture target")
		}
		// No op/ap script exists. With apRange already -1 the approach arm is
		// skipped and tryInteract's last arm runs the default op, which
		// counts as an interaction (Player.ts:1191-1194).
		p.apRange = -1
		p.moveSpeed = MoveSpeedStationary // sentinel

		p.processInteraction()

		if !p.interactTick.interacted {
			t.Fatal("precondition: the pre-step interaction did not succeed")
		}
		if p.moveSpeed != MoveSpeedStationary {
			t.Errorf("moveSpeed rewritten to %v: updateMovement ran on a tick whose pre-step interaction succeeded", p.moveSpeed)
		}
	})

	t.Run("no interaction: updateMovement runs", func(t *testing.T) {
		_, p, _, _ := makeOpLocFixture(t)
		p.moveSpeed = MoveSpeedStationary

		p.processInteraction()

		if p.moveSpeed == MoveSpeedStationary {
			t.Error("moveSpeed still the sentinel: updateMovement did not run for a player with no interaction")
		}
	})
}

// TestProcessWalktrigger_SuspendedScriptIsDropped pins TS
// Player.processWalktrigger's `this.runScript(script, true)` (Player.ts:1080
// @3c16994c): runScript, not executeScript, so a walktrigger that suspends
// is not parked anywhere. Its effects up to the suspend stand — the player
// is delayed — and the continuation never runs.
func TestProcessWalktrigger_SuspendedScriptIsDropped(t *testing.T) {
	s := newTestServer(t)
	s.scriptProvider = script.NewProvider()
	s.scriptProvider.RegisterAt(42, buildDelayScript()) // mes, p_delay(1), mes
	p, cc := newTestPlayer(t)
	p.client.server = s
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	drained := drainConn(t, cc)

	p.walktrigger = 42
	p.processWalktrigger()
	_ = p.client.flushWrite()
	<-drained

	if !p.delayed {
		t.Error("delayed: want true — the p_delay itself did run")
	}
	if p.activeScript != nil {
		t.Error("activeScript: want nil — TS runScript does not store a suspended script")
	}
	if p.protect {
		t.Error("protect: want false after runScript returns")
	}
}

// TestInApproachDistance_RangeZero pins TS `CoordGrid.distanceTo(this,
// target) <= range` (PathingEntity.ts:406-408 @3c16994c): there is no early
// out for a non-positive range. Range 0 is met at distance 0; goscape
// returned false for every range <= 0.
func TestInApproachDistance_RangeZero(t *testing.T) {
	// Standing on a 1x1 loc/obj tile: distance 0.
	if !inApproachDistance(100, 100, 100, 100, 1, 1, 0, false) {
		t.Error("range 0 at distance 0 (non-pathing target): got false, want true")
	}
	if inApproachDistance(100, 100, 101, 100, 1, 1, 0, false) {
		t.Error("range 0 at distance 1: got true, want false")
	}
	if inApproachDistance(100, 100, 100, 100, 1, 1, -1, false) {
		t.Error("range -1: got true, want false")
	}
	// A pathing target underneath is never in approach distance.
	if inApproachDistance(100, 100, 100, 100, 1, 1, 0, true) {
		t.Error("range 0 standing under a pathing target: got true, want false")
	}
}

// TestNpcLoop_AscendingNidAndLive pins how TS iterates the world's npcs —
// EntityList's iterator runs over `ids`, which is indexed by nid
// (EntityList.ts:37-47 @3c16994c) — for the cases that differ from an
// append-order slice with a fixed length. Expected sequences come from
// running EntityList's set/remove/iterator code under bun.
func TestNpcLoop_AscendingNidAndLive(t *testing.T) {
	add := func(s *Server, nid int) *Npc {
		n := &Npc{nid: nid}
		s.insertNpcLoop(n)
		return n
	}
	walk := func(s *Server, onTurn func(nid int)) []int {
		var seen []int
		s.walkNpcLoopLive(func(n *Npc) {
			seen = append(seen, n.nid)
			onTurn(n.nid)
		})
		return seen
	}

	t.Run("added out of order: iterated ascending", func(t *testing.T) {
		s := &Server{}
		add(s, 9)
		add(s, 2)
		add(s, 5)
		if got, want := walk(s, func(int) {}), []int{2, 5, 9}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("added during a turn: higher nid visited, lower not", func(t *testing.T) {
		s := &Server{}
		add(s, 2)
		add(s, 5)
		add(s, 9)
		got := walk(s, func(nid int) {
			if nid == 5 {
				add(s, 7)
				add(s, 3)
			}
		})
		if want := []int{2, 5, 7, 9}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("added by the last npc: visited", func(t *testing.T) {
		s := &Server{}
		add(s, 2)
		add(s, 5)
		add(s, 9)
		got := walk(s, func(nid int) {
			if nid == 9 {
				add(s, 12)
			}
		})
		if want := []int{2, 5, 9, 12}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("slot reused at the cursor: the newcomer waits", func(t *testing.T) {
		s := &Server{}
		add(s, 2)
		add(s, 5)
		add(s, 9)
		visits := 0
		got := walk(s, func(nid int) {
			if nid == 5 {
				visits++
				if visits == 1 {
					s.removeNpcLoop(s.npcLoop[1])
					add(s, 5)
				}
			}
		})
		if want := []int{2, 5, 9}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	// Removals during the pass. RUN on EntityList.ts of the pin (set, remove
	// and the iterator, npcs at the nids given).
	remove := func(s *Server, nid int) {
		if i, found := s.npcLoopIndex(nid); found {
			s.removeNpcLoop(s.npcLoop[i])
		}
	}
	for _, tc := range []struct {
		name   string
		nids   []int
		onTurn func(s *Server, nid int)
		want   []int
	}{
		{"removes itself", []int{2, 5, 9}, func(s *Server, nid int) {
			if nid == 5 {
				remove(s, 5)
			}
		}, []int{2, 5, 9}},
		{"removes a higher one", []int{2, 5, 9, 12}, func(s *Server, nid int) {
			if nid == 5 {
				remove(s, 9)
			}
		}, []int{2, 5, 12}},
		{"removes a lower one", []int{2, 5, 9, 12}, func(s *Server, nid int) {
			if nid == 9 {
				remove(s, 2)
			}
		}, []int{2, 5, 9, 12}},
		{"removes a higher one, slot reused", []int{2, 5, 9, 12}, func(s *Server, nid int) {
			if nid == 5 {
				remove(s, 9)
				add(s, 9)
			}
		}, []int{2, 5, 9, 12}},
		{"removes itself and adds a lower and a higher", []int{2, 5, 9}, func(s *Server, nid int) {
			if nid == 5 {
				remove(s, 5)
				add(s, 3)
				add(s, 7)
			}
		}, []int{2, 5, 7, 9}},
		{"removes itself, the last", []int{2, 5, 9}, func(s *Server, nid int) {
			if nid == 9 {
				remove(s, 9)
			}
		}, []int{2, 5, 9}},
		{"removes all the lower ones and itself", []int{2, 5, 9, 12}, func(s *Server, nid int) {
			if nid == 9 {
				remove(s, 2)
				remove(s, 5)
				remove(s, 9)
			}
		}, []int{2, 5, 9, 12}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			for _, nid := range tc.nids {
				add(s, nid)
			}
			got := walk(s, func(nid int) { tc.onTurn(s, nid) })
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestWanderOffset_RoundedUniformDistribution pins the SHAPE of TS
// Npc.wander's offset, `Math.round(Math.random() * (range * 2) - range)`
// (Npc.randomWalk, Npc.ts:689-691 @3c16994c): a rounded uniform real, so the two end
// offsets each have half the probability of an interior one. For range 2
// that is 1/8, 1/4, 1/4, 1/4, 1/8 — not 1/5 each.
func TestWanderOffset_RoundedUniformDistribution(t *testing.T) {
	const rng, n = 2, 80000
	counts := map[int]int{}
	for range n {
		counts[wanderOffset(rng)]++
	}
	for off, c := range counts {
		if off < -rng || off > rng {
			t.Fatalf("offset %d outside [-%d, %d] (%d times)", off, rng, rng, c)
		}
	}
	for off := -rng; off <= rng; off++ {
		got := float64(counts[off]) / n
		want := 0.25
		if off == -rng || off == rng {
			want = 0.125
		}
		// ~30 standard deviations of slack; the old uniform draw gave 0.20.
		if got < want-0.03 || got > want+0.03 {
			t.Errorf("P(offset=%d) = %.3f, want about %.3f", off, got, want)
		}
	}
	if wanderOffset(0) != 0 {
		t.Error("range 0 must always give offset 0")
	}
}

// TestApproachEntitySize_LocUsesItsOwnDims pins the source size of the
// npc-side line-of-sight cast for a Loc target: TS passes `target.width,
// target.length` (PathingEntity.ts:406 @3c16994c).
func TestApproachEntitySize_LocUsesItsOwnDims(t *testing.T) {
	big := entitypkg.NewLoc(0, 100, 100, 3, 2, entitypkg.LifecycleForever, 1, 10, 0)
	if w, l := approachEntitySize(big); w != 3 || l != 2 {
		t.Errorf("3x2 loc: got %dx%d, want 3x2", w, l)
	}
	p, _ := newTestPlayer(t)
	if w, l := approachEntitySize(p); w != 1 || l != 1 {
		t.Errorf("player: got %dx%d, want 1x1", w, l)
	}
}

// TestWriteOut_RecordsOutPos pins client.outPos as TS `client.out.pos` after
// a write (NetworkPlayer.writeInner, NetworkPlayer.ts:198-242 @3c16994c): the
// framed size of the packet just written — opcode, the 1- or 2-byte length
// prefix of a variable-size packet, payload. It is what updatePlayers and
// updateNpcs hand to rsbuf as the start of the info packet's byte budget.
func TestWriteOut_RecordsOutPos(t *testing.T) {
	p, cc := newTestPlayer(t)
	p.client.encryptor = io2.New([4]uint32{1, 2, 3, 4})
	go io.Copy(io.Discard, cc)

	for _, tc := range []struct {
		op      gameserver.Op
		payload []byte
		want    int
	}{
		{gameserver.OpIfClose, nil, 1},                             // fixed, empty
		{gameserver.OpMessageGame, []byte("hello\n"), 1 + 1 + 6},   // 1-byte length
		{gameserver.OpUpdateInvFull, make([]byte, 30), 1 + 2 + 30}, // 2-byte length
	} {
		p.writeOut(tc.op, tc.payload)
		if p.client.outPos != tc.want {
			t.Errorf("opcode %d: outPos = %d, want %d", tc.op.Opcode, p.client.outPos, tc.want)
		}
	}
}
