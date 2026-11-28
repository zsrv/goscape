package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// world is what the pin gives a source to name: the commands of the
// reference content's engine.rs2 with their signatures and pointers, every
// type name the compiler registers, every trigger, and the symbols of the
// reference tree by the type they have.
type world struct {
	commands []*command
	byReturn map[string][]*command // commands returning exactly that one type
	tuples   []*command            // commands returning two values or more
	dynamic  map[string]bool       // commands a dynamic handler types (queue, enum, *_param, db_*, ...)

	typeNames  []string            // every type name
	valueTypes []string            // the types a local can be declared with and something produces
	symbols    map[string][]string // type name -> the names that have it
	categories []string

	vars      []gameVar
	params    []typedName // param symbols and their type
	columns   []column
	constants []typedName // constant name and the type its value reads as ("" unknown)

	triggers []*trigger.TriggerType

	scripts []contentScript           // the reference content, script by script
	byName  map[string]*contentScript // `[trigger,name]` -> script
}

type command struct {
	name            string
	params, returns []string
	require         []string // pointers
}

type gameVar struct {
	name, typ string
	kind      string // varp, varn, vars
}

type typedName struct{ name, typ string }

type column struct {
	name  string // table:column
	types []string
}

type contentScript struct {
	head string // `[trigger,name]`
	text string // the script, header line included
	file int    // which file, for picking neighbours
}

// symbolTypes maps a symbol table of the compiler's to the type its names
// have (ServerScriptCompiler.ts:86-176 at runescript 0.9.4).
var symbolTypes = map[string]string{
	"loc": "loc", "npc": "npc", "obj": "namedobj", "component": "component", "interface": "interface",
	"overlayinterface": "overlayinterface", "fontmetrics": "fontmetrics", "category": "category", "hunt": "hunt",
	"inv": "inv", "idk": "idkit", "mesanim": "mesanim", "seq": "seq", "spotanim": "spotanim", "stat": "stat",
	"locshape": "locshape", "npc_mode": "npc_mode", "npc_stat": "npc_stat", "synth": "synth", "enum": "enum",
	"struct": "struct", "dbrow": "dbrow", "dbtable": "dbtable",
}

var (
	commandHeader = regexp.MustCompile(`^\[command,([^\]]+)\](?:\(([^)]*)\))?(?:\(([^)]*)\))?`)
	scriptHeader  = regexp.MustCompile(`^\[[^\]\n]*\]`)
)

