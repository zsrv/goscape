package pack

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/colorconv"
	"github.com/zsrv/goscape/pkg/objtype"
	"github.com/zsrv/goscape/pkg/util/jsnum"
)

// objStringKeys is the set of keys parsed as raw strings (subject to
// the 1000-char limit). TS source: ObjConfig.ts:12-16.
var objStringKeys = map[string]struct{}{
	"name": {},
	"desc": {},
	"op1":  {}, "op2": {}, "op3": {}, "op4": {}, "op5": {},
	"iop1": {}, "iop2": {}, "iop3": {}, "iop4": {}, "iop5": {},
}

// objNumberKeys is the set of keys parsed as signed/unsigned integers
// via TS parseInt (accepts 0x-prefixed hex). TS source: ObjConfig.ts:18-23 (244).
var objNumberKeys = map[string]struct{}{
	"2dzoom":      {},
	"2dxan":       {},
	"2dyan":       {},
	"2dxof":       {},
	"2dyof":       {},
	"2dzan":       {},
	"cost":        {},
	"respawnrate": {},
	"resizex":     {},
	"resizey":     {},
	"resizez":     {},
	"ambient":     {},
	"contrast":    {},
}

// objBooleanKeys is the set of keys parsed as IsConfigBoolean-gated
// booleans. TS source: ObjConfig.ts:23-25.
var objBooleanKeys = map[string]struct{}{
	"code9":     {},
	"stackable": {},
	"members":   {},
	"tradeable": {},
}

// objModelKeys is the set of keys whose value is a model name resolved
// against modelPack (returns the integer id). TS source: ObjConfig.ts:63.
var objModelKeys = map[string]struct{}{
	"model":      {},
	"manwear2":   {},
	"womanwear2": {},
	"manwear3":   {},
	"womanwear3": {},
	"manhead":    {},
	"womanhead":  {},
	"manhead2":   {},
	"womanhead2": {},
}

// objWearPosKeys is the set of keys whose value is one of the wearpos
// names (resolved by objWearPosID). TS source: ObjConfig.ts:84.
var objWearPosKeys = map[string]struct{}{
	"wearpos":  {},
	"wearpos2": {},
	"wearpos3": {},
}

// objWearPosID mirrors ObjType.getWearPosId at
// src/cache/config/ObjType.ts:99-132. Returns -1 for unknown names.
func objWearPosID(name string) int {
	switch name {
	case "hat":
		return 0
	case "back":
		return 1
	case "front":
		return 2
	case "righthand":
		return 3
	case "torso":
		return 4
	case "lefthand":
		return 5
	case "arms":
		return 6
	case "legs":
		return 7
	case "head":
		return 8
	case "hands":
		return 9
	case "feet":
		return 10
	case "jaw":
		return 11
	case "ring":
		return 12
	case "quiver":
		return 13
	}
	return -1
}

// objManWomanWearPair is the parsed value of manwear=/womanwear= lines.
// TS returns the JS array [model, offset] (ObjConfig.ts:107). Goscape
// uses a small struct so the packer can type-assert one value cleanly.
type objManWomanWearPair struct {
	Model  int
	Offset int
}

// objCountPair is the parsed value of count{N}= lines.
// TS returns the JS array [obj, count] (ObjConfig.ts:157). Goscape uses
// a small struct so the packer can type-assert one value cleanly.
type objCountPair struct {
	Obj   int
	Count int
}

