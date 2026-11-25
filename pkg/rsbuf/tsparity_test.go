package rsbuf

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The parity test replays scripted scenarios against this package and
// compares the result, tick by tick, with what the rsbuf build Engine-TS uses
// at this pin produced for the same script. At 245.2 that is the
// @2004scape/rsbuf 244.1.0 wasm package (rsbuf is not in the TS tree here).
// The expected digests in testdata/tsparity/expected.json come from running
// it under bun; testdata/tsparity/gen.ts is the generator and documents how
// to rerun it.
//
// This file is the twin of gen.ts. A scenario is a small simulated world
// driven by a seeded PRNG, and every rng draw here has a counterpart there,
// in the same order; change one and the other must change with it. A case
// is a short script whose steps, and TS's result for each, are written out
// in expected.json.

// parityRng is xorshift32. Twin: class Rng in gen.ts.
type parityRng struct{ x uint32 }

func newParityRng(seed uint32) *parityRng {
	if seed == 0 {
		seed = 1
	}
	return &parityRng{x: seed}
}

func (r *parityRng) next() uint32 {
	x := r.x
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	r.x = x
	return x
}

func (r *parityRng) n(k int) int { return int(r.next() % uint32(k)) }

type parityPhase struct {
	Until       int `json:"until"`
	Leave       int `json:"leave"`
	Join        int `json:"join"`
	Tele        int `json:"tele"`
	Far         int `json:"far"`
	Walk        int `json:"walk"`
	Level       int `json:"level"`
	Inactive    int `json:"inactive"`
	Hard        int `json:"hard"`
	Reconnect   int `json:"reconnect"`
	NpcLeave    int `json:"npcLeave"`
	NpcJoin     int `json:"npcJoin"`
	NpcTele     int `json:"npcTele"`
	NpcWalk     int `json:"npcWalk"`
	NpcInactive int `json:"npcInactive"`
}

type parityTick struct {
	Probe string `json:"probe"`
	PI    string `json:"pi"`
	NI    string `json:"ni"`
}

type parityScenario struct {
	Name       string        `json:"name"`
	Seed       uint32        `json:"seed"`
	Ticks      int           `json:"ticks"`
	MaxPlayers int           `json:"maxPlayers"`
	Players    int           `json:"players"`
	MaxNpcs    int           `json:"maxNpcs"`
	Npcs       int           `json:"npcs"`
	Spread     int           `json:"spread"`
	Levels     int           `json:"levels"`
	Observers  int           `json:"observers"`
	Mask       int           `json:"mask"`
	AppLen     int           `json:"appLen"`
	PosMax     int           `json:"posMax"`
	Phases     []parityPhase `json:"phases"`
	Expect     []parityTick  `json:"expect"`
}

type parityFile struct {
	Source    string           `json:"source"`
	Cases     []parityCase     `json:"cases"`
	Scenarios []parityScenario `json:"scenarios"`
}

// parityCase is a short hand-written script with the result TS gave for
// each step that produces one. Twin: interface Case in gen.ts.
type parityCase struct {
	Name  string       `json:"name"`
	About string       `json:"about"`
	Steps []parityStep `json:"steps"`
}

type parityStep struct {
	Op      string          `json:"op"`
	PID     int32           `json:"pid"`
	NID     int32           `json:"nid"`
	NType   int32           `json:"ntype"`
	State   json.RawMessage `json:"state"`
	Pos     int             `json:"pos"`
	DX      int             `json:"dx"`
	DZ      int             `json:"dz"`
	Rebuild bool            `json:"rebuild"`
	Note    string          `json:"note"`
	Want    string          `json:"want"`
}

