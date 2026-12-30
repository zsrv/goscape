package objtype

import (
	"fmt"
	"path/filepath"

	io "github.com/zsrv/goscape/pkg/io/jagfile"
	packet2 "github.com/zsrv/goscape/pkg/io/packet"
)

// NpcStat* are indices into NpcType.Stats for combat-relevant attributes
// (attack, defence, strength, hitpoints, ranged, magic). Exported so that
// modules/world and other callers can reference stat slots by name rather
// than magic index.
const (
	NpcStatAttack    = 0
	NpcStatDefence   = 1
	NpcStatStrength  = 2
	NpcStatHitpoints = 3
	NpcStatRanged    = 4
	NpcStatMagic     = 5
	NpcStatCount     = 6 // Total number of stat slots; matches TS NpcStat enum.
)

// MoveRestrict values (mirror of Engine-TS/src/engine/entity/MoveRestrict.ts).
const (
	MoveRestrictNormal        = 0
	MoveRestrictBlocked       = 1
	MoveRestrictBlockedNormal = 2
	MoveRestrictIndoors       = 3
	MoveRestrictOutdoors      = 4
	MoveRestrictNoMove        = 5
	MoveRestrictPassthru      = 6
)

// BlockWalk values (mirror of Engine-TS/src/engine/entity/BlockWalk.ts).
const (
	BlockWalkNone = 0
	BlockWalkNPC  = 1
	BlockWalkAll  = 2
)

// NPCMode values. Full enum mirroring Engine-TS/src/engine/entity/NpcMode.ts.
const (
	NPCModeNull            = -1
	NPCModeNone            = 0
	NPCModeWander          = 1
	NPCModePatrol          = 2
	NPCModePlayerEscape    = 3
	NPCModePlayerFollow    = 4
	NPCModePlayerFace      = 5
	NPCModePlayerFaceClose = 6

	// OPPLAYER — [ai_opplayerN,npc]
	NPCModeOpPlayer1 = 7
	NPCModeOpPlayer2 = 8
	NPCModeOpPlayer3 = 9
	NPCModeOpPlayer4 = 10
	NPCModeOpPlayer5 = 11

	// APPLAYER — [ai_applayerN,npc]
	NPCModeApPlayer1 = 12
	NPCModeApPlayer2 = 13
	NPCModeApPlayer3 = 14
	NPCModeApPlayer4 = 15
	NPCModeApPlayer5 = 16

	// OPLOC — [ai_oplocN,npc]
	NPCModeOpLoc1 = 17
	NPCModeOpLoc2 = 18
	NPCModeOpLoc3 = 19
	NPCModeOpLoc4 = 20
	NPCModeOpLoc5 = 21

	// APLOC — [ai_aplocN,npc]
	NPCModeApLoc1 = 22
	NPCModeApLoc2 = 23
	NPCModeApLoc3 = 24
	NPCModeApLoc4 = 25
	NPCModeApLoc5 = 26

	// OPOBJ — [ai_opobjN,npc]
	NPCModeOpObj1 = 27
	NPCModeOpObj2 = 28
	NPCModeOpObj3 = 29
	NPCModeOpObj4 = 30
	NPCModeOpObj5 = 31

	// APOBJ — [ai_apobjN,npc]
	NPCModeApObj1 = 32
	NPCModeApObj2 = 33
	NPCModeApObj3 = 34
	NPCModeApObj4 = 35
	NPCModeApObj5 = 36

	// OPNPC — [ai_opnpcN,npc]
	NPCModeOpNpc1 = 37
	NPCModeOpNpc2 = 38
	NPCModeOpNpc3 = 39
	NPCModeOpNpc4 = 40
	NPCModeOpNpc5 = 41

	// APNPC — [ai_apnpcN,npc]
	NPCModeApNpc1 = 42
	NPCModeApNpc2 = 43
	NPCModeApNpc3 = 44
	NPCModeApNpc4 = 45
	NPCModeApNpc5 = 46

	// QUEUE — [ai_queueN,npc] dispatched by Npc.consumeHuntTarget.
	NPCModeQueue1  = 47
	NPCModeQueue2  = 48
	NPCModeQueue3  = 49
	NPCModeQueue4  = 50
	NPCModeQueue5  = 51
	NPCModeQueue6  = 52
	NPCModeQueue7  = 53
	NPCModeQueue8  = 54
	NPCModeQueue9  = 55
	NPCModeQueue10 = 56
	NPCModeQueue11 = 57
	NPCModeQueue12 = 58
	NPCModeQueue13 = 59
	NPCModeQueue14 = 60
	NPCModeQueue15 = 61
	NPCModeQueue16 = 62
	NPCModeQueue17 = 63
	NPCModeQueue18 = 64
	NPCModeQueue19 = 65
	NPCModeQueue20 = 66
)

