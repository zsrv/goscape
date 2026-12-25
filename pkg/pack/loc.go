package pack

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/colorconv"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// LocShapeSuffix maps a shape number (the TS enum's *value*) to the
// 2-character suffix used in shape-specific model name synthesis.
//
// TS source: tools/pack/config/LocConfig.ts:9-32 (TS enum reverse-map
// lookup via numeric-string indexing).
var LocShapeSuffix = map[int]string{
	0:  "_1",
	1:  "_2",
	2:  "_3",
	3:  "_4",
	4:  "_q",
	5:  "_w",
	6:  "_r",
	7:  "_e",
	8:  "_t",
	9:  "_5",
	10: "_8",
	11: "_9",
	12: "_a",
	13: "_s",
	14: "_d",
	15: "_f",
	16: "_g",
	17: "_h",
	18: "_z",
	19: "_x",
	20: "_c",
	21: "_v",
	22: "_0",
}

// locShapeCentrepieceStraight is shape value 10 (suffix "_8"), the
// centrepiece-straight shape that gets first-pass priority: the raw
// (unsuffixed) model name resolves directly to this shape (TS
// LocConfig.ts:329-336 @4c95f87e; upstream 3b653372).
const locShapeCentrepieceStraight = 10

// locModelShape pairs a resolved model id with its shape value, used to
// stage opcode-1 emission after the model name resolution loop.
//
// TS source: tools/pack/config/PackShared.ts LocModelShape.
type locModelShape struct {
	model int
	shape int
}

// locBooleanKeys is the set of keys parsed as IsConfigBoolean-gated
// booleans. raiseobject joined at rev-254.
// TS source: tools/pack/config/LocConfig.ts:54-61 @ 2e3bcf43.
var locBooleanKeys = map[string]struct{}{
	"blockwalk":         {},
	"blockrange":        {},
	"active":            {},
	"hillskew":          {},
	"sharelight":        {},
	"occlude":           {},
	"mirror":            {},
	"shadow":            {},
	"forcedecor":        {},
	"breakroutefinding": {},
	"raiseobject":       {},
}

// locNumberKeys is the set of keys parsed as signed/unsigned integers
// via TS parseInt (accepts 0x-prefixed hex). TS source: LocConfig.ts:44-52.
var locNumberKeys = map[string]struct{}{
	"width":       {},
	"length":      {},
	"wallwidth":   {},
	"ambient":     {},
	"contrast":    {},
	"mapfunction": {},
	"resizex":     {},
	"resizey":     {},
	"resizez":     {},
	"mapscene":    {},
	"offsetx":     {},
	"offsety":     {},
	"offsetz":     {},
}

// locStringKeys is the set of keys whose raw value passes through as a
// string (subject to the 1000-char limit). model2..model5 joined at
// rev-254 ("defer parsing to packing stage" — note model1 is NOT a
// valid key). multivar and multiloc joined at rev-289; the packer resolves
// them. TS source: codecs/loc.ts:6 @d27dc320.
var locStringKeys = map[string]struct{}{
	"name":   {},
	"desc":   {},
	"op1":    {},
	"op2":    {},
	"op3":    {},
	"op4":    {},
	"op5":    {},
	"model":  {},
	"model2": {},
	"model3": {},
	"model4": {},
	"model5": {},

	"multivar": {},
	"multiloc": {},
}

