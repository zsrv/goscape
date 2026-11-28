package script

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/zsrv/goscape/pkg/util/random"
	"log/slog"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zsrv/goscape/pkg/coordgrid"
	"github.com/zsrv/goscape/pkg/fonttype"
	"github.com/zsrv/goscape/pkg/objtype"
)

// This file replays testdata/ts274_*_vectors.txt: calls of the real command
// handlers of Engine-TS at the rev-274 pin (1d25566c), RUN under node on a
// real ScriptState by testdata/ts274gen, one call per line. Each file starts
// with a description of its columns. For every line the Go handler is given
// the same operand, the same bound entities, the same stacks, and must leave
// the same stacks, throw the same class of error, make the same requests of
// the entities and the world, and change the script state the same way.
//
// The entities are this package's mocks wrapped by the generated recorders
// of vectors_recmock_test.go, so "the same requests" means the same calls
// through the ActivePlayer / ActiveNpc / WorldVars / ... interfaces, with the
// same arguments in the same order. What the real entity then does with a
// call is modules/world's business and is not covered here.

// vecRow is one recorded call.
type vecRow struct {
	line        int
	op          string
	operand     int
	setup       string
	prep        []string
	ints        []int
	args        string // the int column as written, for messages
	strs        []string
	outcome     string
	wantInts    string
	wantStrs    []string
	wantEffects string
	raw         string
}

func (r *vecRow) String() string {
	return fmt.Sprintf("line %d: %s operand=%d setup=%s prep=%v ints=[%s] strs=%q", r.line, r.op, r.operand, r.setup, r.prep, r.args, r.strs)
}

// key identifies a call up to its set-up: the same command, operand, prep
// and inputs. Used to find "the same call with another set-up".
func (r *vecRow) key() string {
	return fmt.Sprintf("%s|%d|%v|%s|%q", r.op, r.operand, r.prep, r.args, r.strs)
}

type vecFile struct {
	toks map[string]int
	cfg  *vecConfigs
	rows []vecRow
	// bySetup maps key()+"|"+setup to the row.
	bySetup map[string]*vecRow
	// provider and scripts: see vecRegisterScripts.
	provider *Provider
	scripts  map[string]*ScriptFile
}

func (f *vecFile) tok(t *testing.T, s string) int {
	t.Helper()
	if v, ok := f.toks[s]; ok {
		return v
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("unknown token %q", s)
	}
	return n
}

// sibling returns the row that differs from r only in its set-up.
func (f *vecFile) sibling(r *vecRow, setup string) *vecRow {
	return f.bySetup[r.key()+"|"+setup]
}

func parseVectors(t *testing.T, data string) *vecFile {
	t.Helper()
	f := &vecFile{toks: map[string]int{"N": -1, "X": 99999}, cfg: newVecConfigs(), bySetup: map[string]*vecRow{}}
	for i, line := range strings.Split(data, "\n") {
		switch {
		case line == "":
		case strings.HasPrefix(line, "#tok "):
			p := strings.Fields(line)
			v, err := strconv.Atoi(p[2])
			if err != nil {
				t.Fatalf("line %d: %v", i+1, err)
			}
			f.toks[p[1]] = v
		case strings.HasPrefix(line, "#cfg "):
			kind, js, _ := strings.Cut(line[5:], " ")
			if err := f.cfg.add(kind, []byte(js)); err != nil {
				t.Fatalf("line %d: %v", i+1, err)
			}
		case strings.HasPrefix(line, "#"):
		default:
			p := strings.Split(line, "\t")
			if len(p) != 11 {
				t.Fatalf("line %d: %d fields", i+1, len(p))
			}
			r := vecRow{line: i + 1, op: p[0], operand: f.tok(t, p[1]), setup: p[2], args: p[4], outcome: p[6], wantInts: p[7], wantEffects: p[9], raw: p[10]}
			if r.setup == "-" {
				r.setup = ""
			}
			if p[3] != "" {
				r.prep = strings.Split(p[3], " ")
			}
			if p[4] != "" {
				for a := range strings.SplitSeq(p[4], ",") {
					r.ints = append(r.ints, f.tok(t, a))
				}
			}
			if err := json.Unmarshal([]byte(p[5]), &r.strs); err != nil {
				t.Fatalf("line %d: %v", i+1, err)
			}
			var after []*string
			if err := json.Unmarshal([]byte(p[8]), &after); err != nil {
				t.Fatalf("line %d: %v", i+1, err)
			}
			for _, s := range after {
				if s == nil { // pushString(undefined): reads back as ''
					r.wantStrs = append(r.wantStrs, "")
				} else {
					r.wantStrs = append(r.wantStrs, *s)
				}
			}
			f.rows = append(f.rows, r)
		}
	}
	for i := range f.rows {
		r := &f.rows[i]
		f.bySetup[r.key()+"|"+r.setup] = r
	}
	return f
}

// ---------------------------------------------------------------------------
// configs rebuilt from the "#cfg" lines

type vecConfigs struct {
	*mockConfigs
	dbTables map[int]*objtype.DbTableType
	dbRows   map[int]*objtype.DbRowType
	dbRowIDs []int // in file order, which is id order
	// extra holds the "#cfg" lines of kinds that are not config types
	// (fixture descriptions a single test reads), by kind.
	extra map[string][]json.RawMessage
}

func newVecConfigs() *vecConfigs {
	return &vecConfigs{
		mockConfigs: &mockConfigs{
			objs: map[int]*objtype.ObjType{}, objsByName: map[string]*objtype.ObjType{}, npcs: map[int]*objtype.NpcType{},
			locs: map[int]*objtype.LocType{}, enums: map[int]*objtype.EnumType{}, structs: map[int]*objtype.StructType{},
			params: map[int]*objtype.ParamType{}, invs: map[int]*objtype.InvType{}, idks: map[int]*objtype.IdkType{},
			spotAnimTypes: map[int]*objtype.SpotanimType{}, categories: map[int]*objtype.CategoryType{},
			varps: map[int]*objtype.VarPlayerType{}, varbits: map[int]*objtype.VarBitType{}, varns: map[int]*objtype.VarNpcType{},
			varss: map[int]*objtype.VarSharedType{}, seqs: map[int]*objtype.SeqType{}, hunts: map[int]*objtype.HuntType{},
			mesanims: map[int]*objtype.MesanimType{}, mesanimsByName: map[string]int{}, fonts: map[int]*fonttype.FontType{},
		},
		dbTables: map[int]*objtype.DbTableType{},
		dbRows:   map[int]*objtype.DbRowType{},
		extra:    map[string][]json.RawMessage{},
	}
}

