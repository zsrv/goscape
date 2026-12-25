package objtype

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	io "github.com/zsrv/goscape/pkg/io/jagfile"
	"github.com/zsrv/goscape/pkg/io/packet"
)

// SeqType is a single seq.dat config record (animation sequence).
// Mirrors Engine-TS/src/cache/config/SeqType.ts at @ba0a2ae0.
type SeqType struct {
	ConfigType
	FrameCount       int     // TS SeqType.ts:72 (@ba0a2ae0)
	Frames           []int32 // nil = unset
	IFrames          []int32 // nil = unset; 65535 in source is normalised to -1 (TS L91)
	Delay            []int32 // per-frame delay; 0 → SeqFrame.Delay fallback (TS L105)
	Loops            int     // -1 default
	WalkMerge        []int32 // nil = unset; last entry = 9999999 sentinel (TS L116)
	Reachforward     bool
	Priority         int // 5 default
	ReplaceHeldLeft  int // -1 default
	ReplaceHeldRight int // -1 default
	MaxLoops         int // 99 default
	// precalculated for seqlength
	// TS SeqType.ts:88 (@ba0a2ae0) — "precalculated for seqlength"
	Duration int

	// frames is an unexported back-reference to the SeqFrame registry
	// used by Decode for the delay-fallback. parseSeqTypes sets it
	// before invoking DecodeType.
	frames *SeqFrameConfigs
}

// NewSeqType returns a SeqType with TS-faithful defaults.
// TS SeqType.ts:70-88 (@ba0a2ae0)
func NewSeqType(id int) *SeqType {
	return &SeqType{
		ID:               id,
		Loops:            -1,
		Priority:         5,
		ReplaceHeldLeft:  -1,
		ReplaceHeldRight: -1,
		MaxLoops:         99,
	}
}

// frameDelay is `SeqFrame.instances[id].delay` (SeqType.ts:99 @ba0a2ae0). An
// id without a frame is a TypeError there, and the config load fails. A world
// without a frame table at all (a test's cache) gives 0.
func (t *SeqType) frameDelay(id int) (int, error) {
	if t.frames == nil || len(t.frames.Instances) == 0 {
		return 0, nil
	}
	if id < 0 || id >= len(t.frames.Instances) {
		return 0, fmt.Errorf("seq %d: there is no frame %d", t.ID, id)
	}
	return t.frames.Instances[id].Delay, nil
}

// Decode dispatches on the seq config opcode, matching TS SeqType.decode
// at Engine-TS/src/cache/config/SeqType.ts:90-176 (@ba0a2ae0).
func (t *SeqType) Decode(code uint8, dat *packet.Packet) error {
	switch code {
	case 1:
		// TS SeqType.ts:91-118 (@ba0a2ae0)
		t.FrameCount = int(dat.G1())
		t.Frames = make([]int32, t.FrameCount)
		t.IFrames = make([]int32, t.FrameCount)
		t.Delay = make([]int32, t.FrameCount)
		for i := range t.FrameCount {
			t.Frames[i] = int32(dat.G2())

			v := int32(dat.G2())
			if v == 65535 {
				v = -1 // TS L101 normalisation
			}
			t.IFrames[i] = v

			d := int32(dat.G2())
			if d == 0 {
				frameDelay, err := t.frameDelay(int(t.Frames[i]))
				if err != nil {
					return err
				}
				d = int32(frameDelay)
			}
			if d == 0 {
				d = 1 // TS L109
			}
			t.Delay[i] = d
			t.Duration += int(d)
		}
	case 2:
		t.Loops = int(dat.G2())
	case 3:
		count := int(dat.G1())
		t.WalkMerge = make([]int32, count+1)
		for i := range count {
			t.WalkMerge[i] = int32(dat.G1())
		}
		t.WalkMerge[count] = 9999999 // TS L128
	case 4:
		t.Reachforward = true
	case 5:
		t.Priority = int(dat.G1())
	case 6:
		t.ReplaceHeldLeft = int(dat.G2())
	case 7:
		t.ReplaceHeldRight = int(dat.G2())
	case 8:
		t.MaxLoops = int(dat.G1())
	case 250:
		t.DebugName = dat.GJStrLF()
	default:
		return fmt.Errorf("unrecognized seq config code %d", code)
	}
	return nil
}

// PostDecode performs post-load fixups after both server and client config
// streams have been decoded. Mirrors TS SeqType.postDecode() at
// Engine-TS/src/cache/config/SeqType.ts:148-175 (@ba0a2ae0).
func (t *SeqType) PostDecode() {
	// TS SeqType.ts:149-157 — if frameCount === 0, create 1-frame stubs.
	if t.FrameCount == 0 {
		t.FrameCount = 1
		t.Frames = []int32{-1}
		t.IFrames = []int32{-1}
		t.Delay = []int32{-1}
	}
}

// SeqTypeConfigs is the parsed registry of all sequence config records.
type SeqTypeConfigs struct {
	ConfigNames map[string]int
	Configs     []*SeqType
}

// Count returns len(Configs) as the TS-equivalent SeqType.count static
// (Player.ts L1841 / Npc.ts L452 read this directly). Returns 0 on a
// nil receiver so consumers don't have to nil-guard separately.
func (c *SeqTypeConfigs) Count() int {
	if c == nil {
		return 0
	}
	return len(c.Configs)
}

// LoadSeqTypes parses server/seq.dat + client/config jag → seq.dat into
// a SeqTypeConfigs registry. The frames argument is captured by each
// *SeqType for the delay-fallback inside Decode. Returns an empty
// registry with nil error when server/seq.dat is absent (silent-on-missing,
// matching TS SeqType.load at Engine-TS/.../SeqType.ts:10-29 (@ba0a2ae0)).
func LoadSeqTypes(dir string, frames *SeqFrameConfigs) (*SeqTypeConfigs, error) {
	server, err := packet.Load(filepath.Join(dir, "server", "seq.dat"), false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &SeqTypeConfigs{ConfigNames: map[string]int{}}, nil
		}
		return nil, err
	}

	clientJag, err := io.LoadJagfile(filepath.Join(dir, "client", "config"))
	if err != nil {
		return nil, err
	}

	return parseSeqTypes(server, clientJag, frames)
}

func parseSeqTypes(server *packet.Packet, clientJag *io.Jagfile, frames *SeqFrameConfigs) (*SeqTypeConfigs, error) {
	count := int(server.G2())
	configs := make([]*SeqType, count)
	configNames := make(map[string]int, count)

	client, err := clientJag.Read("seq.dat")
	if err != nil {
		return nil, err
	}
	client.Pos = 2 // skip client-side count header (matches idktype.go pattern)

	for id := range count {
		config := NewSeqType(id)
		config.frames = frames
		if err := DecodeType(server, config); err != nil {
			return nil, err
		}
		if err := DecodeType(client, config); err != nil {
			return nil, err
		}
		// TS SeqType.ts:37 (@ba0a2ae0) — config.postDecode()
		config.PostDecode()
		configs[id] = config
		if config.DebugName != "" {
			configNames[config.DebugName] = id
		}
	}

	return &SeqTypeConfigs{ConfigNames: configNames, Configs: configs}, nil
}

// ByName returns the SeqType matching the given debugname, or nil
// if no match exists. Mirrors TS SeqType.getByName. Uses the
// ConfigNames index built at load time — O(1) on name-indexed configs,
// O(N) linear-scan fallback for test fixtures or stale indices.
// Consumed by dispatchDebugproc in modules/world/handlers_game.go (NAI-189).
func (c *SeqTypeConfigs) ByName(name string) *SeqType {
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