type NpcType struct {
	ConfigType
	Name string
	// NameSet records that the config carried a name at all. TS keeps
	// `name: string | null = null` (NpcType.ts:72) and reads it with `??`,
	// which tells a name that was never given (null: fall back) from one
	// given as the empty string (kept). One npc in the 274 content has
	// the latter — regicide_willothewisp1 — so the difference is real.
	NameSet     bool
	Desc        string
	Size        uint8
	Models      []uint16
	Heads       []uint16
	ReadyAnim   int
	WalkAnim    int
	WalkAnimB   int
	WalkAnimR   int
	WalkAnimL   int
	RecolS      []uint16
	RecolD      []uint16
	Op          []string
	ResizeX     int
	ResizeY     int
	ResizeZ     int
	Minimap     bool
	VisLevel    int
	ResizeH     uint16
	ResizeV     uint16
	AlwaysOnTop bool
	Ambient     int8
	Contrast    int8
	HeadIcon    int
	TurnSpeed   int   // code 103, new in 254; default 32 (TS NpcType.ts:97,202-203 @43e02957)
	MultiVarBit int   // code 106, new in 291; default -1 (TS NpcType.ts:97-99 @4da090de)
	MultiVarp   int   // code 106: instead of a varbit; default -1
	MultiNpc    []int // code 106, indexed by the value of either; -1 = no npc for that value

	// server-side
	RegenRate   int
	Category    int
	WanderRange int
	// MaxRange defaults to -1 (unset) and is resolved by PostDecode to
	// WanderRange+2 — TS NpcType.ts:102,118-126 @1d25566c.
	MaxRange     int
	HuntRange    uint8
	Timer        int
	RespawnRate  uint16
	Stats        []uint16
	MoveRestrict int
	AttackRange  uint16
	HuntMode     int
	DefaultMode  int
	Members      bool
	BlockWalk    int
	Params       ParamMap
	PatrolCoord  []uint32
	PatrolDelay  []uint8
	GiveChase    bool
}

// PostDecode resolves the derived defaults that cannot be expressed as struct
// literals because they depend on other decoded fields. Mirrors TS
// NpcType.postDecode at Engine-TS/src/cache/config/NpcType.ts:118-126
// @1d25566c.
//
// Must run AFTER BOTH the server and client decode passes (TS NpcType.ts:40
// calls it once, after decodeType(server) and decodeType(client)) — running it
// between the two would resolve MaxRange against a WanderRange that the second
// pass could still overwrite.
func (t *NpcType) PostDecode() {
	if t.MaxRange == -1 {
		t.MaxRange = t.WanderRange + 2
	}

	if t.MaxRange < t.WanderRange {
		t.MaxRange = t.WanderRange
	}
}