// parityPlayerState is one tick of player state; a step names only the
// fields that differ from defaultParityPlayerState. Twin: PLAYER_DEFAULTS
// in gen.ts.
type parityPlayerState struct {
	X              int     `json:"x"`
	Level          int     `json:"level"`
	Z              int     `json:"z"`
	OriginX        int     `json:"originX"`
	OriginZ        int     `json:"originZ"`
	Tele           bool    `json:"tele"`
	Jump           bool    `json:"jump"`
	RunDir         int8    `json:"runDir"`
	WalkDir        int8    `json:"walkDir"`
	Visibility     int     `json:"visibility"`
	Active         bool    `json:"active"`
	Masks          uint32  `json:"masks"`
	Appearance     string  `json:"appearance"` // hex
	LastAppearance int32   `json:"lastAppearance"`
	FaceEntity     int32   `json:"faceEntity"`
	FaceX          int32   `json:"faceX"`
	FaceZ          int32   `json:"faceZ"`
	OrientX        int32   `json:"orientX"`
	OrientZ        int32   `json:"orientZ"`
	Damage         int32   `json:"damage"`
	DamageType     int32   `json:"damageType"`
	Damage2        int32   `json:"damage2"`
	DamageType2    int32   `json:"damageType2"`
	HP             int32   `json:"hp"`
	BaseHP         int32   `json:"baseHp"`
	Anim           int32   `json:"anim"`
	AnimDelay      int32   `json:"animDelay"`
	Say            *string `json:"say"`
	Chat           *string `json:"chat"` // hex
	Color          uint8   `json:"color"`
	Effect         uint8   `json:"effect"`
	Ignored        uint8   `json:"ignored"`
	Spot           int32   `json:"spot"`
	SpotHeight     int32   `json:"spotHeight"`
	SpotDelay      int32   `json:"spotDelay"`
	Exact          []int32 `json:"exact"`
}

func defaultParityPlayerState() parityPlayerState {
	return parityPlayerState{
		X: 3200, Z: 3200, OriginX: 3200, OriginZ: 3200, RunDir: -1, WalkDir: -1, Active: true,
		LastAppearance: -1, FaceEntity: -1, FaceX: -1, FaceZ: -1, OrientX: -1, OrientZ: -1,
		Damage: -1, DamageType: -1, Damage2: -1, DamageType2: -1, HP: -1, BaseHP: -1,
		Anim: -1, AnimDelay: -1, Spot: -1, SpotHeight: -1, SpotDelay: -1,
	}
}

// parityNpcState is one tick of npc state. Twin: NPC_DEFAULTS in gen.ts.
type parityNpcState struct {
	X           int     `json:"x"`
	Level       int     `json:"level"`
	Z           int     `json:"z"`
	NType       int32   `json:"ntype"`
	Tele        bool    `json:"tele"`
	Jump        bool    `json:"jump"`
	RunDir      int8    `json:"runDir"`
	WalkDir     int8    `json:"walkDir"`
	Active      bool    `json:"active"`
	Masks       uint32  `json:"masks"`
	FaceEntity  int32   `json:"faceEntity"`
	FaceX       int32   `json:"faceX"`
	FaceZ       int32   `json:"faceZ"`
	OrientX     int32   `json:"orientX"`
	OrientZ     int32   `json:"orientZ"`
	Damage      int32   `json:"damage"`
	DamageType  int32   `json:"damageType"`
	Damage2     int32   `json:"damage2"`
	DamageType2 int32   `json:"damageType2"`
	HP          int32   `json:"hp"`
	BaseHP      int32   `json:"baseHp"`
	Anim        int32   `json:"anim"`
	AnimDelay   int32   `json:"animDelay"`
	Say         *string `json:"say"`
	Spot        int32   `json:"spot"`
	SpotHeight  int32   `json:"spotHeight"`
	SpotDelay   int32   `json:"spotDelay"`
}

func defaultParityNpcState() parityNpcState {
	return parityNpcState{
		X: 3200, Z: 3200, NType: 1, RunDir: -1, WalkDir: -1, Active: true,
		FaceEntity: -1, FaceX: -1, FaceZ: -1, OrientX: -1, OrientZ: -1,
		Damage: -1, DamageType: -1, Damage2: -1, DamageType2: -1, HP: -1, BaseHP: -1,
		Anim: -1, AnimDelay: -1, Spot: -1, SpotHeight: -1, SpotDelay: -1,
	}
}