// parseLocConfigFor returns the per-key=value parser for .loc config
// blocks. Closure-captures three name-map registries plus paramLookups +
// ParamTypeConfigs for `param=` resolution. `model{N}` values pass
// through raw — model resolution is deferred to the packer
// (resolveLocModels), matching TS LocConfig.ts:41.
//
// TS source: tools/pack/config/LocConfig.ts:35-168.
func parseLocConfigFor(categoryPack, seqPack, texturePack *PackFile, lk *paramLookups, paramTypes *objtype.ParamTypeConfigs) ParseFn {
	return func(key, value string) (ConfigValue, bool, error) {
		// Strict-named simple cases first.

		if _, ok := locStringKeys[key]; ok {
			if len(value) > 1000 {
				return nil, true, fmt.Errorf("%s value exceeds 1000 chars", key)
			}
			return value, true, nil
		}

		if _, ok := locNumberKeys[key]; ok {
			n, ok := parseConfigNumber(value)
			if !ok {
				return nil, true, fmt.Errorf("invalid number for %s: %s: %w", key, value, ErrInvalidNumber)
			}
			return jsnum.ToInt(n), true, nil
		}

		if _, ok := locBooleanKeys[key]; ok {
			if !IsConfigBoolean(value) {
				return nil, true, fmt.Errorf("invalid boolean for %s: %s: %w", key, value, ErrInvalidBoolean)
			}
			return GetConfigBoolean(value), true, nil
		}

		// Variadic-suffix and lookup cases.

		// TS LocConfig.ts:98-104. The `parseInt(key[5]) > 9` guard can never
		// fire (one character), so every recol-prefixed key is valid, and
		// the value is a bare parseInt with no NaN check: NaN converts as
		// colour 0.
		if strings.HasPrefix(key, "recol") {
			return colorconv.Rgb15toHsl16(jsnum.ToInt(jsnum.ParseInt(value))), true, nil
		}

		// TS LocConfig.ts:105-116: same never-firing guard.
		if strings.HasPrefix(key, "retex") {
			texIdx := texturePack.GetByName(value)
			if texIdx == -1 {
				return nil, true, fmt.Errorf("unknown texture: %s", value)
			}
			return texIdx, true, nil
		}

		switch key {
		case "category":
			idx := categoryPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown category: %s", value)
			}
			return idx, true, nil
		case "anim":
			idx := seqPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown anim: %s: %w", value, ErrUnknownAnim)
			}
			return idx, true, nil
		case "param":
			name, vstr, ok := strings.Cut(value, ",")
			if !ok {
				return nil, true, fmt.Errorf("param missing comma: %s", value)
			}
			pid, found := paramTypes.ConfigNames[name]
			if !found {
				return nil, true, fmt.Errorf("unknown param: %s: %w", name, ErrUnknownParam)
			}
			pt := paramTypes.Configs[pid]
			if pt == nil {
				return nil, true, fmt.Errorf("unknown param: %s: %w", name, ErrUnknownParam)
			}
			v, err := lookupParamValue(pt.Type, vstr, lk)
			if err != nil {
				return nil, true, fmt.Errorf("param %s value: %w", name, err)
			}
			return ParamValue{ID: pt.ID, Type: pt.Type, Value: v}, true, nil
		case "forceapproach":
			flags := 0b1111
			switch value {
			case "north":
				flags &^= 0b0001
			case "east":
				flags &^= 0b0010
			case "south":
				flags &^= 0b0100
			case "west":
				flags &^= 0b1000
			}
			return flags, true, nil
		}

		// `model`/`model2`..`model5` are handled by locStringKeys above —
		// at the 254 pin TS enumerates them in stringKeys (LocConfig.ts:41)
		// rather than prefix-matching, so e.g. `model1` or `modelfoo` is an
		// invalid KEY. (The pre-254 Go prefix catch-all was retired with the
		// stringKeys expansion.) Resolution stays deferred to the packer,
		// which DOES prefix-match when collecting srcModels
		// (LocConfig.ts:196 startsWith('model')).

		// `op{N}` — handled by locStringKeys above for op1..op5. Anything
		// starting with "op" beyond op1..op5 falls through to unknown.

		return nil, false, nil
	}
}

