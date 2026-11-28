// Package vectors is the form in which goscape's script compiler is held
// against the compiler the pinned Engine-TS bundles: one-file sources, and
// for each the verdict, the diagnostics and the decoded scripts.
//
// It is shared by the committed fixture's tests (pkg/pack/compiler,
// testdata/literals*) and by tools/compilerdiff, which runs the reference
// compiler and writes the same records.
//
// A file of vectors is a sequence of records
//
//	### <label>
//	<the source>
//	=== accept | reject | throw [tree]
//	<what followed>
//
// where what followed is
//
//   - the compiler's diagnostics as `line:column: KIND: text` (a diagnostic in
//     a file other than the source, t.rs2, keeps `<file>:` in front), in the
//     order they were printed — the errors of a reject, and the warnings of
//     an accept;
//   - for accept, then the scripts written, read back the way Engine-TS's
//     ScriptFile.decode reads them: id, name, lookup key, parameter types,
//     local and argument counts, line table, `opcode:operand` per
//     instruction, switch tables;
//   - for throw, the message of the Error that left the compiler, one line
//     of it per line.
//
// A source always ends in a line end, and no line of it starts with `### `
// or `=== `.
package vectors

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
	"github.com/zsrv/goscape/pkg/script"
)

// The verdicts.
const (
	Accept = "accept"
	Reject = "reject"
	Throw  = "throw"
)

// SourceName is the file a vector's source is compiled as.
const SourceName = "t.rs2"

// Vector is one source and what a compiler made of it.
type Vector struct {
	Label string
	// Src is the source, ending in a line end.
	Src string
	// Verdict is Accept, Reject or Throw ("" in a file of sources only;
	// tools/compilerdiff also writes crash and hang for a compiler that
	// did not finish).
	Verdict string
	// TreeOnly marks a vector whose result needs what only the packed
	// configs of the whole reference tree know (a variable's or a param's
	// type, a table's columns, which inventories are protected).
	TreeOnly bool
	// Out is what followed the verdict, a line per element.
	Out []string
}