// parseObjConfigFor returns the per-key=value parser for .obj config
// blocks. Closure-captures four name-map registries plus paramLookups +
// ParamTypeConfigs for `param=` resolution.
//
// TS source: tools/pack/config/ObjConfig.ts:10-193.
func parseObjConfigFor(modelPack, categoryPack, seqPack, objPack *PackFile, lk *paramLookups, paramTypes *objtype.ParamTypeConfigs) ParseFn {
	return func(key, value string) (ConfigValue, bool, error) {
		// Strict-named simple cases first.

		if _, ok := objStringKeys[key]; ok {
			if len(value) > 1000 {
				return nil, true, fmt.Errorf("%s value exceeds 1000 chars", key)
			}
			return value, true, nil
		}

		if _, ok := objNumberKeys[key]; ok {
			n, ok := parseConfigNumber(value)
			if !ok {
				return nil, true, fmt.Errorf("invalid number for %s: %s: %w", key, value, ErrInvalidNumber)
			}
			return jsnum.ToInt(n), true, nil
		}

		if _, ok := objBooleanKeys[key]; ok {
			if !IsConfigBoolean(value) {
				return nil, true, fmt.Errorf("invalid boolean for %s: %s: %w", key, value, ErrInvalidBoolean)
			}
			return GetConfigBoolean(value), true, nil
		}

		if _, ok := objModelKeys[key]; ok {
			idx := modelPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown model: %s: %w", value, ErrUnknownModel)
			}
			return idx, true, nil
		}

		if _, ok := objWearPosKeys[key]; ok {
			idx := objWearPosID(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown wearpos: %s", value)
			}
			return idx, true, nil
		}

		// Variadic-suffix cases.

		// TS ObjConfig.ts:72-78. The `parseInt(key[5]) > 9` guard can never
		// fire (one character), so every recol-prefixed key is valid, and
		// the value is a bare parseInt with no NaN check: a value with no
		// number is NaN, written by p2 as 0.
		if strings.HasPrefix(key, "recol") {
			return jsnum.ToInt(jsnum.ParseInt(value)), true, nil
		}

		if strings.HasPrefix(key, "count") && len(key) > len("count") {
			// count{N}=objname,count → [obj, count]
			parts := strings.Split(value, ",")
			if len(parts) < 2 {
				return nil, true, fmt.Errorf("count expects 'obj,count': %s", value)
			}
			obj := objPack.GetByName(parts[0])
			if obj == -1 {
				return nil, true, fmt.Errorf("unknown obj: %s: %w", parts[0], ErrUnknownObj)
			}
			// TS ObjConfig.ts:154-157: bare parseInt + isNaN + range.
			c, ok := parseLenientInt(parts[1])
			if !ok || c < 1 || c > 65535 {
				return nil, true, fmt.Errorf("invalid count: %s", parts[1])
			}
			return objCountPair{Obj: obj, Count: jsnum.ToInt(c)}, true, nil
		}

		switch key {
		case "code10":
			idx := seqPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown seq: %s: %w", value, ErrUnknownSeq)
			}
			return idx, true, nil

		case "manwear", "womanwear":
			parts := strings.Split(value, ",")
			if len(parts) < 2 {
				return nil, true, fmt.Errorf("%s expects 'model,offset': %s", key, value)
			}
			model := modelPack.GetByName(parts[0])
			if model == -1 {
				return nil, true, fmt.Errorf("unknown model: %s: %w", parts[0], ErrUnknownModel)
			}
			// TS ObjConfig.ts:104-107: bare parseInt + isNaN.
			offset, ok := parseLenientInt(parts[1])
			if !ok {
				return nil, true, fmt.Errorf("invalid offset: %s", parts[1])
			}
			return objManWomanWearPair{Model: model, Offset: jsnum.ToInt(offset)}, true, nil

		case "weight":
			// Resolve unit suffix → grams. TS ObjConfig.ts:111-131: the
			// text before the unit goes through Number() — "" is 0 and
			// anything that is not wholly a number is NaN — and nothing
			// checks for NaN: both range comparisons are false for it, so
			// a NaN weight is accepted and written by p2 as 0.
			var grams float64
			switch {
			case strings.Contains(value, "kg"):
				numStr, _, _ := strings.Cut(value, "kg")
				grams = jsnum.Number(numStr) * 1000
			case strings.Contains(value, "oz"):
				numStr, _, _ := strings.Cut(value, "oz")
				grams = jsnum.Number(numStr) * 28.3495
			case strings.Contains(value, "lb"):
				numStr, _, _ := strings.Cut(value, "lb")
				grams = jsnum.Number(numStr) * 453.592
			case strings.Contains(value, "g"):
				numStr, _, _ := strings.Cut(value, "g")
				grams = jsnum.Number(numStr)
			default:
				return nil, true, fmt.Errorf("invalid weight (missing unit): %s", value)
			}
			// The range check is on the unrounded grams (32767.5 is out).
			if grams < -32768 || grams > 32767 {
				return nil, true, fmt.Errorf("weight out of range: %v", grams)
			}
			return jsnum.ToInt(grams), true, nil

		case "dummyitem":
			switch value {
			case "graphic_only":
				return 1, true, nil
			case "inv_only":
				return 2, true, nil
			}
			return nil, true, fmt.Errorf("invalid dummyitem: %s", value)

		case "category":
			idx := categoryPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown category: %s", value)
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

		case "certlink", "certtemplate":
			idx := objPack.GetByName(value)
			if idx == -1 {
				return nil, true, fmt.Errorf("unknown obj: %s: %w", value, ErrUnknownObj)
			}
			return idx, true, nil
		}

		return nil, false, nil
	}
}