// resolveLocModels mirrors the TS model-resolution loop at
// LocConfig.ts:326-349 @4c95f87e (upstream 3b653372). For each raw model
// name in srcModels:
//   - centrepiece_straight comes first in Content's data, so the RAW
//     (unsuffixed) name is probed first and, if present, resolved to
//     shape _8 (centrepiece_straight) directly — Content dropped the `_8`
//     filename suffix in the paired rename, so the raw name now IS the
//     centrepiece model.
//   - then every other shape suffix is probed in order.
//
// Returns the (model, shape) list to feed opcode 1 / 5, sorted by shape
// (centrepiece_straight first) per TS LocConfig.ts:350-356.
func resolveLocModels(srcModels []string, modelPack *PackFile, debugname string) ([]locModelShape, error) {
	var models []locModelShape
	for _, raw := range srcModels {
		// centrepiece_straight comes first in their data, so we check it
		// first — the raw (unsuffixed) name IS the centrepiece model since
		// TS LocConfig.ts:329-336 @4c95f87e (upstream 3b653372; Content
		// dropped the _8 filename suffix in the paired rename).
		if id := modelPack.GetByName(raw); id != -1 {
			models = append(models, locModelShape{model: id, shape: locShapeCentrepieceStraight})
		}

		// now we can check the rest of the shapes.
		for shape := 0; shape <= 22; shape++ {
			if shape == locShapeCentrepieceStraight {
				continue
			}
			if id := modelPack.GetByName(raw + LocShapeSuffix[shape]); id != -1 {
				models = append(models, locModelShape{model: id, shape: shape})
			}
		}
	}

	if len(srcModels) > 0 && len(models) == 0 {
		return nil, fmt.Errorf("%s: failed to find suitable loc models", debugname)
	}

	// TS LocConfig.ts:350-356: the collected list is sorted by shape with
	// centrepiece_straight first. Only observable with more than one
	// source model (a single model is already probed in this order): the
	// per-model groups are interleaved into one shape-ordered list.
	// Array.prototype.sort is stable, so equal shapes keep model order.
	slices.SortStableFunc(models, func(a, b locModelShape) int {
		switch {
		case a.shape == b.shape:
			return 0
		case a.shape == locShapeCentrepieceStraight:
			return -1
		case b.shape == locShapeCentrepieceStraight:
			return 1
		default:
			return a.shape - b.shape
		}
	})
	return models, nil
}

