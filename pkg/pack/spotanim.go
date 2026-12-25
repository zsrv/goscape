package pack

import (
	"fmt"
	"strings"

	"github.com/zsrv/goscape/pkg/colorconv"
	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// spotanimNumberKeys mirrors TS SpotAnimConfig.ts:8-12 numberKeys[].
var spotanimNumberKeys = map[string]struct{}{
	"resizeh":  {},
	"resizev":  {},
	"angle":    {},
	"ambient":  {},
	"contrast": {},
}

// spotanimBooleanKeys is the set of boolean keys (codecs/spotanim.ts @8a984057).
var spotanimBooleanKeys = map[string]struct{}{
	"hasalpha": {},
}

// parseSpotAnimConfigFor returns the per-key=value parser for .spotanim
// config blocks. Closure-captures modelPack + seqPack.
//
// NAI-195-D-DEADBRANCH-OMITTED: empty TS stringKeys[] branch omitted.
//
// TS source: tools/pack/config/SpotAnimConfig.ts:5-90.
func parseSpotAnimConfigFor(modelPack, seqPack *PackFile) ParseFn {
	return func(key, value string) (ConfigValue, bool, error) {
		if _, ok := spotanimNumberKeys[key]; ok {
			n, ok := parseConfigNumber(value)
			if !ok {
				return nil, true, fmt.Errorf("invalid number for %s: %s: %w", key, value, ErrInvalidNumber)
			}
			switch key {
			case "resizeh", "resizev":
				if n < 0 || n > 512 {
					return nil, true, fmt.Errorf("%s out of range [0,512]: %v: %w", key, n, ErrOutOfRange)
				}
			case "angle":
				if n < 0 || n > 360 {
					return nil, true, fmt.Errorf("%s out of range [0,360]: %v: %w", key, n, ErrOutOfRange)
				}
			case "ambient", "contrast":
				if n < -128 || n > 127 {
					return nil, true, fmt.Errorf("%s out of range [-128,127]: %v: %w", key, n, ErrOutOfRange)
				}
			}
			return jsnum.ToInt(n), true, nil
		}
		if _, ok := spotanimBooleanKeys[key]; ok {
			if !IsConfigBoolean(value) {
				return nil, true, fmt.Errorf("invalid boolean for %s: %s: %w", key, value, ErrInvalidBoolean)
			}
			return GetConfigBoolean(value), true, nil
		}
		if key == "model" {
			idx := modelPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown model: %s: %w", value, ErrUnknownModel)
			}
			return idx, true, nil
		}
		if key == "anim" {
			idx := seqPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown anim: %s: %w", value, ErrUnknownAnim)
			}
			return idx, true, nil
		}
		// TS SpotAnimConfig.ts:77-83. The `parseInt(key[5]) > 9` guard can
		// never fire (one character), so every recol-prefixed key is valid,
		// and the value is a bare parseInt with no NaN check: NaN converts
		// as colour 0.
		if strings.HasPrefix(key, "recol") {
			return colorconv.Rgb15toHsl16(jsnum.ToInt(jsnum.ParseInt(value))), true, nil
		}
		return nil, false, nil
	}
}

// packSpotAnimConfigs emits the per-id body for .spotanim configs.
//
// Per TS, the recol opcode index is decoded from the key suffix as
// `parseInt(key[5:len-1]) - 1`; `*s` keys map to opcode 40+index,
// `*d` keys map to opcode 50+index. Note this is independent of the
// parser's single-char gate (`parseInt(key[5]) > 9`).
//
// Server-side: opcode 250 + pjstr(debugname) when debugname.length > 0.
//
// modelFlags is indexed by model id (size = Model PackFile max). The
// spotanim packer writes 0x2 flags for model references per
// TS SpotAnimConfig.ts:107 @ 9aadcec4.
//
// TS source: tools/pack/config/SpotAnimConfig.ts:92-152.
func packSpotAnimConfigs(configs map[string][]ConfigLine, spotanimPack *PackFile, modelFlags []int) (server, client *PackedData) {
	server = NewPackedData(spotanimPack.Max)
	client = NewPackedData(spotanimPack.Max)

	for id := range spotanimPack.Max {
		debugname := spotanimPack.GetByID(id)
		cfg := configs[debugname]

		for _, line := range cfg {
			key := line.Key
			switch {
			case key == "model":
				v := line.Value.(int)
				client.P1(1)
				client.P2(uint16(v))
				if modelFlags != nil {
					modelFlags[v] |= 0x2 // TS SpotAnimConfig.ts:107
				}
			case key == "anim":
				client.P1(2)
				client.P2(uint16(line.Value.(int)))
			case key == "hasalpha":
				if line.Value.(bool) {
					client.P1(3)
				}
			case key == "resizeh":
				client.P1(4)
				client.P2(uint16(line.Value.(int)))
			case key == "resizev":
				client.P1(5)
				client.P2(uint16(line.Value.(int)))
			case key == "angle":
				client.P1(6)
				client.P2(uint16(line.Value.(int)))
			case key == "ambient":
				client.P1(7)
				client.P1(uint8(line.Value.(int)))
			case key == "contrast":
				client.P1(8)
				client.P1(uint8(line.Value.(int)))
			case strings.HasPrefix(key, "recol"):
				// TS SpotAnimConfig.ts:123-131: index = parseInt(key.
				// substring(5, length - 1)) - 1, used in arithmetic (not as
				// an array index): a suffix with no number makes the opcode
				// NaN, which p1 writes as 0. Any key not ending in 's' is
				// the 'd' form.
				index := jsnum.ParseInt(key[5:max(len(key)-1, 5)]) - 1
				if strings.HasSuffix(key, "s") {
					client.P1(uint8(jsnum.ToInt(40 + index)))
				} else {
					client.P1(uint8(jsnum.ToInt(50 + index)))
				}
				client.P2(uint16(line.Value.(int)))
			}
		}

		if len(debugname) > 0 {
			server.P1(250)
			server.PJStr(debugname)
		}

		client.Next()
		server.Next()
	}
	return server, client
}