// Parse reads a file of vectors. A record without a `===` line is a source
// alone (a hand-written file of sources); Format always writes the line.
func Parse(b []byte) ([]Vector, error) {
	var out []Vector
	recs := strings.Split(string(b), "\n### ")
	for i, rec := range recs {
		rec = strings.TrimPrefix(rec, "### ")
		if strings.TrimSpace(rec) == "" {
			continue
		}
		label, rest, _ := strings.Cut(rec, "\n")
		v := Vector{Label: label}
		src, result, ok := strings.Cut(rest, "\n=== ")
		if !ok {
			// a source alone: its last line end is the one the next
			// record's `### ` was split at, unless this is the last record
			v.Src = rest
			if i < len(recs)-1 || !strings.HasSuffix(rest, "\n") {
				v.Src += "\n"
			}
			out = append(out, v)
			continue
		}
		v.Src = src + "\n"
		head, body, _ := strings.Cut(result, "\n")
		v.Verdict, _, v.TreeOnly = strings.Cut(head, " tree")
		for line := range strings.SplitSeq(body, "\n") {
			if line != "" {
				v.Out = append(v.Out, line)
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// Read reads the file of vectors at path.
func Read(path string) ([]Vector, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(b)
}

// ValidSource reports whether src can be a vector's source: it ends in a
// line end and no line of it would be read as a record's boundary.
func ValidSource(src string) bool {
	return strings.HasSuffix(src, "\n") && !strings.HasPrefix(src, "### ") && !strings.HasPrefix(src, "=== ") &&
		!strings.Contains(src, "\n### ") && !strings.Contains(src, "\n=== ")
}

// Format writes vectors in the form Parse reads. A vector without a verdict
// (a source not compiled yet) gets an empty one.
func Format(vs []Vector) []byte {
	var b bytes.Buffer
	for _, v := range vs {
		fmt.Fprintf(&b, "### %s\n%s", v.Label, v.Src)
		b.WriteString("=== " + v.Verdict)
		if v.TreeOnly {
			b.WriteString(" tree")
		}
		b.WriteByte('\n')
		for _, line := range v.Out {
			b.WriteString(line + "\n")
		}
	}
	return b.Bytes()
}

// ScriptPack is pack/script.pack as the pack step leaves it before the
// compiler runs on a tree whose only scripts are src's (Engine-TS
// tools/pack/PackFile.ts regenScriptPack / crawlConfigNames): every line that
// starts with `[`, cut after its first `]`, numbered in order of first
// appearance.
func ScriptPack(src string) []string {
	var names []string
	seen := map[string]bool{}
	for line := range strings.Lines(src) {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		name := line[:strings.Index(line, "]")+1]
		if !seen[name] {
			names = append(names, name)
			seen[name] = true
		}
	}
	return names
}

var diagnosticLine = regexp.MustCompile(`(?m)^(?:.*/)?([^/:\n]+\.rs2):(\d+:\d+: [A-Z_]+: .*)$`)

// Diagnostics picks the diagnostics out of what a compiler printed: the
// `<path>:line:column: KIND: text` lines, the path cut to nothing for the
// source itself and to the file name for any other file.
func Diagnostics(printed string) []string {
	var diags []string
	for _, m := range diagnosticLine.FindAllStringSubmatch(printed, -1) {
		if m[1] == SourceName {
			diags = append(diags, m[2])
		} else {
			diags = append(diags, m[1]+":"+m[2])
		}
	}
	return diags
}

// A GoPanic is the verdict Compile gives when goscape's compiler panicked
// with a Go runtime error (a nil dereference, an index out of range) rather
// than with the text of a reference throw. It is never a reference verdict.
const GoPanic = "panic"

// Compile compiles one source with goscape in dir — dir/scripts holds the
// tree's other scripts (engine.rs2), the source is written there as t.rs2 and
// the output below dir/out — with the given symbols, and returns goscape's
// verdict and what followed, in a Vector's form.
func Compile(dir string, symbols map[string]*runescript.CompilerTypeInfo, src string) (verdict string, out []string, err error) {
	if err := os.WriteFile(filepath.Join(dir, "scripts", SourceName), []byte(src), 0o644); err != nil {
		return "", nil, err
	}
	scripts := &runescript.CompilerTypeInfo{Map: map[string]string{}}
	for i, name := range ScriptPack(src) {
		scripts.Map[strconv.Itoa(i)] = name
	}
	symbols = maps.Clone(symbols)
	symbols["runescript"] = scripts

	outDir := filepath.Join(dir, "out")
	if err := os.RemoveAll(outDir); err != nil {
		return "", nil, err
	}
	var printed bytes.Buffer
	err = runescript.Compile(runescript.Config{
		SourcePaths: []string{filepath.Join(dir, "scripts")},
		Symbols:     symbols,
		Writer:      runescript.WriterConfig{Jag: &runescript.JagWriterConfig{Output: outDir}},
		Handler:     &diagnostics.BaseDiagnosticsHandler{Out: &printed},
	})
	if internal, ok := errors.AsType[*runescript.InternalError](err); ok {
		if rt, ok := internal.Value.(runtime.Error); ok {
			return GoPanic, []string{rt.Error()}, nil
		}
		return Throw, nonEmptyLines(fmt.Sprint(internal.Value)), nil
	}
	diags := Diagnostics(printed.String())
	if err != nil {
		return Reject, diags, nil
	}
	dump, err := Dump(outDir)
	if err != nil {
		// the reference run reports a dump it cannot make the same way
		return Throw, []string{"DUMP: " + err.Error()}, nil
	}
	return Accept, append(diags, dump...), nil
}

func nonEmptyLines(s string) []string {
	var out []string
	for line := range strings.SplitSeq(s, "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// decoded is a script as Engine-TS's ScriptFile.decode reads it.
type decoded struct {
	name                                         string
	lookupKey                                    int32
	paramTypes                                   []byte
	intLocals, stringLocals, intArgs, stringArgs int
	pcs, lines                                   []int32
	opcodes                                      []int
	intOperands                                  []int32
	stringOperands                               []string
	isString                                     []bool
	switches                                     []map[int32]int32
}

// errShort is what a read past the end of a script's bytes gives: Engine-TS
// reads through a DataView, which throws a RangeError there.
var errShort = errors.New("Offset is outside the bounds of the DataView")

// decode reads one script's bytes exactly as Engine-TS's ScriptFile.decode
// does (src/engine/script/ScriptFile.ts): header and line table from the
// front, counts and switch tables from the trailer, then instructions for as
// long as the read position is before the trailer — however many the trailer
// says there are. The reference compiler writes scripts for which the two
// disagree (a string with a character outside the BMP is counted in UTF-16
// units and written wider), and reading those the reference's way is what
// keeps such a script comparable; goscape's runtime decoder, pkg/script,
// sizes its arrays by the count and is not used here.
func decode(data []byte) (d *decoded, err error) {
	defer func() {
		if r := recover(); r != nil {
			d, err = nil, errShort
		}
	}()
	length := len(data)
	if length < 16 {
		return nil, errors.New("Invalid script file (minimum length)")
	}
	pos := length - 2
	g1 := func() int { pos++; return int(data[pos-1]) }
	g2 := func() int { pos += 2; return int(binary.BigEndian.Uint16(data[pos-2:])) }
	g4s := func() int32 { pos += 4; return int32(binary.BigEndian.Uint32(data[pos-4:])) }
	gjstr := func() string {
		// Packet.gjstr(0): up to the terminator, or to the last byte, which
		// is dropped
		var b []byte
		for {
			c := data[pos]
			pos++
			if c == 0 || pos >= length {
				return string(b)
			}
			b = append(b, c)
		}
	}
	trailerPos := length - g2() - 12 - 2
	if trailerPos < 0 || trailerPos >= length {
		return nil, errors.New("Invalid script file (bad trailer pos)")
	}
	pos = trailerPos
	d = &decoded{}
	g4s() // the instruction count: read, not used
	d.intLocals, d.stringLocals, d.intArgs, d.stringArgs = g2(), g2(), g2(), g2()
	for range g1() {
		table := map[int32]int32{}
		for range g2() {
			key := g4s()
			table[key] = g4s()
		}
		d.switches = append(d.switches, table)
	}
	pos = 0
	d.name = gjstr()
	gjstr() // the source file's path
	d.lookupKey = g4s()
	for range g1() {
		d.paramTypes = append(d.paramTypes, byte(g1()))
	}
	for range g2() {
		d.pcs = append(d.pcs, g4s())
		d.lines = append(d.lines, g4s())
	}
	for trailerPos > pos {
		op := g2()
		var operand int32
		var text string
		large := op <= 100
		switch script.Opcode(op) {
		case script.OpReturn, script.OpPopIntDiscard, script.OpPopStringDiscard, script.OpGosub, script.OpJump:
			large = false
		}
		switch {
		case script.Opcode(op) == script.OpPushConstantString:
			text = gjstr()
		case large:
			operand = g4s()
		default:
			operand = int32(g1())
		}
		d.opcodes = append(d.opcodes, op)
		d.intOperands = append(d.intOperands, operand)
		d.stringOperands = append(d.stringOperands, text)
		d.isString = append(d.isString, script.Opcode(op) == script.OpPushConstantString)
	}
	return d, nil
}

// Dump reads script.dat / script.idx in outDir back the way the reference
// run's dump does (Engine-TS ScriptFile.decode per entry) and prints each
// script in a Vector's form.
func Dump(outDir string) ([]string, error) {
	dat, err := os.ReadFile(filepath.Join(outDir, "script.dat"))
	if err != nil {
		return nil, err
	}
	idx, err := os.ReadFile(filepath.Join(outDir, "script.idx"))
	if err != nil {
		return nil, err
	}
	entries := int(binary.BigEndian.Uint32(dat))
	pos := 8
	var out []string
	for id := range entries {
		size := int(binary.BigEndian.Uint32(idx[4+4*id:]))
		if size == 0 {
			continue
		}
		s, err := decode(dat[pos : pos+size])
		if err != nil {
			return nil, fmt.Errorf("script %d: %w", id, err)
		}
		pos += size
		if strings.HasPrefix(s.name, "[command") {
			continue
		}
		params := make([]string, len(s.paramTypes))
		for i, p := range s.paramTypes {
			params[i] = strconv.Itoa(int(p))
		}
		lines := make([]string, len(s.pcs))
		for i := range s.pcs {
			lines[i] = fmt.Sprintf("%d:%d", s.pcs[i], s.lines[i])
		}
		code := make([]string, len(s.opcodes))
		for i, op := range s.opcodes {
			if s.isString[i] {
				code[i] = fmt.Sprintf("%d:%s", op, jsonQuoteBytes(s.stringOperands[i]))
			} else {
				code[i] = fmt.Sprintf("%d:%d", op, s.intOperands[i])
			}
		}
		var switches strings.Builder
		for _, table := range s.switches {
			keys := slices.Sorted(maps.Keys(table))
			cells := make([]string, len(keys))
			for i, k := range keys {
				cells[i] = fmt.Sprintf("%d->%d", k, table[k])
			}
			switches.WriteString("{" + strings.Join(cells, ",") + "}")
		}
		line := fmt.Sprintf("SCRIPT %d %s key=%d params=[%s] locals=%d/%d args=%d/%d lines=[%s] :: %s",
			id, s.name, s.lookupKey, strings.Join(params, ","), s.intLocals, s.stringLocals,
			s.intArgs, s.stringArgs, strings.Join(lines, ","), strings.Join(code, " | "))
		if switches.Len() > 0 {
			line += " SWITCH" + switches.String()
		}
		out = append(out, line)
	}
	return out, nil
}

// jsonQuoteBytes prints a decoded string operand as the reference run's dump
// does: Engine-TS reads a script's string one character per byte
// (String.fromCharCode) and the dump is JSON.stringify of that.
func jsonQuoteBytes(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := range len(s) {
		switch c := s[i]; c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, c)
			} else {
				b.WriteRune(rune(c))
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

var syntaxError = regexp.MustCompile(`^((?:[^/:]+\.rs2:)?\d+:\d+: SYNTAX_ERROR): `)

// Comparable is what of a result two compilers are held to. A syntax error's
// wording, and which further syntax errors follow a file's first, are the
// parser generator's (its token names, its recovery), so of the syntax
// errors only the first one's position stays; every other line — the other
// diagnostics, the text of a throw, the decoded scripts — stays whole.
func Comparable(verdict string, out []string) []string {
	if verdict == Throw {
		return out
	}
	kept := make([]string, 0, len(out))
	seen := false
	for _, line := range out {
		m := syntaxError.FindStringSubmatch(line)
		switch {
		case m == nil:
			kept = append(kept, line)
		case !seen:
			kept = append(kept, m[1])
			seen = true
		}
	}
	return kept
}

// Differs reports how a result (verdict, out) differs from the reference's
// v, as text for a test failure, or "" where they agree.
func Differs(v Vector, verdict string, out []string) string {
	if verdict == v.Verdict && slices.Equal(Comparable(verdict, out), Comparable(v.Verdict, v.Out)) {
		return ""
	}
	var src strings.Builder
	for line := range strings.Lines(v.Src) {
		src.WriteString("    > " + line)
	}
	return fmt.Sprintf("%s\n%s  reference: %s\n    %s\n  goscape:   %s\n    %s", v.Label, src.String(), v.Verdict,
		strings.Join(v.Out, "\n    "), verdict, strings.Join(out, "\n    "))
}