func (t *NpcType) Decode(code uint8, dat *packet2.Packet) error {
	switch code {
	case 1:
		count := dat.G1()
		t.Models = make([]uint16, count)

		for i := range count {
			t.Models[i] = dat.G2()
		}
	case 2:
		t.Name = dat.GJStrLF()
		t.NameSet = true
	case 3:
		t.Desc = dat.GJStrLF()
	case 12:
		t.Size = dat.G1()
	case 13:
		t.ReadyAnim = int(dat.G2())
	case 14:
		t.WalkAnim = int(dat.G2())
	case 17:
		t.WalkAnim = int(dat.G2())
		t.WalkAnimB = int(dat.G2())
		t.WalkAnimR = int(dat.G2())
		t.WalkAnimL = int(dat.G2())
	case 26:
		t.WanderRange = int(dat.G2())
	case 27:
		t.MaxRange = int(dat.G2())
	case 18:
		t.Category = int(dat.G2())
	case 30, 31, 32, 33, 34, 35, 36, 37, 38, 39:
		// TS NpcType.ts:141-146 funnels all of codes 30-39 into a single
		// `op` array initialised to length 5; JS silently grows it when an
		// index >= 5 is written (codes 35-39 — foreign caches only: the
		// packer emits op1-5 → codes 30-34). Grow on demand to match,
		// instead of panicking on a fixed 5-slot index. The "hidden"
		// keyword is stored verbatim like TS: the op-click handler treats
		// null/"hidden" as blocked, but NPC_HASOP (`op[i] ? 1 : 0`) and
		// NC_OP report it as a present string, so coercing to "" here
		// would diverge from TS at those reads.
		idx := int(code) - 30
		if t.Op == nil {
			t.Op = make([]string, 5)
		}
		for len(t.Op) <= idx {
			t.Op = append(t.Op, "")
		}
		t.Op[idx] = dat.GJStrLF()
	case 40:
		count := dat.G1()

		t.RecolS = make([]uint16, count)
		t.RecolD = make([]uint16, count)

		for i := range count {
			t.RecolS[i] = dat.G2()
			t.RecolD[i] = dat.G2()
		}
	case 60:
		count := dat.G1()

		t.Heads = make([]uint16, count)

		for i := range count {
			t.Heads[i] = dat.G2()
		}
	case 74:
		t.Stats[NpcStatAttack] = dat.G2()
	case 75:
		t.Stats[NpcStatDefence] = dat.G2()
	case 76:
		t.Stats[NpcStatStrength] = dat.G2()
	case 77:
		t.Stats[NpcStatHitpoints] = dat.G2()
	case 78:
		t.Stats[NpcStatRanged] = dat.G2()
	case 79:
		t.Stats[NpcStatMagic] = dat.G2()
	case 90:
		t.ResizeX = int(dat.G2())
	case 91:
		t.ResizeY = int(dat.G2())
	case 92:
		t.ResizeZ = int(dat.G2())
	case 93:
		t.Minimap = false
	case 95:
		t.VisLevel = int(dat.G2())
	case 97:
		t.ResizeH = dat.G2()
	case 98:
		t.ResizeV = dat.G2()
	case 99:
		// TS NpcType.ts:193-194
		t.AlwaysOnTop = true
	case 100:
		// TS NpcType.ts:195-196
		t.Ambient = dat.G1B()
	case 101:
		// TS NpcType.ts:197-198
		t.Contrast = dat.G1B()
	case 102:
		// TS NpcType.ts:199-200
		t.HeadIcon = int(dat.G2())
	case 103:
		// TS NpcType.ts:202-203, new in 254
		t.TurnSpeed = int(dat.G2())
	case 106:
		// New in 291 (TS NpcType.ts:218-236 @4da090de): the npc a player
		// sees follows a variable of theirs.
		t.MultiVarBit, t.MultiVarp, t.MultiNpc = decodeMulti(dat)
	case 202:
		t.HuntRange = dat.G1()
	case 203:
		t.Timer = int(dat.G2())
	case 204:
		t.RespawnRate = dat.G2()
	case 206:
		t.MoveRestrict = int(dat.G1())
	case 207:
		t.AttackRange = dat.G2()
	case 208:
		t.BlockWalk = int(dat.G1())
	case 209:
		t.HuntMode = int(dat.G1())
	case 210:
		t.DefaultMode = int(dat.G1())
	case 211:
		t.Members = true
	case 212:
		count := dat.G1()

		t.PatrolCoord = make([]uint32, count)
		t.PatrolDelay = make([]uint8, count)

		for i := range count {
			t.PatrolCoord[i] = dat.G4()
			t.PatrolDelay[i] = dat.G1()
		}
	case 213:
		t.GiveChase = false
	case 214:
		t.RegenRate = int(dat.G2())
	case 249:
		t.Params = DecodeParams(dat)
	case 250:
		t.DebugName = dat.GJStrLF()
	default:
		return fmt.Errorf("unrecognized npc config code %d", code)
	}

	return nil
}