func (c *vecConfigs) DbTableType(id int) *objtype.DbTableType { return c.dbTables[id] }
func (c *vecConfigs) DbRowType(id int) *objtype.DbRowType     { return c.dbRows[id] }
func (c *vecConfigs) DbRowsInTable(tableID int) []int {
	var out []int
	for _, id := range c.dbRowIDs {
		if c.dbRows[id].TableID == tableID {
			out = append(out, id)
		}
	}
	return out
}

// find is TS DbTableIndex (cache/config/DbTableIndex.ts) over the rows the
// file declares: per indexed column a value -> row ids lookup, keyed by the
// packed table/column/tuple-slot; an unindexed table has no lookups at all.
func (c *vecConfigs) find(match func(ints []int32, strs []string, i int) bool, packed int) []int {
	const indexed = 1 // DbTableType.INDEXED
	tuple := packed & 0xf
	key := packed
	if tuple != 0 {
		key = packed - 1
	}
	tableID := (key >> 12) & 0xffff
	column := (key >> 4) & 0x7f
	slot := key & 0xf
	table := c.dbTables[tableID]
	if table == nil || column >= len(table.Types) || table.Props[column]&indexed == 0 {
		return nil
	}
	width := len(table.Types[column])
	if width == 1 && slot != 0 || slot >= width {
		return nil
	}
	var out []int
	for _, id := range c.dbRowIDs {
		row := c.dbRows[id]
		if row.TableID != tableID || column >= len(row.IntValues) {
			continue
		}
		for i := range row.IntValues[column] {
			if (width == 1 || i%width == slot) && match(row.IntValues[column], row.StringValues[column], i) {
				out = append(out, id)
			}
		}
	}
	return out
}

func (c *vecConfigs) FindDbRowsInt(query int32, packed int) []int {
	return c.find(func(ints []int32, _ []string, i int) bool {
		return c.isIntSlot(packed, i) && ints[i] == query
	}, packed)
}

func (c *vecConfigs) FindDbRowsStr(query string, packed int) []int {
	return c.find(func(_ []int32, strs []string, i int) bool {
		return !c.isIntSlot(packed, i) && strs[i] == query
	}, packed)
}

func (c *vecConfigs) isIntSlot(packed, i int) bool {
	key := packed
	if packed&0xf != 0 {
		key--
	}
	types := c.dbTables[(key>>12)&0xffff].Types[(key>>4)&0x7f]
	return types[i%len(types)] != objtype.ScriptVarTypeString
}

func vecParams(raw [][2]any) objtype.ParamMap {
	if raw == nil {
		return nil
	}
	m := objtype.ParamMap{}
	for _, kv := range raw {
		k := uint32(kv[0].(float64))
		switch v := kv[1].(type) {
		case float64:
			m[k] = uint32(int32(v))
		case string:
			m[k] = v
		}
	}
	return m
}