// loadWorld reads the reference tree.
func (e *env) loadWorld() (*world, error) {
	tree := filepath.Join(e.work, "gen")
	if err := os.RemoveAll(tree); err != nil {
		return nil, err
	}
	if err := e.contentTree(tree, flavourContent); err != nil {
		return nil, err
	}
	symbols, err := compiler.LoadCompilerSymbols(tree, filepath.Join(e.ref, "data", "pack"))
	if err != nil {
		return nil, err
	}
	w := &world{byReturn: map[string][]*command{}, dynamic: map[string]bool{}, symbols: map[string][]string{}, byName: map[string]*contentScript{}}

	// commands
	engine, err := os.ReadFile(filepath.Join(e.content, "scripts", "engine.rs2"))
	if err != nil {
		return nil, err
	}
	// what a command requires; its dot form (`.name`, the secondary
	// pointers) requires the second list
	requires := map[string][]string{}
	if info := symbols["command"]; info != nil {
		for id, name := range info.Map {
			if req := info.Require[id]; req != "" {
				requires[name] = strings.Split(req, ",")
			}
			if req := info.Require2[id]; req != "" {
				requires["."+name] = strings.Split(req, ",")
			} else if req := info.Require[id]; req != "" {
				requires["."+name] = []string{"?"}
			}
		}
	}
	types := func(list string, param bool) []string {
		var out []string
		for part := range strings.SplitSeq(list, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if param {
				part, _, _ = strings.Cut(part, " ")
			}
			out = append(out, part)
		}
		return out
	}
	for line := range strings.Lines(string(engine)) {
		m := commandHeader.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		rest := line[len(m[0]):]
		base := strings.TrimSuffix(strings.TrimPrefix(name, "."), "*")
		switch {
		case strings.HasPrefix(strings.TrimSpace(rest), "/*"), strings.HasPrefix(strings.TrimSpace(rest), "// ("),
			strings.HasSuffix(base, "queue"), strings.HasSuffix(base, "timer") && base != "npc_settimer",
			strings.HasPrefix(base, "db_find") && !strings.Contains(base, "next") && base != "db_findbyindex", base == "db_getfield",
			base == "dump", base == "script", base == "gosub", base == "jump", strings.HasSuffix(name, "*"):
			w.dynamic[name] = true
			continue
		}
		c := &command{name: name, params: types(m[2], true), returns: types(m[3], false), require: requires[name]}
		w.commands = append(w.commands, c)
		switch len(c.returns) {
		case 0:
		case 1:
			w.byReturn[c.returns[0]] = append(w.byReturn[c.returns[0]], c)
		default:
			w.tuples = append(w.tuples, c)
		}
	}

	// type names (ScriptCompiler.ts:102, ServerScriptCompiler.ts:49-151 at 0.9.4)
	for _, p := range typ.PrimitiveAll {
		w.typeNames = append(w.typeNames, p.Representation())
	}
	for _, t := range typ.ScriptVarTypeAll {
		w.typeNames = append(w.typeNames, t.Representation())
	}
	w.typeNames = append(w.typeNames, "proc", "label", "walktrigger", "ai_walktrigger", "queue", "timer", "softtimer", "varp", "varbit", "dbcolumn")

	// symbols
	sorted := func(info *runescript.CompilerTypeInfo) []string {
		keys := slices.Collect(maps.Keys(info.Map))
		slices.SortFunc(keys, func(a, b string) int {
			x, _ := strconv.Atoi(a)
			y, _ := strconv.Atoi(b)
			return x - y
		})
		return keys
	}
	for table, t := range symbolTypes {
		if info := symbols[table]; info != nil {
			for _, id := range sorted(info) {
				w.symbols[t] = append(w.symbols[t], info.Map[id])
			}
		}
	}
	w.categories = w.symbols["category"]
	for _, kind := range []string{"varp", "varn", "vars"} {
		if info := symbols[kind]; info != nil {
			for _, id := range sorted(info) {
				if t := info.Vartype[id]; t != "" {
					w.vars = append(w.vars, gameVar{name: info.Map[id], typ: t, kind: kind})
				}
			}
		}
	}
	if info := symbols["param"]; info != nil {
		for _, id := range sorted(info) {
			w.params = append(w.params, typedName{info.Map[id], info.Vartype[id]})
		}
	}
	if info := symbols["dbcolumn"]; info != nil {
		for _, id := range sorted(info) {
			w.columns = append(w.columns, column{name: info.Map[id], types: strings.Split(info.Vartype[id], ",")})
		}
	}
	if info := symbols["constant"]; info != nil {
		names := slices.Sorted(maps.Keys(info.Map))
		for _, name := range names {
			w.constants = append(w.constants, typedName{name, w.literalType(info.Map[name])})
		}
	}

	// the types a local is worth declaring with
	produced := map[string]bool{"int": true, "string": true, "boolean": true, "coord": true, "char": true}
	for t := range w.symbols {
		produced[t] = true
	}
	produced["obj"] = true
	for t := range w.byReturn {
		produced[t] = true
	}
	for _, c := range w.commands {
		for _, p := range c.params {
			if slices.Contains(w.typeNames, p) {
				produced[p] = true
			}
		}
	}
	for _, t := range []string{"long", "proc", "label", "queue", "timer", "softtimer", "walktrigger", "ai_walktrigger", "varp", "varbit", "dbcolumn", "category", "mapzone"} {
		delete(produced, t)
	}
	w.valueTypes = slices.Sorted(maps.Keys(produced))

	w.triggers = trigger.ServerTriggerTypeAll

	// the reference content, script by script
	var files []string
	err = filepath.WalkDir(filepath.Join(e.content, "scripts"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".rs2") && filepath.Base(p) != "engine.rs2" {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		text := strings.ReplaceAll(string(b), "\r", "")
		var cur *contentScript
		flush := func() {
			if cur != nil {
				w.scripts = append(w.scripts, *cur)
			}
		}
		for line := range strings.Lines(text) {
			if head := scriptHeader.FindString(line); head != "" {
				flush()
				cur = &contentScript{head: head, file: i}
			}
			if cur != nil {
				cur.text += line
			}
		}
		flush()
	}
	for i := range w.scripts {
		s := &w.scripts[i]
		if !strings.HasSuffix(s.text, "\n") {
			s.text += "\n"
		}
		if _, dup := w.byName[s.head]; !dup {
			w.byName[s.head] = s
		}
	}
	if len(w.commands) == 0 || len(w.scripts) == 0 {
		return nil, fmt.Errorf("the reference content at %s has no commands or no scripts", e.content)
	}
	return w, nil
}

var (
	intValue   = regexp.MustCompile(`^-?\d+$|^0[xX][0-9a-fA-F]+$`)
	coordValue = regexp.MustCompile(`^\d+_\d+_\d+_\d+_\d+$`)
)

// literalType is the type a constant's value reads as where the value alone
// tells: an integer, a boolean, a coord, the name of one symbol; "string"
// for anything else (a constant is parsed under the type wanted of it, and
// under a string hint its text is the string).
func (w *world) literalType(value string) string {
	switch {
	case intValue.MatchString(value):
		return "int"
	case value == "true" || value == "false":
		return "boolean"
	case coordValue.MatchString(value):
		return "coord"
	}
	for t, names := range w.symbols {
		if slices.Contains(names, value) {
			return t
		}
	}
	return "string"
}