// packLocConfigs walks each id ∈ [0, locPack.Max), emitting per-id
// bodies into separate server + client PackedData buffers per
// LocConfig.ts:170-434.
//
// Server gets: opcode 61 (category), opcode 249 (params), opcode 250
// (debugname). Client gets everything else (1, 2, 3, 14-74).
//
// modelFlags is accepted for TS ConfigPackCallback parity and not written:
// what a loc's models are flagged for depends on where the loc is used
// (pkg/pack/modelflags).
//
// TS source: tools/pack/config/LocConfig.ts:170-434.
func packLocConfigs(configs map[string][]ConfigLine, locPack, modelPack, varbitPack *PackFile, modelFlags []int) (server, client *PackedData, err error) {
	server = NewPackedData(locPack.Max)
	client = NewPackedData(locPack.Max)

	for id := range locPack.Max {
		debugname := locPack.GetByID(id)
		if cfg, ok := configs[debugname]; ok {
			// First pass collectors (mirror TS L180-186).
			var (
				recolS    []int
				recolD    []int
				srcModels []string
				name      *string
				active    = -1
				desc      *string
				params    []ParamValue

				multiVarbit = -1
				multiLoc    []int
			)

			// Walk lines, emitting client-side opcodes inline where TS does,
			// and staging recol/model/param/name/active/desc for trailers.
			for _, line := range cfg {
				switch {
				case line.Key == "name":
					s := line.Value.(string)
					name = &s
				case line.Key == "desc":
					s := line.Value.(string)
					desc = &s
				case strings.HasPrefix(line.Key, "model"):
					srcModels = append(srcModels, line.Value.(string))
				case strings.HasPrefix(line.Key, "recol"):
					// TS LocConfig.ts:198,206: index = parseInt(key[5]) - 1 —
					// one character here, unlike the other families.
					idx, ok := keySuffixIndex(line.Key[5:min(len(line.Key), 6)])
					if !ok {
						break
					}
					n := line.Value.(int)
					if strings.HasSuffix(line.Key, "s") {
						recolS = setSparse(recolS, idx, n)
					} else {
						recolD = setSparse(recolD, idx, n)
					}
				case strings.HasPrefix(line.Key, "retex"):
					// Retextures pre-rev-465 share the recol slot.
					// TS LocConfig.ts:198,206: index = parseInt(key[5]) - 1 —
					// one character here, unlike the other families.
					idx, ok := keySuffixIndex(line.Key[5:min(len(line.Key), 6)])
					if !ok {
						break
					}
					n := line.Value.(int)
					if strings.HasSuffix(line.Key, "s") {
						recolS = setSparse(recolS, idx, n)
					} else {
						recolD = setSparse(recolD, idx, n)
					}
				case line.Key == "param":
					params = append(params, line.Value.(ParamValue))
				case line.Key == "width":
					client.P1(14)
					client.P1(uint8(line.Value.(int)))
				case line.Key == "length":
					client.P1(15)
					client.P1(uint8(line.Value.(int)))
				case line.Key == "blockwalk":
					if !line.Value.(bool) {
						client.P1(17)
					}
				case line.Key == "blockrange":
					if !line.Value.(bool) {
						client.P1(18)
					}
				case line.Key == "active":
					v := line.Value.(bool)
					client.P1(19)
					client.PBool(v)
					if v {
						active = 1
					} else {
						active = 0
					}
				case line.Key == "hillskew":
					if line.Value.(bool) {
						client.P1(21)
					}
				case line.Key == "sharelight":
					if line.Value.(bool) {
						client.P1(22)
					}
				case line.Key == "occlude":
					if line.Value.(bool) {
						client.P1(23)
					}
				case line.Key == "anim":
					client.P1(24)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "wallwidth":
					client.P1(28)
					client.P1(uint8(line.Value.(int)))
				case line.Key == "ambient":
					client.P1(29)
					client.P1(uint8(line.Value.(int)))
				case line.Key == "contrast":
					client.P1(39)
					client.P1(uint8(line.Value.(int)))
				case strings.HasPrefix(line.Key, "op"):
					// op1..op5 → opcode 30 + (N-1)
					nStr := line.Key[2:]
					n, perr := strconv.Atoi(nStr)
					if perr != nil {
						return nil, nil, fmt.Errorf("%s: invalid op key: %s", debugname, line.Key)
					}
					client.P1(uint8(30 + n - 1))
					client.PJStr(line.Value.(string))
				case line.Key == "mapfunction":
					client.P1(60)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "category":
					server.P1(61)
					server.P2(uint16(line.Value.(int)))
				case line.Key == "mirror":
					if line.Value.(bool) {
						client.P1(62)
					}
				case line.Key == "shadow":
					if !line.Value.(bool) {
						client.P1(64)
					}
				case line.Key == "resizex":
					client.P1(65)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "resizey":
					client.P1(66)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "resizez":
					client.P1(67)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "mapscene":
					client.P1(68)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "forceapproach":
					client.P1(69)
					client.P1(uint8(line.Value.(int)))
				case line.Key == "offsetx":
					client.P1(70)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "offsety":
					client.P1(71)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "offsetz":
					client.P1(72)
					client.P2(uint16(line.Value.(int)))
				case line.Key == "forcedecor":
					if line.Value.(bool) {
						client.P1(73)
					}
				case line.Key == "breakroutefinding":
					// TS source: tools/pack/config/LocConfig.ts:307-310 @ 2e3bcf43.
					if line.Value.(bool) {
						client.P1(74)
					}
				case line.Key == "raiseobject":
					// NEW at rev-254: always emits opcode 75 + pbool (no
					// true/false asymmetry, unlike 73/74).
					// TS source: tools/pack/config/LocConfig.ts:311-314 @ 2e3bcf43.
					client.P1(75)
					client.PBool(line.Value.(bool))
				case line.Key == "multivar":
					// codecs/loc.ts:188-193 @d27dc320.
					multiVarbit = varbitPack.GetByName(line.Value.(string))
					if multiVarbit == -1 {
						return nil, nil, fmt.Errorf("%s: unknown multivar: %s", debugname, line.Value.(string))
					}
				case line.Key == "multiloc":
					// codecs/loc.ts:194-200 @d27dc320: `multiloc=<varbit
					// value>,<loc>`. A value without a line stays a hole,
					// which packs as 65535.
					index, loc, _ := strings.Cut(line.Value.(string), ",")
					loc, _, _ = strings.Cut(loc, ",")
					locID := locPack.GetByName(loc)
					if locID == -1 {
						return nil, nil, fmt.Errorf("%s: unknown multiloc: %s", debugname, loc)
					}
					idx, ok := keyIndex(index)
					if !ok {
						break
					}
					for len(multiLoc) <= idx {
						multiLoc = append(multiLoc, 0xffff)
					}
					multiLoc[idx] = locID
				}
			}

			// recol trailer: opcode 40 + p1(count) + per-entry p2 p2.
			if len(recolS) > 0 {
				client.P1(40)
				client.P1(uint8(len(recolS)))
				for k := range recolS {
					client.P2(uint16(recolS[k]))
					var d int
					if k < len(recolD) {
						d = recolD[k]
					}
					client.P2(uint16(d))
				}
			}

			// Model resolution and opcode 1/5 emission. NEW at rev-254
			// (TS LocConfig.ts:377-402 @ 2e3bcf43): when EVERY resolved
			// shape is the centrepiece_straight default, the compact
			// opcode-5 form is written — p1(count) + p2(model) per entry,
			// NO shape bytes. Any other shape mix keeps the opcode-1
			// (model, shape) pair form.
			models, mErr := resolveLocModels(srcModels, modelPack, debugname)
			if mErr != nil {
				return nil, nil, mErr
			}
			if len(models) > 0 {
				centrepieceOnly := true
				for _, m := range models {
					if m.shape != locShapeCentrepieceStraight {
						centrepieceOnly = false
						break
					}
				}

				if centrepieceOnly {
					client.P1(5)
					client.P1(uint8(len(models)))
					for _, m := range models {
						client.P2(uint16(m.model))
					}
				} else {
					client.P1(1)
					client.P1(uint8(len(models)))
					for _, m := range models {
						client.P2(uint16(m.model))
						client.P1(uint8(m.shape))
					}
				}
			}

			// Name forced-transmit edge case (TS L376-394).
			if name == nil && active != 0 && multiVarbit == -1 {
				shouldTransmit := active == 1
				if active == -1 {
					for _, m := range models {
						if m.shape == locShapeCentrepieceStraight {
							shouldTransmit = true
							break
						}
					}
				}
				if shouldTransmit {
					n := debugname
					name = &n
				}
			}

			if name != nil {
				client.P1(2)
				client.PJStr(*name)
			}

			if desc != nil {
				client.P1(3)
				client.PJStr(*desc)
			}

			// NEW at rev-289 (codecs/loc.ts:279-286 @d27dc320). The count
			// is the last index, not the number of entries.
			if multiVarbit != -1 {
				client.P1(77)
				client.P2(uint16(multiVarbit))
				client.P1(uint8(len(multiLoc) - 1))
				for _, id := range multiLoc {
					client.P2(uint16(id))
				}
			}

			// Params trailer (server).
			if len(params) > 0 {
				server.P1(249)
				server.P1(uint8(len(params)))
				for _, p := range params {
					server.P3(uint32(p.ID))
					isString := p.Type == objtype.ScriptVarTypeString
					server.PBool(isString)
					if isString {
						server.PJStr(p.Value.(string))
					} else {
						server.P4(uint32(p.Value.(int)))
					}
				}
			}
		}

		// Debugname trailer always on server when slot is named.
		if len(debugname) > 0 {
			server.P1(250)
			server.PJStr(debugname)
		}

		client.Next()
		server.Next()
	}

	return server, client, nil
}