func vecOps(raw []*string) []string {
	if raw == nil {
		return nil
	}
	out := make([]string, len(raw))
	for i, s := range raw {
		if s != nil {
			out[i] = *s
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

var vecConfigKinds = []string{
	"obj", "npc", "loc", "param", "enum", "struct", "dbtable", "dbrow", "seq", "spotanim", "idk", "hunt", "inv",
	"category", "mesanim", "font", "varp", "varbit", "varn", "vars",
}

func (c *vecConfigs) add(kind string, js []byte) error {
	if !slices.Contains(vecConfigKinds, kind) {
		c.extra[kind] = append(c.extra[kind], slices.Clone(js))
		return nil
	}
	var v struct {
		ID            int
		Name          *string
		DebugName     *string
		Desc          *string
		Category      int
		Members       bool
		Weight        int
		WearPos       int
		WearPos2      int
		WearPos3      int
		Cost          int
		Tradeable     bool
		Stackable     bool
		CertTemplate  int
		CertLink      int
		DummyItem     int
		Op            []*string
		Params        [][2]any
		Size          int
		VisLevel      int
		AttackRange   int
		RespawnRate   int
		BlockWalk     any
		Stats         []int
		Width         int
		Length        int
		Active        int
		Type          int
		DefaultInt    int
		DefaultString *string
		InputType     int
		OutputType    int
		Values        [][2]any
		Types         [][]int
		DefaultValues [][]any
		ColumnNames   []string
		Props         []int
		TableID       int
		ColumnValues  [][]any
		Duration      int
		Scope         int
		StackAll      bool
		Protect       bool
		RunWeight     bool
		DummyInv      bool
		Len           []int
		Advance       []int
		Transmit      bool
		Basevar       int
		Startbit      int
		Endbit        int
	}
	if err := json.Unmarshal(js, &v); err != nil {
		return err
	}
	base := objtype.ConfigType{ID: v.ID, DebugName: deref(v.DebugName)}
	switch kind {
	case "obj":
		o := objtype.NewObjType(v.ID)
		o.ConfigType = base
		o.Name, o.Desc, o.Category, o.Members, o.Weight = deref(v.Name), deref(v.Desc), v.Category, v.Members, v.Weight
		o.WearPos, o.WearPos2, o.WearPos3, o.Cost, o.Tradeable, o.Stackable = v.WearPos, v.WearPos2, v.WearPos3, v.Cost, v.Tradeable, v.Stackable
		o.CertTemplate, o.CertLink, o.DummyItem, o.Op, o.Params = v.CertTemplate, v.CertLink, v.DummyItem, vecOps(v.Op), vecParams(v.Params)
		c.objs[v.ID] = o
		if o.DebugName != "" {
			c.objsByName[o.DebugName] = o
		}
	case "npc":
		n := objtype.NewNpcType(v.ID)
		n.ConfigType = base
		n.Name, n.Desc, n.Category, n.Size, n.VisLevel = deref(v.Name), deref(v.Desc), v.Category, uint8(v.Size), v.VisLevel
		n.NameSet = v.Name != nil
		n.Op, n.AttackRange, n.RespawnRate, n.Params = vecOps(v.Op), uint16(v.AttackRange), uint16(v.RespawnRate), vecParams(v.Params)
		if b, ok := v.BlockWalk.(float64); ok {
			n.BlockWalk = int(b)
		}
		n.Stats = nil
		for _, s := range v.Stats {
			n.Stats = append(n.Stats, uint16(s))
		}
		c.npcs[v.ID] = n
	case "loc":
		l := objtype.NewLocType(v.ID)
		l.ConfigType = base
		l.Name, l.Desc, l.Category, l.Width, l.Length = deref(v.Name), deref(v.Desc), v.Category, v.Width, v.Length
		l.Op, l.Active, l.Params = vecOps(v.Op), v.Active, vecParams(v.Params)
		c.locs[v.ID] = l
	case "param":
		p := objtype.NewParamType(v.ID)
		p.ConfigType = base
		p.Type, p.DefaultInt = objtype.ScriptVarType(v.Type), int32(v.DefaultInt)
		// a string param without a default answers "null" (ParamHelper.getStringParam)
		p.DefaultString = "null"
		if v.DefaultString != nil {
			p.DefaultString = *v.DefaultString
		}
		c.params[v.ID] = p
	case "enum":
		e := objtype.NewEnumType(v.ID)
		e.ConfigType = base
		e.InputType, e.OutputType = objtype.ScriptVarType(v.InputType), objtype.ScriptVarType(v.OutputType)
		e.DefaultInt, e.DefaultString = int32(v.DefaultInt), deref(v.DefaultString)
		e.Values = map[int32]any{}
		for _, kv := range v.Values {
			switch x := kv[1].(type) {
			case float64:
				e.Values[int32(kv[0].(float64))] = int32(x)
			case string:
				e.Values[int32(kv[0].(float64))] = x
			}
		}
		c.enums[v.ID] = e
	case "struct":
		s := objtype.NewStructType(v.ID)
		s.ConfigType = base
		s.Params = vecParams(v.Params)
		c.structs[v.ID] = s
	case "dbtable":
		t := objtype.NewDbTableType(v.ID)
		t.ConfigType = base
		t.ColumnNames = v.ColumnNames
		for col, types := range v.Types {
			var ts []objtype.ScriptVarType
			for _, x := range types {
				ts = append(ts, objtype.ScriptVarType(x))
			}
			t.Types = append(t.Types, ts)
			var ints []int32
			var strs []string
			if col < len(v.DefaultValues) && v.DefaultValues[col] != nil {
				ints, strs = vecDbValues(v.DefaultValues[col])
			}
			t.DefaultInts = append(t.DefaultInts, ints)
			t.DefaultStrs = append(t.DefaultStrs, strs)
		}
		for _, p := range v.Props {
			t.Props = append(t.Props, uint8(p))
		}
		c.dbTables[v.ID] = t
	case "dbrow":
		r := objtype.NewDbRowType(v.ID)
		r.ConfigType = base
		r.TableID = v.TableID
		for col, types := range v.Types {
			var ts []objtype.ScriptVarType
			for _, x := range types {
				ts = append(ts, objtype.ScriptVarType(x))
			}
			r.Types = append(r.Types, ts)
			var ints []int32
			var strs []string
			if col < len(v.ColumnValues) {
				ints, strs = vecDbValues(v.ColumnValues[col])
			}
			r.IntValues = append(r.IntValues, ints)
			r.StringValues = append(r.StringValues, strs)
		}
		c.dbRows[v.ID] = r
		c.dbRowIDs = append(c.dbRowIDs, v.ID)
	case "seq":
		s := objtype.NewSeqType(v.ID)
		s.ConfigType = base
		s.Duration = v.Duration
		c.seqs[v.ID] = s
	case "spotanim":
		s := objtype.NewSpotanimType(v.ID)
		s.ConfigType = base
		c.spotAnimTypes[v.ID] = s
	case "idk":
		k := objtype.NewIdkType(v.ID)
		k.ConfigType = base
		k.Type = v.Type
		c.idks[v.ID] = k
	case "hunt":
		h := objtype.NewHuntType(v.ID)
		h.ConfigType = base
		c.hunts[v.ID] = h
	case "inv":
		it := objtype.NewInvType(v.ID)
		it.ConfigType = base
		it.Scope, it.Size, it.StackAll, it.Protect, it.RunWeight, it.DummyInv = v.Scope, v.Size, v.StackAll, v.Protect, v.RunWeight, v.DummyInv
		c.invs[v.ID] = it
	case "category":
		c.categories[v.ID] = objtype.NewCategoryType(v.ID)
	case "mesanim":
		m := objtype.NewMesanimType(v.ID)
		m.ConfigType = base
		copy(m.Len[:], v.Len)
		c.mesanims[v.ID] = m
		c.mesanimsByName[m.DebugName] = v.ID
	case "font":
		var adv [256]byte
		for i, a := range v.Advance {
			adv[i] = byte(a)
		}
		c.fonts[v.ID] = fonttype.FromAdvances(adv)
	case "varp":
		p := objtype.NewVarPlayerType(v.ID)
		p.ConfigType = base
		p.Type, p.Protect, p.Scope, p.Transmit = objtype.ScriptVarType(v.Type), v.Protect, v.Scope, v.Transmit
		c.varps[v.ID] = p
	case "varbit":
		b := objtype.NewVarBitType(v.ID)
		b.ConfigType = base
		b.Basevar, b.Startbit, b.Endbit = v.Basevar, v.Startbit, v.Endbit
		c.varbits[v.ID] = b
	case "varn":
		n := objtype.NewVarNpcType(v.ID)
		n.ConfigType = base
		n.Type = objtype.ScriptVarType(v.Type)
		c.varns[v.ID] = n
	case "vars":
		s := objtype.NewVarSharedType(v.ID)
		s.ConfigType = base
		s.Type = objtype.ScriptVarType(v.Type)
		c.varss[v.ID] = s
	default:
		return fmt.Errorf("config kind %q is listed but not built", kind)
	}
	return nil
}

func vecDbValues(raw []any) (ints []int32, strs []string) {
	ints = make([]int32, len(raw))
	strs = make([]string, len(raw))
	for i, x := range raw {
		switch v := x.(type) {
		case float64:
			ints[i] = int32(v)
		case string:
			strs[i] = v
		}
	}
	return ints, strs
}

// ---------------------------------------------------------------------------
// strings
//
// A TS script string holds one char per byte of the pack or the wire
// (Packet.gjstr builds it with String.fromCharCode per byte, Packet.ts:267-276),
// so it is Latin-1; goscape holds the same string as those raw bytes. The
// vector files are UTF-8, so a string goes through vecToLatin1 on its way
// into a handler and vecFromLatin1 on its way out.

func vecToLatin1(t *testing.T, s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			t.Fatalf("input string %q is not Latin-1", s)
		}
		b = append(b, byte(r))
	}
	return string(b)
}

func vecFromLatin1(s string) string {
	r := make([]rune, len(s))
	for i := range len(s) {
		r[i] = rune(s[i])
	}
	return string(r)
}

func vecFromLatin1All(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = vecFromLatin1(s)
	}
	return out
}

