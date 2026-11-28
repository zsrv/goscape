package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// genType is a type name the jar's compiler knows after setup (jar/tables.txt).
type genType struct {
	name  string
	class string // PrimitiveType, ScriptVarType, Script, DbColumnType, VarPlayerType, VarBitType
	base  string // INTEGER, STRING, LONG or null
	array bool   // may be an array's element type
	decl  bool   // may be declared with def_<name>
	sw    bool   // may be switched over with switch_<name>
}

// genTrigger is a script kind (jar/tables.txt).
type genTrigger struct {
	name         string
	subject      string // None, Name or Type
	subjectType  string
	category     bool
	global       bool
	allowParams  bool
	params       string // the fixed parameter type, or "-"
	allowReturns bool
	returns      string
	pointers     []string
	hasPointers  bool
}

type genParam struct {
	typ, name string
}

// genCommand is a `[command,…]` declaration of the reference engine.rs2.
type genCommand struct {
	name     string
	declared bool // has a parameter list (the others are typed by a handler)
	params   []genParam
	returns  []string
	// from commands.sym: the pointers it requires, sets and corrupts
	required, sets, corrupts []string
	conditional              bool
}

// genVar is a game variable (varp.sym, varn.sym, vars.sym).
type genVar struct {
	name, typ string
	protected bool
}

// genScript is one script of the reference content.
type genScript struct {
	trigger, name string
	header        string // the header line's `[…](…)(…)` part
	params        []genParam
	returns       []string
	text          string // the whole script: header line and body
}

// genData is everything the generators draw on: the jar's tables, the
// reference tree's symbols and command declarations, and its content
// scripts.
type genData struct {
	types      map[string]*genType
	typeNames  []string
	triggers   []*genTrigger
	triggerBy  map[string]*genTrigger
	commands   []*genCommand
	commandBy  map[string]*genCommand
	names      map[string][]string // type name -> symbol names
	varps      []genVar
	varns      []genVar
	varss      []genVar
	params     []genParam          // param.sym: name and type
	columns    map[string][]string // dbcolumn.sym: table:column -> types
	columnList []string
	constants  [][2]string // name, value
	scripts    []*genScript
	scriptBy   map[string][]*genScript // by name
}

var (
	commandHeader = regexp.MustCompile(`^\[command,([^\]]+)\](?:\(([^)]*)\))?(?:\(([^)]*)\))?`)
	scriptHeader  = regexp.MustCompile(`^\[([a-z0-9_]+),([^\]]+)\](?:\(([^)]*)\))?(?:\(([^)]*)\))?`)
)

func parseParams(list string) []genParam {
	var out []genParam
	for p := range strings.SplitSeq(list, ",") {
		typ, name, ok := strings.Cut(strings.TrimSpace(p), " $")
		if ok {
			out = append(out, genParam{typ: strings.TrimSpace(typ), name: name})
		}
	}
	return out
}