// runParityStep applies one step to b and returns what it produced, in the
// form gen.ts records it; ok is false for steps that produce nothing.
func runParityStep(t *testing.T, b *Buf, step *parityStep) (got string, ok bool) {
	t.Helper()
	switch step.Op {
	case "addPlayer":
		b.AddPlayer(step.PID)
	case "removePlayer":
		b.RemovePlayer(step.PID)
	case "addNpc":
		b.AddNpc(step.NID, step.NType)
	case "removeNpc":
		b.RemoveNpc(step.NID)
	case "player":
		s := defaultParityPlayerState()
		if err := json.Unmarshal(step.State, &s); err != nil {
			t.Fatalf("player state: %v", err)
		}
		appearance, err := hex.DecodeString(s.Appearance)
		if err != nil {
			t.Fatalf("appearance: %v", err)
		}
		var chat []byte
		if s.Chat != nil {
			// Non-nil even when empty: the message is present.
			if chat, err = hex.DecodeString(*s.Chat); err != nil {
				t.Fatalf("chat: %v", err)
			}
			chat = append([]byte{}, chat...)
		}
		ex := []int32{-1, -1, -1, -1, -1, -1, -1}
		if s.Exact != nil {
			ex = s.Exact
		}
		b.ComputePlayer(step.PID,
			s.X, s.Level, s.Z, s.OriginX, s.OriginZ, s.Tele, s.Jump, s.RunDir, s.WalkDir, Visibility(s.Visibility), 0, s.Active, s.Masks,
			appearance, s.LastAppearance, s.FaceEntity, s.FaceX, s.FaceZ, s.OrientX, s.OrientZ,
			s.Damage, s.DamageType, s.Damage2, s.DamageType2, s.HP, s.BaseHP, s.Anim, s.AnimDelay,
			s.Say, chat, s.Color, s.Effect, s.Ignored, s.Spot, s.SpotHeight, s.SpotDelay,
			ex[0], ex[1], ex[2], ex[3], ex[4], ex[5], ex[6],
		)
	case "npc":
		s := defaultParityNpcState()
		if err := json.Unmarshal(step.State, &s); err != nil {
			t.Fatalf("npc state: %v", err)
		}
		b.ComputeNpc(step.NID, s.NType,
			s.X, s.Level, s.Z, s.Tele, s.RunDir, s.WalkDir, s.Active, s.Masks,
			s.FaceEntity, s.FaceX, s.FaceZ, s.OrientX, s.OrientZ, s.Damage, s.DamageType, s.Damage2, s.DamageType2,
			s.HP, s.BaseHP, s.Anim, s.AnimDelay, s.Say, s.Spot, s.SpotHeight, s.SpotDelay,
		)
	case "playerInfo":
		return hex.EncodeToString(b.PlayerInfo.Encode(b, step.Pos, step.PID, step.DX, step.DZ, step.Rebuild)), true
	case "npcInfo":
		return hex.EncodeToString(b.NpcInfo.Encode(b, step.Pos, step.PID, step.DX, step.DZ, step.Rebuild)), true
	case "tracked":
		// In id order: what the wasm exports reveal (hasPlayer / hasNpc).
		build := b.players[step.PID].Build
		var seenPlayers, seenNpcs []int32
		for other := int32(1); other < 2048; other++ {
			if build.Players.Contains(other) {
				seenPlayers = append(seenPlayers, other)
			}
		}
		for nid := int32(0); nid < 8192; nid++ {
			if build.Npcs.Contains(nid) {
				seenNpcs = append(seenNpcs, nid)
			}
		}
		return fmt.Sprintf("players %s npcs %s", joinIDs(seenPlayers), joinIDs(seenNpcs)), true
	case "observers":
		return fmt.Sprintf("%d", b.GetNpcObservers(step.NID)), true
	case "cleanup":
		b.Cleanup()
	default:
		t.Fatalf("unknown step %q", step.Op)
	}
	return "", false
}

const (
	parityCX = 3200
	parityCZ = 3200
)

var (
	parityDX = [8]int{-1, 0, 1, -1, 1, -1, 0, 1}
	parityDZ = [8]int{-1, -1, -1, 0, 0, 1, 1, 1}
)

type parityPlayer struct {
	live                    bool
	x, z, level             int
	lastX, lastZ, lastLevel int
	originX, originZ        int
	appearance              []byte
	lastAppearance          int
	needAppearance          bool
	faceEntity              int
	orientX, orientZ        int
}