// vecLogHandler turns what a handler logs at Info level under the message
// "console" (the CONSOLE command) into an effect.
type vecLogHandler struct{ rec *vecRecorder }

func (h vecLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h vecLogHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h vecLogHandler) WithGroup(string) slog.Handler            { return h }
func (h vecLogHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "console" || h.rec.off {
		return nil
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "msg" {
			h.rec.calls = append(h.rec.calls, vecCall{recv: "console", method: "log", args: []any{a.Value.String()}})
		}
		return true
	})
	return nil
}

// ---------------------------------------------------------------------------
// recording

type vecCall struct {
	recv      string
	method    string
	hasResult bool
	args      []any
}

type vecRecorder struct {
	calls  []vecCall
	labels map[any]string
	off    bool
}

func (r *vecRecorder) call(recv, method string, hasResult bool, args ...any) {
	if r == nil || r.off {
		return
	}
	r.calls = append(r.calls, vecCall{recv, method, hasResult, args})
}

// render writes a value the way the generator writes it.
func (r *vecRecorder) render(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case int:
		return strconv.Itoa(x)
	case int32:
		return strconv.Itoa(int(x))
	case int64:
		return strconv.FormatInt(x, 10)
	case uint32:
		return strconv.FormatUint(uint64(x), 10)
	case uint8:
		return strconv.Itoa(int(x))
	case bool:
		return strconv.FormatBool(x)
	case string:
		return vecJSON(vecFromLatin1(x))
	case []int:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = strconv.Itoa(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []string:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = r.render(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case []byte:
		return r.render(string(x))
	case PlayerQueueType:
		return strconv.Itoa(int(x))
	case PlayerTimerType:
		return strconv.Itoa(int(x))
	case ServerTriggerType:
		return strconv.Itoa(int(x))
	}
	if reflect.TypeOf(v).Comparable() {
		if l, ok := r.labels[v]; ok {
			return l
		}
	}
	if isNilValue(v) {
		return "null"
	}
	// an entity the handler was handed back by the world, as the generator
	// renders one that is not part of the fixture
	switch x := v.(type) {
	case *mockNpc:
		return fmt.Sprintf("Npc(%d,%d,%d,%d)", x.typeID, x.x, x.z, x.level)
	case *mockActiveLoc:
		return fmt.Sprintf("Loc(%d,%d,%d,%d,%d,%d)", x.locType, x.x, x.z, x.level, x.shape, x.angle)
	}
	return fmt.Sprintf("%v", v)
}

func isNilValue(v any) bool {
	switch x := v.(type) {
	case ActivePlayer:
		return x == nil
	case ActiveNpc:
		return x == nil
	case ActiveLoc:
		return x == nil
	case ActiveObj:
		return x == nil
	}
	return false
}

var (
	vecTokenRE = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|-?\d+(?:\.\d+)?(?:e[+-]?\d+)?|[A-Za-z_$][A-Za-z_0-9$.]*`)
	vecLabelRE = regexp.MustCompile(`^(?:[PNLO][12]|S\d+|W|true|false|null|console)$`)
)

// vecCanon reduces one effect to its receiver and the values involved,
// dropping method, field and class names, so that
// "P1 playAnimation(5,0)" and "P1 PlayAnim(5,0)" compare equal, and
// "P1 apRange=7" equals "P1 SetApRange(7)". State changes ("exec=...",
// "ptr+...", "ap=...") have no receiver and are kept whole.
func vecCanon(effect string) string {
	recv, rest, ok := strings.Cut(effect, " ")
	if !ok || !vecLabelRE.MatchString(recv) {
		return effect
	}
	out := []string{recv}
	for _, tok := range vecTokenRE.FindAllString(rest, -1) {
		c := tok[0]
		if c == '"' || c == '-' || (c >= '0' && c <= '9') || vecLabelRE.MatchString(tok) {
			out = append(out, tok)
		}
	}
	return strings.Join(out, " ")
}

func vecCanonAll(effects []string) string {
	out := make([]string, len(effects))
	for i, e := range effects {
		out[i] = vecCanon(e)
	}
	return strings.Join(out, "; ")
}

// ---------------------------------------------------------------------------
// fixture

// vecFix are the coordinates and types of the bound entities; the generator
// builds the same (harness.mts FIX, mkFixture).
const (
	vecX, vecZ, vecLevel = 3200, 3200, 0
)

type vecFixture struct {
	t    *testing.T
	file *vecFile
	row  *vecRow
	opts *vecOptions
	s    *ScriptState
	rec  *vecRecorder

	p1, p2 *recPlayer
	n1, n2 *recNpc
	l1, l2 *recLoc
	o1, o2 *recObj
	world  *recWorld
	npcs   *recNpcLookup
	plrs   *recPlayerLookup
	locops *recLocOps

	// scriptIDs names the scripts the fixture knows, as the provider does.
	scriptIDs map[*ScriptFile]int
}

// vecOptions is what one handler file's test adds to the common replay.
type vecOptions struct {
	// preps are the named fixture preparations of the file's prep column.
	preps map[string]func(fx *vecFixture, arg string)
	// setup runs after the entities are bound and before the preps.
	setup func(fx *vecFixture)
	// getters lists "X.Method" (X = P, N, L, O, W, ...) calls that return a
	// value and are nevertheless effects. Calls that return nothing are
	// always effects.
	getters map[string]bool
	// translate rewrites a recorded call into the effects it stands for,
	// in the generator's wording, where one interface call covers several
	// things the TS handler does itself. A nil result drops the call.
	translate map[string]func(fx *vecFixture, c vecCall) []string
	// deviation names the deliberate difference that explains a mismatch,
	// or "" if there is none. Every use is counted and pinned by want.
	deviation func(fx *vecFixture, got, want string) string
	// want is the number of rows each deliberate difference accounts for.
	want map[string]int
	// rows is the number of calls the file must contain.
	rows int
}

func (fx *vecFixture) label(v any, name string) { fx.rec.labels[v] = name }

func (fx *vecFixture) newPlayer(n int) *recPlayer {
	mp := &mockPlayer{
		username: "p" + strconv.Itoa(n), displayName: "P" + strconv.Itoa(n),
		x: vecX + n - 1, z: vecZ, slot: n, uidValue: vecUID(n), hash64Value: n,
		coordPacked: coordgrid.PackCoord(vecLevel, vecX+n-1, vecZ),
		varps:       map[int]int32{}, varpsString: map[int]string{}, varbits: map[int]int32{},
		lastSetRun: -1,
	}
	p := &recPlayer{mockPlayer: mp, rec: fx.rec, label: "P" + strconv.Itoa(n)}
	fx.label(ActivePlayer(p), p.label)
	return p
}

// vecUID is the uid of fixture player n: its slot under the low 21 bits of
// its name hash, which is n too (harness.mts uidOf).
func vecUID(n int) int { return n<<11 | n }

func (fx *vecFixture) bind() {
	s := fx.s
	s.Pointers = 0
	setup := fx.row.setup
	has := func(c string) bool { return strings.Contains(setup, c) }
	if has("p") {
		fx.p1 = fx.newPlayer(1)
		s.Self = fx.p1
		s.Pointers |= PtrActivePlayer
	}
	if has("P") {
		s.Pointers |= PtrProtectedActivePlayer
	}
	if has("q") {
		fx.p2 = fx.newPlayer(2)
		s.Self2 = fx.p2
		s.Pointers |= PtrActivePlayer2
	}
	// a bound player holds its slot in the world, as in the generator
	fx.world.playersByUID = map[int]ActivePlayer{}
	for _, p := range []*recPlayer{fx.p1, fx.p2} {
		if p != nil {
			fx.world.playersByUID[p.uidValue] = p
			fx.plrs.byUID[p.uidValue] = p
			fx.world.players++
		}
	}
	if has("Q") {
		s.Pointers |= PtrProtectedActivePlayer2
	}
	if has("n") {
		fx.n1 = fx.newNpc(1)
		s.ActiveNpc = fx.n1
		s.Pointers |= PtrActiveNpc
	}
	if has("m") {
		fx.n2 = fx.newNpc(2)
		s.OtherActiveNpc = fx.n2
		s.Pointers |= PtrActiveNpc2
	}
	if has("l") {
		fx.l1 = fx.newLoc(1)
		s.ActiveLoc = fx.l1
		s.Pointers |= PtrActiveLoc
	}
	if has("k") {
		fx.l2 = fx.newLoc(2)
		s.OtherActiveLoc = fx.l2
		s.Pointers |= PtrActiveLoc2
	}
	if has("o") {
		fx.o1 = fx.newObj(1)
		s.ActiveObj = fx.o1
		s.Pointers |= PtrActiveObj
	}
	if has("j") {
		fx.o2 = fx.newObj(2)
		s.OtherActiveObj = fx.o2
		s.Pointers |= PtrActiveObj2
	}
}

// The npcs, locs and objs stand one, two and three tiles north of the first
// player, the second of each one tile further east; their types are the
// file's FIXNPC / FIXLOC / FIXOBJ tokens.
func (fx *vecFixture) newNpc(i int) *recNpc {
	typ := fx.file.toks["FIXNPC"]
	mn := &mockNpc{
		typeID: typ, x: vecX + i, z: vecZ + 1, level: vecLevel, nid: i, uid: typ<<16 | i, width: 1, length: 1,
		levels: map[int]int{}, baseLevels: map[int]int{}, varns: map[int]int32{}, varnsString: map[int]string{},
	}
	n := &recNpc{mockNpc: mn, rec: fx.rec, label: "N" + strconv.Itoa(i)}
	fx.label(ActiveNpc(n), n.label)
	return n
}

func (fx *vecFixture) newLoc(i int) *recLoc {
	ml := &mockActiveLoc{locType: fx.file.toks["FIXLOC"], x: vecX + i, z: vecZ + 2, level: vecLevel, shape: 10, angle: 0, layer: 2, active: true}
	l := &recLoc{mockActiveLoc: ml, rec: fx.rec, label: "L" + strconv.Itoa(i)}
	fx.label(ActiveLoc(l), l.label)
	return l
}

func (fx *vecFixture) newObj(i int) *recObj {
	mo := &mockActiveObj{objType: fx.file.toks["FIXOBJ"], x: vecX + i, z: vecZ + 3, level: vecLevel, count: 3, reveal: -1}
	o := &recObj{mockActiveObj: mo, rec: fx.rec, label: "O" + strconv.Itoa(i)}
	fx.label(ActiveObj(o), o.label)
	return o
}

var vecExecNames = map[Execution]string{
	Running: "RUNNING", Finished: "FINISHED", Aborted: "ABORTED", Suspended: "SUSPENDED",
	CountDialog: "COUNTDIALOG", PauseButton: "PAUSEBUTTON", NpcSuspended: "NPC_SUSPENDED", WorldSuspended: "WORLD_SUSPENDED",
}

var vecPtrNames = []string{"ActivePlayer", "ActivePlayer2", "ProtectedActivePlayer", "ProtectedActivePlayer2", "ActiveNpc", "ActiveNpc2", "ActiveLoc", "ActiveLoc2", "ActiveObj", "ActiveObj2"}

type vecSnapshot struct {
	exec     Execution
	pc, fp   int
	ptr      Pointer
	act      [8]any
	il, sl   string
	script   *ScriptFile
	split    string
	splitAni int32
	db       string
	lastInt  int
	iters    [4]bool
	vars     map[int]int32
	varsStr  map[int]string
}

func vecJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func (fx *vecFixture) snapshot() vecSnapshot {
	s := fx.s
	table := -1
	if s.DbTable != nil {
		table = s.DbTable.ID
	}
	query := s.DbRowQuery
	if query == nil {
		query = []int{}
	}
	pages := [][]string{}
	for _, pg := range s.SplitPages {
		pages = append(pages, vecFromLatin1All(pg))
	}
	snap := vecSnapshot{
		exec: s.Execution, pc: s.PC, fp: s.FrameSP, ptr: s.Pointers,
		act:    [8]any{s.Self, s.Self2, s.ActiveNpc, s.OtherActiveNpc, s.ActiveLoc, s.OtherActiveLoc, s.ActiveObj, s.OtherActiveObj},
		il:     vecJSON(s.IntLocals),
		sl:     vecJSON(vecFromLatin1All(s.StringLocals)),
		script: s.Script, split: vecJSON(pages), splitAni: s.SplitMesanim,
		db:      fmt.Sprintf("%d/%d/%s", table, s.DbRow, vecJSON(query)),
		lastInt: s.LastInt,
		iters:   [4]bool{s.playerIterator != nil, s.npcIterator != nil, s.locIterator != nil, s.objIterator != nil},
	}
	if fx.world != nil {
		snap.vars = maps.Clone(fx.world.ints)
		snap.varsStr = maps.Clone(fx.world.strings)
	}
	return snap
}

func (fx *vecFixture) stateDiff(a, b vecSnapshot) []string {
	var out []string
	if a.exec != b.exec {
		out = append(out, "exec="+vecExecNames[b.exec])
	}
	if a.script != b.script {
		out = append(out, "script=S"+strconv.Itoa(fx.scriptIDs[b.script]))
	}
	if a.pc != b.pc {
		out = append(out, "pc="+strconv.Itoa(b.pc))
	}
	if a.fp != b.fp {
		out = append(out, "fp="+strconv.Itoa(b.fp))
	}
	for i, name := range vecPtrNames {
		bit := Pointer(1) << i
		if a.ptr&bit != b.ptr&bit {
			sign := "-"
			if b.ptr&bit != 0 {
				sign = "+"
			}
			out = append(out, "ptr"+sign+name)
		}
	}
	for i, key := range []string{"ap", "ap2", "an", "an2", "al", "al2", "ao", "ao2"} {
		if a.act[i] != b.act[i] {
			out = append(out, key+"="+fx.rec.render(b.act[i]))
		}
	}
	if a.il != b.il {
		out = append(out, "il="+b.il)
	}
	if a.sl != b.sl {
		out = append(out, "sl="+b.sl)
	}
	if a.split != b.split {
		out = append(out, "split="+b.split)
	}
	if a.splitAni != b.splitAni {
		out = append(out, "splitanim="+strconv.Itoa(int(b.splitAni)))
	}
	if a.db != b.db {
		out = append(out, "db="+b.db)
	}
	if a.lastInt != b.lastInt {
		out = append(out, "lastint="+strconv.Itoa(b.lastInt))
	}
	for i, key := range []string{"player", "npc", "loc", "obj"} {
		if b.iters[i] && !a.iters[i] {
			out = append(out, "iter="+key)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(b.vars)) {
		if a.vars[id] != b.vars[id] {
			out = append(out, fmt.Sprintf("W vars[%d]=%d", id, b.vars[id]))
		}
	}
	for _, id := range slices.Sorted(maps.Keys(b.varsStr)) {
		if a.varsStr[id] != b.varsStr[id] {
			out = append(out, fmt.Sprintf("W varsString[%d]=%s", id, fx.rec.render(b.varsStr[id])))
		}
	}
	return out
}

// vecClassify names the class of a handler error the way the generator names
// the class of a TS throw (harness.mts kind()). The wording of goscape's
// errors is its own; only the class is compared.
func vecClassify(err error) string {
	msg := err.Error()
	has := func(sub string) bool { return strings.Contains(msg, sub) }
	switch {
	case errors.Is(err, ErrReferenceTypeError):
		return "typeerror"
	case errors.Is(err, ErrNoActivePlayer), errors.Is(err, ErrNoActivePlayer2), has("no active player"), has("player is null"):
		return "player"
	case errors.Is(err, ErrNoActiveNpc), has("no active npc"):
		return "npc"
	case has("no active loc"):
		return "loc"
	case has("no active obj"):
		return "obj"
	case errors.Is(err, ErrScriptNotProtected), has("requires protected access"):
		return "protect"
	case errors.Is(err, ErrTriggerUnsafe):
		return "trigger"
	}
	for _, m := range [][2]string{
		{"no ObjType", "bad:obj"}, {"no NpcType", "bad:npc"}, {"no LocType", "bad:loc"}, {"no InvType", "bad:inv"},
		{"no ParamType", "bad:param"}, {"no EnumType", "bad:enum"}, {"no StructType", "bad:struct"}, {"no SeqType", "bad:seq"}, {"unknown seq id", "bad:seq"},
		{"no IdkType", "bad:idk"}, {"no HuntType", "bad:hunt"}, {"no FontType", "bad:font"}, {"no MesanimType", "bad:mesanim"},
		{"no DbTableType", "bad:dbtable"}, {"no DbRowType", "bad:dbrow"}, {"no CategoryType", "bad:cat"}, {"no VarBit", "bad:varbit"},
		{"no VarPlayerType", "bad:varp"}, {"no VarNpcType", "bad:varn"}, {"no VarSharedType", "bad:vars"},
		{"no SpotanimType", "bad:spotanim"}, {"invalid spotanim id", "bad:spotanim"},
		{"coord out of range", "bad:coord"}, {"duration out of range", "bad:duration"}, {"LocShape out of range", "bad:locshape"},
		{"LocAngle out of range", "bad:locangle"}, {"invalid count", "bad:objstack"}, {"queue id out of range", "bad:aiqueue"},
		{"npc stat id out of range", "bad:npcstat"}, {"stat id out of range", "bad:playerstat"}, {"invalid npc mode", "bad:npcmode"},
		{"huntvis out of range", "bad:huntvis"}, {"hit type out of range", "bad:hit"}, {"gender out of range", "bad:gender"},
		{"PlayerOpIndex out of range", "bad:playeropindex"}, {"PlayerOpState out of range", "bad:playeropstate"},
		{"invalid find-square type", "bad:findsquare"},
		{"input number was null", "null"}, {"input number was negative", "negative"}, {"input string was null", "strnull"},
		{"unimplemented", "unimplemented"}, {"unable to find queue script", "noscript"}, {"unable to find timer script", "noscript"},
		{"unable to find proc", "noscript"}, {"no script with id", "noscript"}, {"stack overflow", "overflow"}, {"no table selected", "notable"},
		{"Tuple index out-of-bounds", "tuple"}, {"type validation error", "enumtype"}, {"invalid player uid", "baduid"},
		{"invalid npc uid", "baduid"}, {"old iterator", "olditer"}, {"invalid op", "badop"}, {"Invalid npc.", "badnpc"}, {"invalid idk slot", "badslot"},
	} {
		if has(m[0]) {
			return m[1]
		}
	}
	return "other"
}

// vecEffectsWithResult are the interface calls that return something and
// are requests all the same.
var vecEffectsWithResult = map[string]bool{
	"P.EnqueueScriptArgs": true, "P.SetTimer": true, "W.AddNpcAt": true, "W.AddObj": true,
	"W.ChangeLoc": true, "W.AddLoc": true, "W.RemoveLoc": true, "W.AnimLoc": true,
}

func (fx *vecFixture) effects(before, after vecSnapshot) []string {
	var out []string
	for _, c := range fx.rec.calls {
		kind := c.recv[:1]
		if c.recv == "console" {
			kind = "console"
		}
		key := kind + "." + c.method
		if tr, ok := fx.opts.translate[key]; ok {
			out = append(out, tr(fx, c)...)
			continue
		}
		if c.hasResult && !vecEffectsWithResult[key] && !fx.opts.getters[key] {
			continue
		}
		args := make([]string, len(c.args))
		for i, a := range c.args {
			args[i] = fx.rec.render(a)
		}
		out = append(out, c.recv+" "+c.method+"("+strings.Join(args, ",")+")")
	}
	return append(out, fx.stateDiff(before, after)...)
}

// replayVectors runs every row of data against the Go handlers.
func replayVectors(t *testing.T, data string, opts *vecOptions) {
	t.Helper()
	file := parseVectors(t, data)
	// The generator fixes JavaRandom.nextDouble() and Math.random() at 0.5;
	// the handlers draw through pkg/util/random, so the same source goes in.
	random.SetSource(func() float64 { return 0.5 })
	defer random.SetSource(nil)

	used := map[string]int{}
	fails := 0
	var ptrChecks vecPtrChecks
	defer func() {
		t.Logf("compiler pointer table: %d refusals by the run-time guard alone, each with less bound than the compiler requires; %d successful calls of a pointer-setting command",
			ptrChecks.refusals, ptrChecks.sets)
	}()
	for i := range file.rows {
		row := &file.rows[i]
		op, ok := ScriptOpcodeMap[row.op]
		if !ok { // the map spells the four vararg queues as the compiler does: "QUEUE*"
			op, ok = ScriptOpcodeMap[strings.TrimSuffix(row.op, "VARARG")+"*"]
		}
		if !ok {
			t.Fatalf("%s: no such opcode", row.op)
		}
		handler := handlers[op]
		if handler == nil {
			t.Fatalf("%s: no handler", row.op)
		}
		sf := minimalScript(op)
		sf.Name = "[proc,vector]"
		sf.IntOperands[0] = int32(row.operand)
		sf.IntLocalCount, sf.StringLocalCount = 0, 0
		fx := &vecFixture{t: t, file: file, row: row, opts: opts, rec: &vecRecorder{labels: map[any]string{}}, scriptIDs: map[*ScriptFile]int{sf: 900000}}
		fx.s = newTestState(sf)
		fx.s.Configs = file.cfg
		fx.s.Log = slog.New(vecLogHandler{fx.rec})
		fx.world = &recWorld{mockWorld: newMockWorld(), rec: fx.rec, label: "W"}
		fx.world.mapMembers = 1
		fx.world.tick = 100
		fx.world.npcsBySlot = map[int]ActiveNpc{}
		fx.s.World = fx.world
		fx.plrs = &recPlayerLookup{mockPlayerLookup: &mockPlayerLookup{byUID: map[int]ActivePlayer{}, byZone: map[zoneKey][]ActivePlayer{}}, rec: fx.rec, label: "W"}
		fx.s.PlayerLookup = fx.plrs
		fx.locops = &recLocOps{fakeLocOps: &fakeLocOps{}, rec: fx.rec, label: "W"}
		fx.s.LocOps = fx.locops
		fx.npcs = &recNpcLookup{mockNpcLookup: &mockNpcLookup{}, rec: fx.rec, label: "W"}
		fx.s.Npcs = fx.npcs
		fx.bind()
		if opts.setup != nil {
			opts.setup(fx)
		}
		for _, p := range row.prep {
			name, arg, _ := strings.Cut(p, "=")
			if name == "sop" { // the instruction's string operand
				text, err := url.PathUnescape(arg)
				if err != nil {
					t.Fatalf("%s: %v", row, err)
				}
				sf.StringOperands[0] = vecToLatin1(t, text)
				continue
			}
			fn := opts.preps[name]
			if fn == nil {
				t.Fatalf("%s: no prep %q", row, name)
			}
			fn(fx, arg)
		}
		for _, v := range row.ints {
			fx.s.PushInt(v)
		}
		for _, v := range row.strs {
			fx.s.PushString(vecToLatin1(t, v))
		}
		before := fx.snapshot()
		fx.rec.calls = nil

		var outcome string
		func() {
			defer func() {
				if r := recover(); r != nil {
					outcome = fmt.Sprintf("PANIC %v", r)
				}
			}()
			if err := handler(fx.s); err != nil {
				outcome = "throw:" + vecClassify(err)
				if outcome == "throw:other" && row.outcome != "throw:other" {
					outcome += " (" + err.Error() + ")"
				}
			} else {
				outcome = "ok"
			}
		}()
		fx.rec.off = true
		after := fx.snapshot()
		vecCheckCompilerPointers(fx, op, outcome, fx.s.Pointers, &ptrChecks)

		ints := make([]string, 0, fx.s.ISP)
		for _, v := range fx.s.IntStack[:fx.s.ISP] {
			ints = append(ints, strconv.Itoa(v))
		}
		wantInts := row.wantInts
		if strings.HasPrefix(wantInts, "*") { // clock-dependent: only the count is comparable
			for i := range ints {
				ints[i] = "*"
			}
		}
		strs := vecFromLatin1All(fx.s.StringStack[:fx.s.SSP])
		got := fmt.Sprintf("%s | ints [%s] | strs %q | %s", outcome, strings.Join(ints, " "), strs, vecCanonAll(fx.effects(before, after)))
		var wantEffects []string
		if row.wantEffects != "" {
			wantEffects = strings.Split(row.wantEffects, "; ")
		}
		wantStrs := row.wantStrs
		if wantStrs == nil {
			wantStrs = []string{}
		}
		want := fmt.Sprintf("%s | ints [%s] | strs %q | %s", row.outcome, wantInts, wantStrs, vecCanonAll(wantEffects))
		if got == want {
			continue
		}
		if opts.deviation != nil {
			if tag := opts.deviation(fx, got, want); tag != "" {
				used[tag]++
				continue
			}
		}
		fails++
		if fails <= 40 {
			t.Errorf("%s\n   got  %s\n   want %s   (TS: %s)", row, got, want, row.raw)
		}
	}
	if fails > 40 {
		t.Errorf("... and %d more", fails-40)
	}
	t.Logf("%d calls replayed, %d differ", len(file.rows), fails)
	if len(file.rows) != opts.rows {
		t.Errorf("replayed %d calls, want %d", len(file.rows), opts.rows)
	}
	if !maps.Equal(used, opts.want) && fails == 0 {
		t.Errorf("deliberate differences used: %v, want %v", used, opts.want)
	}
}

// vecPtrChecks counts what vecCheckCompilerPointers looked at.
type vecPtrChecks struct{ refusals, sets int }

// vecSetupFacts are the compiler's pointers a row's set-up letters stand for.
var vecSetupFacts = map[rune]string{
	'p': "active_player", 'P': "p_active_player", 'q': "active_player2", 'Q': "p_active_player2",
	'n': "active_npc", 'm': "active_npc2", 'l': "active_loc", 'k': "active_loc2", 'o': "active_obj", 'j': "active_obj2",
}

var vecPtrTables *ptrTables

// vecCheckCompilerPointers holds every replayed call against the compiler's
// table (ScriptOpcodePointers.ts, testdata/ts274_command_pointers.json), to
// settle whether the run-time guard of DEVIATION SYNC289-D5 can refuse a
// compiled script. The guard is three tests Engine-TS does not make:
//
//  1. requireActivePlayer / requireActivePlayer2 want the pointer BIT as well
//     as the bound player. TS's getter throws on a null player and knows no
//     bit, so the test is the reference's as long as a bound player always
//     has its bit: checked here after every call. (The npc, loc and obj
//     commands test the bound entity only, as the reference's getters do.)
//  2. requireProtectedActivePlayer wants protected access. A call that only
//     goscape refuses for it — the reference handler, RUN, did something
//     else — must have LESS bound than the compiler requires of the command,
//     so that no compiled script makes it; and a command the table says
//     grants protected access must, when it answers true, leave it granted.
//  3. DB_FINDNEXT / DB_FIND_REFINE want find_db: the same two checks.
//
// A dot command the table has no *2 entry for is no command to the compiler
// (LoadSpecialSymbols registers ".name" only then): no compiled script
// contains it, and its rows are skipped.
func vecCheckCompilerPointers(fx *vecFixture, op Opcode, outcome string, after Pointer, n *vecPtrChecks) {
	t, row, s := fx.t, fx.row, fx.s
	if s.Self != nil && after&PtrActivePlayer == 0 {
		t.Errorf("%s: active_player is bound and its pointer is not set", row)
	}
	if s.Self2 != nil && after&PtrActivePlayer2 == 0 {
		t.Errorf("%s: active_player2 is bound and its pointer is not set", row)
	}
	if vecPtrTables == nil {
		vecPtrTables = loadPtrTables(t)
	}
	onlyGoscape := func(class string) bool {
		return strings.HasPrefix(outcome, class) && !strings.HasPrefix(row.outcome, class)
	}
	cmd, ok := vecPtrTables.commands[op]
	if !ok {
		if onlyGoscape("throw:protect") && op >= 100 {
			t.Errorf("%s: only goscape refuses it for protected access, and the compiler requires no pointer of it", row)
		}
		return
	}
	c := cmd[0]
	if row.operand == 1 {
		if c = cmd[1]; c == nil {
			return
		}
	}
	var bound ptrFacts
	for _, letter := range row.setup {
		bound |= ptrFact(vecSetupFacts[letter])
	}
	if onlyGoscape("throw:protect") || onlyGoscape("throw:player") {
		n.refusals++
		if need := c.require & (1<<10 - 1); bound&need == need {
			t.Errorf("%s: only goscape refuses it (%s; TS: %s) although everything the compiler requires (%s) is bound", row, outcome, row.outcome, c.require)
		}
	}
	if strings.Contains(outcome, "find_db") && !strings.Contains(row.raw, "find_db") {
		n.refusals++
		if c.require&ptrFact("find_db") == 0 {
			t.Errorf("%s: only goscape refuses it for find_db, which the compiler does not require of it", row)
		}
	}
	if outcome != "ok" || c.set == 0 {
		return
	}
	if c.conditional && (s.ISP == 0 || s.IntStack[s.ISP-1] != 1) {
		return
	}
	n.sets++
	for name, bits := range map[string]Pointer{
		"p_active_player":  PtrProtectedActivePlayer | PtrGuardProtected,
		"p_active_player2": PtrProtectedActivePlayer2 | PtrGuardProtected2,
		"find_db":          PtrFindDb,
	} {
		if c.set&ptrFact(name) != 0 && after&bits == 0 {
			t.Errorf("%s: succeeded and left %s unset, which the compiler takes to be set after it", row, name)
		}
	}
}