// packObjConfigs walks each id ∈ [0, objPack.Max), emitting per-id
// bodies into separate server + client PackedData buffers per
// ObjConfig.ts:197-444 (244).
//
// Cert/uncert pairing: when debugname starts with "cert_", the config
// slice is REPLACED with [{certlink, uncertID}, {certtemplate,
// template_for_cert_ID}] before per-key emit. Reverse-lookup ("cert_"+
// debugname → opcode 97 on server) runs at the end of the per-id loop
// for non-cert names (TS:439-444).
//
// Server gets: opcodes 13/14/15/27 (wearpos/tradeable), 75 (weight),
// 94 (category), 96 (dummyitem), 97-reverse-lookup, 201 (respawnrate),
// 249 (params), 250 (debugname). Client gets all other client-facing
// fields including the certlink/certtemplate emits at 97/98.
//
// modelFlags (indexed by model id, len = ModelPack.Max) is written by the
// packer during the per-id loop (T8, ObjConfig.ts:250-437, 244):
//   - manhead/womanhead/manhead2/womanhead2 → modelFlags[id] |= 0x80 inline
//   - after the key loop: members objs → model ids |= 0x40, worn ids |= 0x10
//   - non-members objs → model ids |= 0x20, worn ids |= 0x08
//
// modelFlags may be nil (tests, callers that don't need the index).
//
// TS source: tools/pack/config/ObjConfig.ts:197-444 (244).
func packObjConfigs(configs map[string][]ConfigLine, objPack *PackFile, modelFlags []int) (server, client *PackedData, err error) {
	server = NewPackedData(objPack.Max)
	client = NewPackedData(objPack.Max)

	templateForCert := objPack.GetByName("template_for_cert")
	// TS L200-202 prints a warning ("necessary template_for_cert does
	// not exist") but does not fail. Goscape silently tolerates -1; the
	// emit path only fires for cert_ debugnames, which require this id.

	for id := range objPack.Max {
		debugname := objPack.GetByID(id)

		var cfg []ConfigLine
		isCert := strings.HasPrefix(debugname, "cert_")
		if isCert {
			uncert := objPack.GetByName(debugname[len("cert_"):])
			if uncert == -1 {
				return nil, nil, fmt.Errorf("%s: Cert does not link to anything based on its name.", debugname)
			}
			cfg = []ConfigLine{
				{Key: "certlink", Value: uncert},
				{Key: "certtemplate", Value: templateForCert},
			}
		} else {
			// TS reads the config unguarded at this pin
			// (ObjConfig.ts:222-227 @3c16994c):
			//
			//	config = configs.get(debugname)!;
			//	...
			//	for (let j = 0; j < config.length; j++) {
			//
			// so an id in obj.pack that no .obj config defines - an orphan
			// line, or a gap in the ids (getById gives '') - throws
			// "undefined is not an object (evaluating 'config.length')" and
			// the pack exits 1. With build verification on, the orphan check
			// stops the pack before this; with it off this is what stops it.
			// goscape packed an empty entry and carried on. (Later pins guard
			// the lookup with `if (config)`.)
			var ok bool
			cfg, ok = configs[debugname]
			if !ok {
				return nil, nil, fmt.Errorf("obj %d (%q): pack/obj.pack has this id but no .obj config defines it "+
					"(Engine-TS: undefined is not an object (evaluating 'config.length'))", id, debugname)
			}
			// TS L222-240: if config has model= but no name=, synthesise
			// a name from debugname ("first letter upper + underscores → spaces").
			if cfg != nil {
				hasName := false
				hasModel := false
				for _, line := range cfg {
					switch line.Key {
					case "name":
						hasName = true
					case "model":
						hasModel = true
					}
				}
				if !hasName && hasModel && len(debugname) > 0 {
					synthesised := strings.ToUpper(debugname[:1]) + strings.ReplaceAll(debugname[1:], "_", " ")
					cfg = append(cfg, ConfigLine{Key: "name", Value: synthesised})
				}
			}
		}

		if cfg != nil {
			// First-pass collectors (mirror TS L245-253).
			var (
				recolS []int
				recolD []int
				name   *string
				params []ParamValue

				// model_index tracking (TS ObjConfig.ts:250-253, 244).
				modelIDs []int
				wornIDs  []int
				members  bool
			)

			for _, line := range cfg {
				key := line.Key

				switch {
				case key == "name":
					s := line.Value.(string)
					name = &s
				case strings.HasPrefix(key, "recol"):
					// TS ObjConfig.ts:261: index = parseInt(key.substring(5,
					// length - 1)) - 1 — every digit of the key, so recol10s
					// is slot 9.
					idx, ok := keySuffixIndex(key[5:max(len(key)-1, 5)])
					if !ok {
						break
					}
					n := line.Value.(int)
					if strings.HasSuffix(key, "s") {
						recolS = setSparse(recolS, idx, n)
					} else {
						recolD = setSparse(recolD, idx, n)
					}
				case key == "param":
					params = append(params, line.Value.(ParamValue))
				case key == "model":
					client.P1(1)
					client.P2(uint16(line.Value.(int)))
					modelIDs = append(modelIDs, line.Value.(int))
				case key == "desc":
					client.P1(3)
					client.PJStr(line.Value.(string))
				case key == "2dzoom":
					client.P1(4)
					client.P2(uint16(line.Value.(int)))
				case key == "2dxan":
					client.P1(5)
					client.P2(uint16(line.Value.(int)))
				case key == "2dyan":
					client.P1(6)
					client.P2(uint16(line.Value.(int)))
				case key == "2dxof":
					client.P1(7)
					client.P2(uint16(line.Value.(int)))
				case key == "2dyof":
					client.P1(8)
					client.P2(uint16(line.Value.(int)))
				case key == "code9":
					if line.Value.(bool) {
						client.P1(9)
					}
				case key == "code10":
					client.P1(10)
					client.P2(uint16(line.Value.(int)))
				case key == "stackable":
					if line.Value.(bool) {
						client.P1(11)
					}
				case key == "cost":
					client.P1(12)
					client.P4(uint32(line.Value.(int)))
				case key == "wearpos":
					server.P1(13)
					server.P1(uint8(line.Value.(int)))
				case key == "wearpos2":
					server.P1(14)
					server.P1(uint8(line.Value.(int)))
				case key == "tradeable":
					if !line.Value.(bool) {
						server.P1(15)
					}
				case key == "members":
					if line.Value.(bool) {
						client.P1(16)
						members = true
					}
				case key == "manwear":
					pair := line.Value.(objManWomanWearPair)
					client.P1(23)
					client.P2(uint16(pair.Model))
					client.P1(uint8(pair.Offset))
					wornIDs = append(wornIDs, pair.Model) // first tuple element (TS:325)
				case key == "manwear2":
					client.P1(24)
					client.P2(uint16(line.Value.(int)))
					wornIDs = append(wornIDs, line.Value.(int))
				case key == "womanwear":
					pair := line.Value.(objManWomanWearPair)
					client.P1(25)
					client.P2(uint16(pair.Model))
					client.P1(uint8(pair.Offset))
					wornIDs = append(wornIDs, pair.Model) // first tuple element (TS:335)
				case key == "womanwear2":
					client.P1(26)
					client.P2(uint16(line.Value.(int)))
					wornIDs = append(wornIDs, line.Value.(int))
				case key == "wearpos3":
					server.P1(27)
					server.P1(uint8(line.Value.(int)))
				case strings.HasPrefix(key, "iop"):
					n, perr := strconv.Atoi(key[3:])
					if perr != nil {
						return nil, nil, fmt.Errorf("%s: invalid iop key: %s", debugname, key)
					}
					client.P1(uint8(35 + n - 1))
					client.PJStr(line.Value.(string))
				case strings.HasPrefix(key, "op"):
					n, perr := strconv.Atoi(key[2:])
					if perr != nil {
						return nil, nil, fmt.Errorf("%s: invalid op key: %s", debugname, key)
					}
					client.P1(uint8(30 + n - 1))
					client.PJStr(line.Value.(string))
				case key == "weight":
					server.P1(75)
					server.P2(uint16(int16(line.Value.(int))))
				case key == "manwear3":
					client.P1(78)
					client.P2(uint16(line.Value.(int)))
					wornIDs = append(wornIDs, line.Value.(int))
				case key == "womanwear3":
					client.P1(79)
					client.P2(uint16(line.Value.(int)))
					wornIDs = append(wornIDs, line.Value.(int))
				case key == "manhead":
					client.P1(90)
					client.P2(uint16(line.Value.(int)))
					if modelFlags != nil {
						modelFlags[line.Value.(int)] |= 0x80 // TS:365 inline
					}
				case key == "womanhead":
					client.P1(91)
					client.P2(uint16(line.Value.(int)))
					if modelFlags != nil {
						modelFlags[line.Value.(int)] |= 0x80 // TS:369 inline
					}
				case key == "manhead2":
					client.P1(92)
					client.P2(uint16(line.Value.(int)))
					if modelFlags != nil {
						modelFlags[line.Value.(int)] |= 0x80 // TS:373 inline
					}
				case key == "womanhead2":
					client.P1(93)
					client.P2(uint16(line.Value.(int)))
					if modelFlags != nil {
						modelFlags[line.Value.(int)] |= 0x80 // TS:377 inline
					}
				case key == "category":
					server.P1(94)
					server.P2(uint16(line.Value.(int)))
				case key == "2dzan":
					client.P1(95)
					client.P2(uint16(line.Value.(int)))
				case key == "dummyitem":
					server.P1(96)
					server.P1(uint8(line.Value.(int)))
				case key == "certlink":
					client.P1(97)
					client.P2(uint16(line.Value.(int)))
				case key == "certtemplate":
					client.P1(98)
					client.P2(uint16(line.Value.(int)))
				case strings.HasPrefix(key, "count"):
					n, perr := strconv.Atoi(key[5:])
					if perr != nil {
						return nil, nil, fmt.Errorf("%s: invalid count key: %s", debugname, key)
					}
					pair := line.Value.(objCountPair)
					client.P1(uint8(100 + n - 1))
					client.P2(uint16(pair.Obj))
					client.P2(uint16(pair.Count))
				case key == "resizex":
					// TS ObjConfig.ts:400-402 (244): p1(110) p2(v)
					client.P1(110)
					client.P2(uint16(line.Value.(int)))
				case key == "resizey":
					// TS ObjConfig.ts:403-405 (244): p1(111) p2(v)
					client.P1(111)
					client.P2(uint16(line.Value.(int)))
				case key == "resizez":
					// TS ObjConfig.ts:406-408 (244): p1(112) p2(v)
					client.P1(112)
					client.P2(uint16(line.Value.(int)))
				case key == "ambient":
					// TS ObjConfig.ts:409-411 (244): p1(113) p1(v)
					client.P1(113)
					client.P1(uint8(line.Value.(int)))
				case key == "contrast":
					// TS ObjConfig.ts:412-414 (244): p1(114) p1(v)
					client.P1(114)
					client.P1(uint8(line.Value.(int)))
				case key == "respawnrate":
					server.P1(201)
					server.P2(uint16(line.Value.(int)))
				}
			}

			// Post-loop modelFlags application (TS ObjConfig.ts:421-437, 244).
			// After iterating all keys, apply flag bits based on members status.
			// manhead/womanhead inline bits already written above during key emit.
			if modelFlags != nil {
				if members {
					for _, id := range modelIDs {
						modelFlags[id] |= 0x40
					}
					for _, id := range wornIDs {
						modelFlags[id] |= 0x10
					}
				} else {
					for _, id := range modelIDs {
						modelFlags[id] |= 0x20
					}
					for _, id := range wornIDs {
						modelFlags[id] |= 0x08
					}
				}
			}

			// Reverse-lookup the certificate (TS L439-444). Only fires for
			// NON-cert names (cfg above is the synthesised pair for cert_).
			//
			// NAI-196-D-CERT-REVLOOKUP: TS enters the reverse-lookup block for
			// cert_ names (config is the synthesised pair = truthy) but gets -1
			// (no "cert_cert_X" names exist) and silently skips. Goscape guards
			// with !isCert for clarity; output is identical.
			if !isCert {
				cert := objPack.GetByName("cert_" + debugname)
				if cert != -1 {
					server.P1(97)
					server.P2(uint16(cert))
				}
			}

			// recol trailer (TS L396-409): opcode 40 + p1(count) + per
			// k: p2(s) + p2(d), with rgb15→hsl16 conversion when s>=100 or d>=100.
			if len(recolS) > 0 {
				client.P1(40)
				client.P1(uint8(len(recolS)))
				for k := range recolS {
					s := recolS[k]
					var d int
					if k < len(recolD) {
						d = recolD[k]
					}
					if s >= 100 || d >= 100 {
						client.P2(uint16(colorconv.Rgb15toHsl16(s)))
						client.P2(uint16(colorconv.Rgb15toHsl16(d)))
					} else {
						client.P2(uint16(s))
						client.P2(uint16(d))
					}
				}
			}

			// Name trailer (TS L411-414).
			if name != nil {
				client.P1(2)
				client.PJStr(*name)
			}

			// Params trailer (server, TS L416-431).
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

		// Debugname trailer on server when slot is named (TS L434-437).
		if len(debugname) > 0 {
			server.P1(250)
			server.PJStr(debugname)
		}

		client.Next()
		server.Next()
	}

	return server, client, nil
}