func NewNpcType(id int) *NpcType {
	return &NpcType{
		ID:          id,
		Size:        1,
		ReadyAnim:   -1,
		WalkAnim:    -1,
		WalkAnimB:   -1,
		WalkAnimR:   -1,
		WalkAnimL:   -1,
		ResizeX:     -1,
		ResizeY:     -1,
		ResizeZ:     -1,
		Minimap:     true,
		VisLevel:    -1,
		ResizeH:     128,
		ResizeV:     128,
		HeadIcon:    -1,
		TurnSpeed:   32,
		MultiVarBit: -1,
		MultiVarp:   -1,

		// server-side
		RegenRate:    100,
		Category:     -1,
		WanderRange:  5,
		MaxRange:     -1, // unset; PostDecode derives WanderRange+2
		Timer:        -1,
		RespawnRate:  100, // 1 minute
		Stats:        []uint16{1, 1, 1, 1, 1, 1},
		MoveRestrict: MoveRestrictNormal,
		HuntMode:     -1,
		DefaultMode:  NPCModeWander,
		BlockWalk:    BlockWalkNPC,
		Params:       make(ParamMap),
		PatrolCoord:  make([]uint32, 0),
		PatrolDelay:  make([]uint8, 0),
		GiveChase:    true,
	}
}

type NPCTypeConfigs struct {
	ConfigNames map[string]int
	Configs     []*NpcType
}

func LoadNPCTypes(dir string) (*NPCTypeConfigs, error) {
	server, err := packet2.Load(filepath.Join(dir, "server", "npc.dat"), false)
	if err != nil {
		return nil, err
	}

	clientJag, err := io.LoadJagfile(filepath.Join(dir, "client", "config"))
	if err != nil {
		return nil, err
	}

	ntc, err := parseNPCTypes(server, clientJag)
	if err != nil {
		return nil, err
	}

	return ntc, nil
}

func parseNPCTypes(server *packet2.Packet, clientJag *io.Jagfile) (*NPCTypeConfigs, error) {
	count := int(server.G2())

	configs := make([]*NpcType, count)
	configNames := make(map[string]int, count)

	client, err := clientJag.Read("npc.dat")
	if err != nil {
		return nil, err
	}
	client.Pos = 2

	for id := range count {
		config := NewNpcType(id)

		if err := DecodeType(server, config); err != nil {
			return nil, err
		}
		if err := DecodeType(client, config); err != nil {
			return nil, err
		}
		config.PostDecode()

		configs[id] = config

		if config.DebugName != "" {
			configNames[config.DebugName] = id
		}
	}

	ptc := &NPCTypeConfigs{
		ConfigNames: configNames,
		Configs:     configs,
	}

	return ptc, nil
}

// ByName returns the NpcType matching the given debugname, or nil
// if no match exists. Mirrors TS NpcType.getByName. Uses the
// ConfigNames index built at load time — O(1) on name-indexed configs,
// O(N) only if ConfigNames is unpopulated (test fixtures) or stale.
// Consumed by ::npcadd in modules/world/handlers_game.go (NAI-187).
func (c *NPCTypeConfigs) ByName(name string) *NpcType {
	if c == nil {
		return nil
	}
	if id, ok := c.ConfigNames[name]; ok {
		if id >= 0 && id < len(c.Configs) {
			return c.Configs[id]
		}
	}
	for _, t := range c.Configs {
		if t != nil && t.DebugName == name {
			return t
		}
	}
	return nil
}