func parseTypes(list string) []string {
	var out []string
	for t := range strings.SplitSeq(list, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func pointerList(s string) []string {
	if s == "" || s == "none" {
		return nil
	}
	return strings.Split(s, ",")
}

func readLines(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(strings.ReplaceAll(string(b), "\r", ""), "\n"), "\n"), nil
}

// loadGenData reads the tables and the reference tree.
func loadGenData(ref refTree, fixtureConstants string) (*genData, error) {
	d := &genData{
		types: map[string]*genType{}, triggerBy: map[string]*genTrigger{}, commandBy: map[string]*genCommand{},
		names: map[string][]string{}, columns: map[string][]string{}, scriptBy: map[string][]*genScript{},
	}
	tables, err := toolFiles.ReadFile("jar/tables.txt")
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(string(tables), "\n") {
		f := strings.Split(line, "\t")
		switch {
		case f[0] == "type" && len(f) >= 7:
			d.types[f[1]] = &genType{name: f[1], class: f[3], base: f[4],
				array: strings.Contains(f[6], "array=true"), decl: strings.Contains(f[6], "declaration=true"), sw: strings.Contains(f[6], "switch=true")}
			d.typeNames = append(d.typeNames, f[1])
		case f[0] == "trigger" && len(f) >= 9:
			t := &genTrigger{name: f[1], subject: f[3], allowParams: f[4] == "true", params: f[5], allowReturns: f[6] == "true", returns: f[7]}
			if mode, rest, ok := strings.Cut(f[3], ":"); ok {
				parts := strings.Split(rest, ":")
				t.subject, t.subjectType = mode, parts[0]
				t.category, t.global = strings.Contains(rest, "category=true"), strings.Contains(rest, "global=true")
			}
			if f[8] != "null" {
				t.hasPointers = true
				for p := range strings.SplitSeq(strings.Trim(f[8], "[]"), ", ") {
					if p != "" {
						t.pointers = append(t.pointers, strings.ToLower(p))
					}
				}
			}
			d.triggers = append(d.triggers, t)
			d.triggerBy[t.name] = t
		}
	}

	// the command declarations and their pointers
	eng, err := readLines(filepath.Join(ref.content, "scripts", "engine.rs2"))
	if err != nil {
		return nil, err
	}
	for _, line := range eng {
		m := commandHeader.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		c := &genCommand{name: m[1], declared: strings.HasPrefix(line[len("[command,"+m[1]+"]"):], "(")}
		c.params, c.returns = parseParams(m[2]), parseTypes(m[3])
		d.commands = append(d.commands, c)
		d.commandBy[c.name] = c
	}
	symDir := filepath.Join(ref.engine, "data", "symbols")
	cmdSym, err := readLines(filepath.Join(symDir, "commands.sym"))
	if err != nil {
		return nil, err
	}
	for _, line := range cmdSym {
		f := strings.Split(line, "\t")
		if len(f) < 3 {
			continue
		}
		get := func(i int) string {
			if i < len(f) {
				return f[i]
			}
			return ""
		}
		setText, conditional := strings.CutPrefix(get(3), "CONDITIONAL:")
		for k, name := range []string{f[1], "." + f[1]} {
			c := d.commandBy[name]
			if c == nil {
				continue
			}
			// `a:b` is the plain command's list and the dot command's; one
			// list without a colon is both (the jar's substringAfter)
			half := func(s string) []string {
				a, b, ok := strings.Cut(s, ":")
				if k == 1 && ok {
					a = b
				}
				return pointerList(a)
			}
			c.required, c.sets, c.corrupts, c.conditional = half(get(2)), half(setText), half(get(4)), conditional
		}
	}

	// the symbols
	syms, err := filepath.Glob(filepath.Join(symDir, "*.sym"))
	if err != nil {
		return nil, err
	}
	for _, p := range syms {
		kind := strings.TrimSuffix(filepath.Base(p), ".sym")
		if kind == "commands" || kind == "runescript" || kind == "constant" {
			continue
		}
		lines, err := readLines(p)
		if err != nil {
			return nil, err
		}
		for _, line := range lines {
			f := strings.Split(line, "\t")
			if len(f) < 2 || f[1] == "" {
				continue
			}
			d.names[kind] = append(d.names[kind], f[1])
			typ := ""
			if len(f) > 2 {
				typ = f[2]
			}
			switch kind {
			case "varp":
				d.varps = append(d.varps, genVar{name: f[1], typ: typ, protected: len(f) > 3 && f[3] == "true"})
			case "varn":
				d.varns = append(d.varns, genVar{name: f[1], typ: typ})
			case "vars":
				d.varss = append(d.varss, genVar{name: f[1], typ: typ})
			case "param":
				d.params = append(d.params, genParam{name: f[1], typ: typ})
			case "dbcolumn":
				d.columns[f[1]] = parseTypes(typ)
				d.columnList = append(d.columnList, f[1])
			}
		}
	}
	d.names["namedobj"] = d.names["obj"]

	// the constants: the reference content's and the fixture's
	refConst, err := readLines(filepath.Join(symDir, "constant.sym"))
	if err != nil {
		return nil, err
	}
	own, err := os.ReadFile(fixtureConstants)
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(constantSymbols(refConst, string(own)), "\n") {
		if name, value, ok := strings.Cut(line, "\t"); ok {
			d.constants = append(d.constants, [2]string{name, value})
		}
	}

	// the content scripts
	var files []string
	err = filepath.WalkDir(filepath.Join(ref.content, "scripts"), func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() && strings.HasSuffix(p, ".rs2") && filepath.Base(p) != "engine.rs2" {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	for _, p := range files {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		var cur *genScript
		var body strings.Builder
		flush := func() {
			if cur != nil {
				cur.text = strings.TrimRight(body.String(), "\n") + "\n"
				d.scripts = append(d.scripts, cur)
				d.scriptBy[cur.name] = append(d.scriptBy[cur.name], cur)
			}
			body.Reset()
		}
		for line := range strings.Lines(strings.ReplaceAll(string(b), "\r", "")) {
			if m := scriptHeader.FindStringSubmatch(line); m != nil {
				flush()
				cur = &genScript{trigger: m[1], name: m[2], header: m[0], params: parseParams(m[3]), returns: parseTypes(m[4])}
			}
			if cur != nil {
				body.WriteString(line)
			}
		}
		flush()
	}
	if len(d.types) == 0 || len(d.triggers) == 0 || len(d.commands) == 0 || len(d.scripts) == 0 {
		return nil, fmt.Errorf("the generator's data is incomplete: %d types, %d triggers, %d commands, %d content scripts",
			len(d.types), len(d.triggers), len(d.commands), len(d.scripts))
	}
	return d, nil
}
