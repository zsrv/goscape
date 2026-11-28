package main

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/trigger"
	typ "github.com/zsrv/goscape/pkg/pack/compiler/type"
)

// The generator's picture of the pin: everything a source can name, taken
// from where the compiler takes it — the commands from the reference
// content's engine.rs2, the symbols from its name tables and packed configs
// (through goscape's loader), the type and trigger names from the compiler's
// own tables.

type command struct {
	name    string // with its leading `.` for the secondary form
	star    bool   // declared `name*`: called as name*(…)(…)
	params  []string
	returns []string
	require []string // the pointers it needs
}

type gameVar struct {
	sigil, name, typ string
	protect          bool
}

type triggerInfo struct {
	name                      string
	subject                   string // "none", "name", or a type name
	category, global          bool
	allowParams, allowReturns bool
	pointers                  map[string]bool
}

type contentScript struct {
	header string // `[trigger,name]`
	text   string // the script, header line to the line before the next header
	names  []string
}

type world struct {
	commands  []command
	byReturn  map[string][]int // type -> commands returning exactly it
	names     map[string][]string
	vars      map[string][]gameVar // type -> variables of it
	allVars   []gameVar
	params    map[string][]string // value type -> param names
	columns   map[string][]string // value type -> single-typed dbcolumn names
	constants map[string][]string // rough value kind -> constant names
	types     []string
	triggers  []triggerInfo
	content   []contentScript
	byHeader  map[string]int
	byName    map[string][]int // script name -> content scripts of a referable trigger
}

var commandDecl = regexp.MustCompile(`^\[command,(\.?[a-z0-9_]+)(\*?)\](?:\(([^)]*)\))?(?:\(([^)]*)\))?`)

// symbolKeys maps a type name to the symbol table its names come from.
var symbolKeys = map[string]string{
	"obj": "obj", "namedobj": "obj", "npc": "npc", "loc": "loc", "inv": "inv", "seq": "seq", "idkit": "idk",
	"spotanim": "spotanim", "component": "component", "interface": "interface", "overlayinterface": "overlayinterface",
	"struct": "struct", "enum": "enum", "hunt": "hunt", "mesanim": "mesanim", "synth": "synth", "category": "category",
	"dbtable": "dbtable", "dbrow": "dbrow", "midi": "midi", "stat": "stat", "npc_stat": "npc_stat", "npc_mode": "npc_mode",
	"fontmetrics": "fontmetrics", "locshape": "locshape",
}

var plainName = regexp.MustCompile(`^[a-z_][a-z0-9_]*(:[a-z0-9_]+)?$`)