type parityNpc struct {
	live             bool
	x, z, level      int
	ntype            int
	faceEntity       int
	orientX, orientZ int
}

func paritySha(parts [][]byte) string {
	h := sha256.New()
	var n [4]byte
	for _, part := range parts {
		binary.BigEndian.PutUint32(n[:], uint32(len(part)))
		h.Write(n[:])
		h.Write(part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func parityBytes(rng *parityRng, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(rng.n(256))
	}
	return out
}

func parityText(rng *parityRng, n int) string {
	out := make([]byte, n)
	for i := range out {
		out[i] = byte(32 + rng.n(95))
	}
	return string(out)
}

func joinIDs(ids []int32) string {
	var sb strings.Builder
	for i, id := range ids {
		if i > 0 {
			sb.WriteByte(',')
		}
		fmt.Fprintf(&sb, "%d", id)
	}
	return sb.String()
}

// runParityScenario replays sc and returns one digest record per tick. With
// dump set it also returns the undigested trace, one line per packet and one
// block per probe, in the format gen.ts writes under RSBUF_PARITY_DUMP.
func runParityScenario(sc *parityScenario, dump bool) (ticks []parityTick, trace []string) {
	rng := newParityRng(sc.Seed)
	b := New()
	pl := make([]parityPlayer, sc.MaxPlayers+1)
	np := make([]parityNpc, sc.MaxNpcs)

	// Three draws when level is asked for and the scenario has levels, two
	// otherwise.
	place := func(x, z, level *int) {
		*x = parityCX + rng.n(2*sc.Spread+1) - sc.Spread
		*z = parityCZ + rng.n(2*sc.Spread+1) - sc.Spread
		if level != nil {
			*level = 0
			if sc.Levels > 1 {
				*level = rng.n(sc.Levels)
			}
		}
	}

	join := func(pid int) {
		p := &pl[pid]
		b.AddPlayer(int32(pid))
		place(&p.x, &p.z, &p.level)
		p.live = true
		p.lastX, p.lastZ, p.lastLevel = -1, -1, -1
		p.originX, p.originZ = p.x, p.z
		p.appearance = nil
		p.lastAppearance = -1
		p.needAppearance = true
		p.faceEntity = -1
		p.orientX, p.orientZ = -1, -1
	}

	spawn := func(nid int) {
		n := &np[nid]
		n.ntype = rng.n(2000)
		b.AddNpc(int32(nid), int32(n.ntype))
		place(&n.x, &n.z, &n.level)
		n.live = true
		n.faceEntity = -1
		n.orientX, n.orientZ = -1, -1
	}

	for pid := 1; pid <= sc.Players; pid++ {
		join(pid)
	}
	for nid := range sc.Npcs {
		spawn(nid)
	}

	phaseAt := func(tick int) *parityPhase {
		for i := range sc.Phases {
			if tick < sc.Phases[i].Until {
				return &sc.Phases[i]
			}
		}
		return &sc.Phases[len(sc.Phases)-1]
	}

	for tick := range sc.Ticks {
		ph := phaseAt(tick)

		for pid := 1; pid <= sc.MaxPlayers; pid++ {
			if pl[pid].live {
				if rng.n(1000) < ph.Leave {
					b.RemovePlayer(int32(pid))
					pl[pid].live = false
				}
			} else if rng.n(1000) < ph.Join {
				join(pid)
			}
		}
		for nid := range sc.MaxNpcs {
			if np[nid].live {
				if rng.n(1000) < ph.NpcLeave {
					b.RemoveNpc(int32(nid))
					np[nid].live = false
				}
			} else if rng.n(1000) < ph.NpcJoin {
				spawn(nid)
			}
		}

		for pid := 1; pid <= sc.MaxPlayers; pid++ {
			p := &pl[pid]
			if !p.live {
				continue
			}

			tele, jump := false, false
			walkDir, runDir := -1, -1
			r := rng.n(1000)
			switch {
			case r < ph.Tele:
				place(&p.x, &p.z, nil)
				tele = true
				jump = rng.n(2) == 1
			case r < ph.Tele+ph.Far:
				p.x = parityCX + 300 + rng.n(40)
				p.z = parityCZ + 300 + rng.n(40)
				tele = true
				jump = true
			case r < ph.Tele+ph.Far+ph.Walk:
				walkDir = rng.n(8)
				p.x += parityDX[walkDir]
				p.z += parityDZ[walkDir]
				if rng.n(3) == 0 {
					runDir = rng.n(8)
					p.x += parityDX[runDir]
					p.z += parityDZ[runDir]
				}
			}
			if rng.n(1000) < ph.Level {
				p.level = rng.n(4)
				tele = true
			}
			active := !(rng.n(1000) < ph.Inactive)
			visibility := VisibilityDefault
			if rng.n(1000) < ph.Hard {
				visibility = VisibilityHard
			}
			if abs(p.x-p.originX) > 36 || abs(p.z-p.originZ) > 36 {
				p.originX, p.originZ = p.x, p.z
			}

			masks := 0
			faceX, faceZ := -1, -1
			damage, damageType, damage2, damageType2 := -1, -1, -1, -1
			anim, animDelay := -1, -1
			var say *string
			var chat []byte
			color, effect, ignored := 0, 0, 0
			spot, spotHeight, spotDelay := -1, -1, -1
			exSX, exSZ, exEX, exEZ, exBegin, exEnd, exDir := -1, -1, -1, -1, -1, -1, -1
			if sc.Mask > 0 {
				if p.needAppearance || rng.n(1000) < sc.Mask>>2 {
					masks |= MaskAppearance
					p.appearance = parityBytes(rng, 1+rng.n(sc.AppLen))
					p.lastAppearance = tick + 1
					p.needAppearance = false
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskAnim
					anim = rng.n(4000)
					animDelay = rng.n(8)
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskFaceEntity
					p.faceEntity = -1
					if rng.n(4) != 0 {
						p.faceEntity = rng.n(40000)
					}
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskSay
					say = new(parityText(rng, rng.n(24)))
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskDamage
					damage = rng.n(60)
					damageType = rng.n(3)
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskFaceCoord
					faceX = p.x*2 + 1 + rng.n(9) - 4
					faceZ = p.z*2 + 1 + rng.n(9) - 4
					p.orientX, p.orientZ = faceX, faceZ
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskChat
					chat = parityBytes(rng, rng.n(60))
					color = rng.n(12)
					effect = rng.n(3)
					ignored = rng.n(3)
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskSpotAnim
					spot = rng.n(1000)
					spotHeight = rng.n(200)
					spotDelay = rng.n(100)
				}
				if rng.n(1000) < sc.Mask>>1 {
					masks |= MaskExactMove
					exSX, exSZ = p.x, p.z
					exEX = p.x + rng.n(5) - 2
					exEZ = p.z + rng.n(5) - 2
					exBegin = rng.n(60)
					exEnd = exBegin + rng.n(60)
					exDir = rng.n(4)
				}
				if rng.n(1000) < sc.Mask {
					masks |= MaskDamage2
					damage2 = rng.n(60)
					damageType2 = rng.n(3)
				}
			}

			b.ComputePlayer(int32(pid),
				p.x, p.level, p.z, p.originX, p.originZ, tele, jump, int8(runDir), int8(walkDir), visibility, 0, active, uint32(masks),
				p.appearance, int32(p.lastAppearance), int32(p.faceEntity), int32(faceX), int32(faceZ), int32(p.orientX), int32(p.orientZ),
				int32(damage), int32(damageType), int32(damage2), int32(damageType2), int32(10+pid%90), 99,
				int32(anim), int32(animDelay), say, chat, uint8(color), uint8(effect), uint8(ignored), int32(spot), int32(spotHeight), int32(spotDelay),
				int32(exSX), int32(exSZ), int32(exEX), int32(exEZ), int32(exBegin), int32(exEnd), int32(exDir),
			)
		}

		for nid := range sc.MaxNpcs {
			n := &np[nid]
			if !n.live {
				continue
			}

			tele, jump := false, false
			walkDir, runDir := -1, -1
			r := rng.n(1000)
			switch {
			case r < ph.NpcTele:
				place(&n.x, &n.z, nil)
				tele = true
				jump = rng.n(2) == 1
			case r < ph.NpcTele+ph.NpcWalk:
				walkDir = rng.n(8)
				n.x += parityDX[walkDir]
				n.z += parityDZ[walkDir]
				if rng.n(6) == 0 {
					runDir = rng.n(8)
					n.x += parityDX[runDir]
					n.z += parityDZ[runDir]
				}
			}
			active := !(rng.n(1000) < ph.NpcInactive)

			masks := 0
			faceX, faceZ := -1, -1
			damage, damageType, damage2, damageType2 := -1, -1, -1, -1
			anim, animDelay := -1, -1
			var say *string
			spot, spotHeight, spotDelay := -1, -1, -1
			if sc.Mask > 0 {
				if rng.n(1000) < sc.Mask {
					masks |= NpcMaskDamage2
					damage2 = rng.n(60)
					damageType2 = rng.n(3)
				}
				if rng.n(1000) < sc.Mask {
					masks |= NpcMaskAnim
					anim = rng.n(4000)
					animDelay = rng.n(8)
				}
				if rng.n(1000) < sc.Mask {
					masks |= NpcMaskFaceEntity
					n.faceEntity = -1
					if rng.n(4) != 0 {
						n.faceEntity = rng.n(40000)
					}
				}
				if rng.n(1000) < sc.Mask {
					masks |= NpcMaskSay
					say = new(parityText(rng, rng.n(24)))
				}
				if rng.n(1000) < sc.Mask {
					masks |= NpcMaskDamage
					damage = rng.n(60)
					damageType = rng.n(3)
				}
				if rng.n(1000) < sc.Mask>>1 {
					masks |= NpcMaskChangeType
					n.ntype = rng.n(2000)
				}
				if rng.n(1000) < sc.Mask {
					masks |= NpcMaskSpotAnim
					spot = rng.n(1000)
					spotHeight = rng.n(200)
					spotDelay = rng.n(100)
				}
				if rng.n(1000) < sc.Mask {
					masks |= NpcMaskFaceCoord
					faceX = n.x*2 + 1 + rng.n(9) - 4
					faceZ = n.z*2 + 1 + rng.n(9) - 4
					n.orientX, n.orientZ = faceX, faceZ
				}
			}

			// NPC_INFO has no jump bit at this pin; the draw above stays so the
			// script's rng stream is the one gen.ts produces.
			_ = jump
			b.ComputeNpc(int32(nid), int32(n.ntype),
				n.x, n.level, n.z, tele, int8(runDir), int8(walkDir), active, uint32(masks),
				int32(n.faceEntity), int32(faceX), int32(faceZ), int32(n.orientX), int32(n.orientZ),
				int32(damage), int32(damageType), int32(damage2), int32(damageType2), int32(5+nid%50), 60,
				int32(anim), int32(animDelay), say, int32(spot), int32(spotHeight), int32(spotDelay),
			)
		}

		var pis, nis [][]byte
		var probe strings.Builder
		for pid := 1; pid <= sc.Observers; pid++ {
			p := &pl[pid]
			if !p.live {
				continue
			}
			if rng.n(1000) < ph.Reconnect {
				b.CleanupPlayerBuildArea(int32(pid))
			}
			dx := abs(p.lastX - p.x)
			dz := abs(p.lastZ - p.z)
			rebuild := p.lastLevel != p.level
			pos := rng.n(sc.PosMax + 1)
			pi := b.PlayerInfo.Encode(b, pos, int32(pid), dx, dz, rebuild)
			// NPC_INFO follows PLAYER_INFO, so the pos it sees is that
			// packet's framed size: opcode + 2-byte length + payload.
			ni := b.NpcInfo.Encode(b, 3+len(pi), int32(pid), dx, dz, rebuild)
			pis = append(pis, pi)
			nis = append(nis, ni)

			// What the wasm exports reveal (hasPlayer / hasNpc): the tracked
			// sets in id order. Twin: the seenPlayers / seenNpcs loops in gen.ts.
			build := b.players[pid].Build
			var seenPlayers, seenNpcs []int32
			for other := 1; other <= sc.MaxPlayers; other++ {
				if build.Players.Contains(int32(other)) {
					seenPlayers = append(seenPlayers, int32(other))
				}
			}
			for nid := range sc.MaxNpcs {
				if build.Npcs.Contains(int32(nid)) {
					seenNpcs = append(seenNpcs, int32(nid))
				}
			}
			fmt.Fprintf(&probe, "%d|%s|%s\n", pid, joinIDs(seenPlayers), joinIDs(seenNpcs))
			if dump {
				trace = append(trace,
					fmt.Sprintf("t%d p%d pi %x", tick, pid, pi),
					fmt.Sprintf("t%d p%d ni %x", tick, pid, ni))
			}
		}
		for nid := range sc.MaxNpcs {
			if np[nid].live {
				fmt.Fprintf(&probe, "n%d:%d\n", nid, b.GetNpcObservers(int32(nid)))
			}
		}
		if dump {
			trace = append(trace, fmt.Sprintf("t%d probe\n%s", tick, probe.String()))
		}

		ticks = append(ticks, parityTick{
			Probe: paritySha([][]byte{[]byte(probe.String())}),
			PI:    paritySha(pis),
			NI:    paritySha(nis),
		})

		b.Cleanup()
		for pid := 1; pid <= sc.MaxPlayers; pid++ {
			p := &pl[pid]
			p.lastX, p.lastZ, p.lastLevel = p.x, p.z, p.level
		}
	}
	return ticks, trace
}

func loadParityFile(t *testing.T) *parityFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "tsparity", "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file parityFile
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	return &file
}

// TestTSParityCases runs the hand-written cases in
// testdata/tsparity/expected.json: each step that produces a packet, a
// tracked set or an observer count must give exactly what Engine-TS's rsbuf
// module gave for it. The cases and what each one shows are described in
// the file itself ("about" and "note").
func TestTSParityCases(t *testing.T) {
	file := loadParityFile(t)
	if len(file.Cases) == 0 {
		t.Fatal("no cases in expected.json")
	}
	for i := range file.Cases {
		c := &file.Cases[i]
		t.Run(c.Name, func(t *testing.T) {
			b := New()
			for n := range c.Steps {
				step := &c.Steps[n]
				got, ok := runParityStep(t, b, step)
				if ok && got != step.Want {
					t.Errorf("step %d (%s pid=%d nid=%d pos=%d) %s\n got  %s\n TS   %s",
						n, step.Op, step.PID, step.NID, step.Pos, step.Note, got, step.Want)
				}
			}
		})
	}
}

// TestTSParity compares pkg/rsbuf with Engine-TS's rsbuf module over the
// scenarios in testdata/tsparity/expected.json.
//
// A failure names the first tick that differs. To see what differs, set
// RSBUF_PARITY_DUMP to a directory: the test writes <scenario>.go.txt there,
// and gen.ts run with the same variable writes <scenario>.ts.txt in the same
// format, so the two can be diffed.
func TestTSParity(t *testing.T) {
	file := loadParityFile(t)
	if len(file.Scenarios) == 0 {
		t.Fatal("no scenarios in expected.json")
	}
	dumpDir := os.Getenv("RSBUF_PARITY_DUMP")

	for i := range file.Scenarios {
		sc := &file.Scenarios[i]
		t.Run(sc.Name, func(t *testing.T) {
			got, trace := runParityScenario(sc, dumpDir != "")
			if dumpDir != "" {
				path := filepath.Join(dumpDir, sc.Name+".go.txt")
				if err := os.WriteFile(path, []byte(strings.Join(trace, "\n")+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if len(got) != len(sc.Expect) {
				t.Fatalf("ran %d ticks, expected.json has %d", len(got), len(sc.Expect))
			}
			for tick := range got {
				want := sc.Expect[tick]
				if got[tick].PI != want.PI {
					t.Errorf("tick %d: PLAYER_INFO bytes differ from TS", tick)
				}
				if got[tick].NI != want.NI {
					t.Errorf("tick %d: NPC_INFO bytes differ from TS", tick)
				}
				if got[tick].Probe != want.Probe {
					t.Errorf("tick %d: build-area state differs from TS", tick)
				}
				if t.Failed() {
					t.Fatalf("first difference from %s at tick %d", file.Source, tick)
				}
			}
		})
	}
}