func (e *env) loadWorld() (*world, error) {
	w := &world{byReturn: map[string][]int{}, names: map[string][]string{}, vars: map[string][]gameVar{},
		params: map[string][]string{}, columns: map[string][]string{}, constants: map[string][]string{}, byHeader: map[string]int{}, byName: map[string][]int{}}
	tree := filepath.Join(e.work, "gen-tree")
	if err := e.contentTree(tree); err != nil {
		return nil, err
	}
	symbols, err := e.symbolsFor(tree, false)
	if err != nil {
		return nil, err
	}

	// commands
	requires := map[string][]string{}
	if cmd := symbols["command"]; cmd != nil {
		for id, name := range cmd.Map {
			if r := cmd.Require[id]; r != "" && r != "none" {
				requires[name] = strings.Split(r, ",")
			}
			if r := cmd.Require2[id]; r != "" && r != "none" {
				requires["."+name] = strings.Split(r, ",")
			}
		}
	}
	engine, err := os.ReadFile(filepath.Join(tree, "scripts", "engine.rs2"))
	if err != nil {
		return nil, err
	}
	list := func(s string) []string {
		var out []string
		for part := range strings.SplitSeq(s, ",") {
			if f := strings.Fields(part); len(f) > 0 {
				out = append(out, f[0])
			}
		}
		return out
	}
	for line := range strings.Lines(string(engine)) {
		m := commandDecl.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		c := command{name: m[1], star: m[2] != "", params: list(m[3]), returns: list(m[4]), require: requires[m[1]]}
		if len(c.returns) == 1 {
			w.byReturn[c.returns[0]] = append(w.byReturn[c.returns[0]], len(w.commands))
		}
		w.commands = append(w.commands, c)
	}

	// names, in id order
	ordered := func(key string) (ids []string) {
		info := symbols[key]
		if info == nil {
			return nil
		}
		ids = slices.Collect(maps.Keys(info.Map))
		slices.SortFunc(ids, func(a, b string) int {
			x, _ := strconv.Atoi(a)
			y, _ := strconv.Atoi(b)
			return x - y
		})
		return ids
	}
	for _, key := range slices.Sorted(maps.Values(symbolKeys)) {
		if _, done := w.names[key]; done {
			continue
		}
		for _, id := range ordered(key) {
			if name := symbols[key].Map[id]; plainName.MatchString(name) {
				w.names[key] = append(w.names[key], name)
			}
		}
	}
	for _, v := range []struct{ key, sigil string }{{"varp", "%"}, {"varbit", "%"}, {"varn", "%"}, {"vars", "%"}} {
		for _, id := range ordered(v.key) {
			info := symbols[v.key]
			name, t := info.Map[id], info.Vartype[id]
			if !plainName.MatchString(name) || t == "" {
				continue
			}
			gv := gameVar{v.sigil, name, t, info.Protect[id]}
			w.vars[t] = append(w.vars[t], gv)
			w.allVars = append(w.allVars, gv)
		}
	}
	for _, id := range ordered("param") {
		info := symbols["param"]
		if name := info.Map[id]; plainName.MatchString(name) {
			w.params[info.Vartype[id]] = append(w.params[info.Vartype[id]], name)
		}
	}
	for _, id := range ordered("dbcolumn") {
		info := symbols["dbcolumn"]
		if t := info.Vartype[id]; !strings.Contains(t, ",") && strings.Count(info.Map[id], ":") == 1 {
			w.columns[t] = append(w.columns[t], info.Map[id])
		}
		w.names["dbcolumn"] = append(w.names["dbcolumn"], info.Map[id])
	}
	if info := symbols["constant"]; info != nil {
		for _, name := range slices.Sorted(maps.Keys(info.Map)) {
			kind := "name"
			switch v := info.Map[name]; {
			case regexp.MustCompile(`^-?\d+$`).MatchString(v):
				kind = "int"
			case v == "true" || v == "false":
				kind = "boolean"
			case regexp.MustCompile(`^\d+_\d+_\d+_\d+_\d+$`).MatchString(v):
				kind = "coord"
			case !regexp.MustCompile(`^[a-z0-9_:]+$`).MatchString(v):
				kind = "string"
			}
			if regexp.MustCompile(`^[a-z0-9_]+$`).MatchString(name) {
				w.constants[kind] = append(w.constants[kind], name)
			}
		}
	}

	// type names: the compiler's own, and the names its setup registers
	for _, p := range typ.PrimitiveAll {
		w.types = append(w.types, p.Representation())
	}
	for _, s := range typ.ScriptVarTypeAll {
		w.types = append(w.types, s.Representation())
	}
	w.types = append(w.types, "any", "type", "proc", "label", "walktrigger", "queue", "timer", "softtimer", "param", "intparam",
		"varp", "varbit", "dbcolumn", "nothing", "unit", "error", "hook", "varn", "vars")

	for _, t := range trigger.ServerTriggerTypeAll {
		info := triggerInfo{name: t.Identifier, subject: "none", allowParams: t.AllowParameters, allowReturns: t.AllowReturns, pointers: map[string]bool{}}
		if trigger.IsNameMode(t.SubjectMode) {
			info.subject = "name"
		} else if tm, ok := trigger.IsTypeMode(t.SubjectMode); ok {
			info.subject, info.category, info.global = tm.Type.Representation(), tm.Category, tm.Global
		}
		if t.Pointers != nil {
			for _, p := range t.Pointers.All() {
				info.pointers[p.Representation] = true
			}
		}
		w.triggers = append(w.triggers, info)
	}

	// the reference content's scripts
	content := filepath.Join(e.ref, "..", "content", "scripts")
	var files []string
	_ = filepath.WalkDir(content, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".rs2") && filepath.Base(path) != "engine.rs2" {
			files = append(files, path)
		}
		return nil
	})
	slices.Sort(files)
	header := regexp.MustCompile(`^\[([a-z0-9_]+),([^\]]*)\]`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var cur *contentScript
		flush := func() {
			if cur != nil {
				cur.names = identifiers(cur.text)
				w.byHeader[cur.header] = len(w.content)
				w.content = append(w.content, *cur)
			}
		}
		for line := range strings.Lines(strings.ReplaceAll(string(b), "\r\n", "\n")) {
			if m := header.FindStringSubmatch(line); m != nil {
				flush()
				cur = &contentScript{header: m[0]}
			}
			if cur != nil {
				cur.text += line
			}
		}
		flush()
	}
	for i, s := range w.content {
		m := header.FindStringSubmatch(s.header)
		switch m[1] {
		case "proc", "label", "queue", "timer", "softtimer", "walktrigger":
			w.byName[m[2]] = append(w.byName[m[2]], i)
		}
	}
	return w, nil
}

var identifier = regexp.MustCompile(`[a-zA-Z0-9_+.:]+`)

// identifiers lists the distinct identifier-shaped words of text.
func identifiers(text string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range identifier.FindAllString(text, -1) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// closure returns the content script at index i together with every content
// script it can reach by name (procs, labels, queues, timers, walktriggers),
// in content order, or "" when that is more than maxLines lines.
func (w *world) closure(i, maxLines int) string {
	in := map[int]bool{i: true}
	todo := []int{i}
	lines := 0
	for len(todo) > 0 {
		s := w.content[todo[0]]
		todo = todo[1:]
		if lines += strings.Count(s.text, "\n"); lines > maxLines {
			return ""
		}
		for _, name := range s.names {
			for _, j := range w.byName[name] {
				if !in[j] {
					in[j] = true
					todo = append(todo, j)
				}
			}
		}
	}
	var b strings.Builder
	for _, j := range slices.Sorted(maps.Keys(in)) {
		b.WriteString(strings.TrimRight(w.content[j].text, "\n") + "\n\n")
	}
	return b.String()
}
