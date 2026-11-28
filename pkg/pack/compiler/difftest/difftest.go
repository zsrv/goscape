// Package difftest is what the compiler fixture's tests and
// tools/compilerdiff share: the form in which one-file sources and what a
// compiler made of them are kept, a compile of one source by goscape reported
// in that form, and the comparison of two such reports.
//
// A report is a verdict — accept, reject or throw — and what followed: for
// accept the scripts the compiler wrote, read back; for reject what the
// diagnostics handler printed; for throw the message of the error that left
// the compiler. The reference's reports come from running the
// @lostcityrs/runescript this pin bundles through Engine-TS's own
// tools/pack/Compiler.ts (tools/compilerdiff/refrun.ts).
package difftest

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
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

// Verdicts. Panic is goscape's alone: a Go runtime error inside the compiler,
// which is a bug whatever the reference does with the source. Hang and Crash
// are written by tools/compilerdiff for a source a compiler did not come back
// from.
const (
	Accept = "accept"
	Reject = "reject"
	Throw  = "throw"
	Panic  = "panic"
	Hang   = "hang"
	Crash  = "crash"
)

// SourceName is the file a source is compiled as.
const SourceName = "t.rs2"

// A Vector is one source and, in a fixture, what the reference compiler made
// of it.
type Vector struct {
	Label, Src string
	Verdict    string
	// TreeOnly marks a vector whose result needs what only the packed
	// configs of the whole reference tree know.
	TreeOnly bool
	// Want is, for accept, the SCRIPT lines; for reject, the diagnostics as
	// `line:column: KIND: text`; for throw, the message.
	Want []string
}

// ReadVectors reads a vectors file: records of
//
//	### <label>
//	<the source>
//	=== <verdict>[ tree]
//	<what followed>
//
// A file of sources alone (tools/compilerdiff's batches) has an empty verdict
// and nothing after it.
func ReadVectors(file string) ([]Vector, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var out []Vector
	for rec := range strings.SplitSeq(Records(string(b)), "\n### ") {
		rec = strings.TrimPrefix(rec, "### ")
		if strings.TrimSpace(rec) == "" {
			continue
		}
		label, rest, _ := strings.Cut(rec, "\n")
		src, result, ok := strings.Cut(rest, "\n=== ")
		if !ok {
			return nil, fmt.Errorf("%s: vector %s has no verdict line", file, label)
		}
		head, body, _ := strings.Cut(result, "\n")
		v := Vector{Label: label, Src: src + "\n"}
		v.Verdict, _, v.TreeOnly = strings.Cut(head, " tree")
		for line := range strings.SplitSeq(body, "\n") {
			if line != "" {
				v.Want = append(v.Want, line)
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// Records cuts the header off a vectors file's text: the lines before its
// first record (tools/compilerdiff names the tree a file's sources are for
// there).
func Records(text string) string {
	if strings.HasPrefix(text, "### ") {
		return text
	}
	if at := strings.Index(text, "\n### "); at >= 0 {
		return text[at+1:]
	}
	return ""
}

// String is v as a record of a vectors file.
func (v Vector) String() string {
	var b strings.Builder
	b.WriteString("### " + v.Label + "\n" + v.Src + "=== " + v.Verdict)
	if v.TreeOnly {
		b.WriteString(" tree")
	}
	b.WriteByte('\n')
	for _, w := range v.Want {
		b.WriteString(w + "\n")
	}
	return b.String()
}

// ValidSource reports why src cannot be a record's source, or "".
func ValidSource(src string) string {
	switch {
	case !strings.HasSuffix(src, "\n"):
		return "does not end in a newline"
	case strings.HasPrefix(src, "### ") || strings.Contains(src, "\n### "):
		return "has a line starting `### `"
	case strings.HasPrefix(src, "=== ") || strings.Contains(src, "\n=== "):
		return "has a line starting `=== `"
	case strings.Contains(src, "\r"):
		return "has a carriage return"
	}
	return ""
}

// A Result is what a compiler made of one source.
type Result struct {
	Verdict string
	// Printed is what the diagnostics handler printed, a line each, with the
	// source's path cut to its file name: `t.rs2:line:column: KIND: text`
	// and the two lines that show the place.
	Printed []string
	// Thrown is the message of a throw (or of a panic).
	Thrown string
	// Scripts are the SCRIPT lines of an accepted source and Raw their RAW
	// lines: per script, a digest of its bytes without the source path, and
	// the path's file name.
	Scripts, Raw []string
}

var diagnosticLine = regexp.MustCompile(`^` + regexp.QuoteMeta(SourceName) + `:(\d+:\d+: [A-Z_]+: .*)$`)

// Diagnostics are the diagnostics among r.Printed, as `line:column: KIND: text`.
func (r Result) Diagnostics() []string {
	var out []string
	for _, l := range r.Printed {
		if m := diagnosticLine.FindStringSubmatch(l); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// Lines is r as the lines after a `=== verdict` line.
func (r Result) Lines() []string {
	out := slices.Clone(r.Printed)
	if r.Verdict == Throw || r.Verdict == Panic {
		out = append(out, "THROWN: "+r.Thrown)
	}
	out = append(out, r.Scripts...)
	return append(out, r.Raw...)
}

// ParseResult is the inverse of Lines.
func ParseResult(verdict string, lines []string) Result {
	r := Result{Verdict: verdict}
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, "SCRIPT "):
			r.Scripts = append(r.Scripts, l)
		case strings.HasPrefix(l, "RAW "):
			r.Raw = append(r.Raw, l)
		case strings.HasPrefix(l, "THROWN: "):
			r.Thrown = strings.TrimPrefix(l, "THROWN: ")
		default:
			r.Printed = append(r.Printed, l)
		}
	}
	return r
}

// ScriptPack is pack/script.pack as the pack step leaves it before the
// compiler runs (Engine-TS tools/pack/PackFile.ts regenScriptPack /
// crawlConfigNames): every line that starts with `[`, cut after its first
// `]`, numbered in order of first appearance.
func ScriptPack(src string) []string {
	var names []string
	for line := range strings.Lines(src) {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		name := line[:strings.Index(line, "]")+1]
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// Compile compiles one source by goscape as scripts/t.rs2 of tree (which
// holds scripts/ with engine.rs2, and whose symbols are given) and reports
// what came of it. The runescript symbols are the source's own scripts,
// numbered as ScriptPack numbers them.
func Compile(tree string, symbols map[string]*runescript.CompilerTypeInfo, src string) (Result, error) {
	if err := os.WriteFile(filepath.Join(tree, "scripts", SourceName), []byte(src), 0o644); err != nil {
		return Result{}, err
	}
	scripts := &runescript.CompilerTypeInfo{Map: map[string]string{}}
	for id, name := range ScriptPack(src) {
		scripts.Map[strconv.Itoa(id)] = name
	}
	symbols = maps.Clone(symbols)
	symbols["runescript"] = scripts

	outDir := filepath.Join(tree, "out")
	if err := os.RemoveAll(outDir); err != nil {
		return Result{}, err
	}
	var printed bytes.Buffer
	err := runescript.Compile(runescript.Config{
		SourcePaths: []string{filepath.Join(tree, "scripts")},
		Symbols:     symbols,
		Writer:      runescript.WriterConfig{Jag: &runescript.JagWriterConfig{Output: outDir}},
		Handler:     &diagnostics.BaseDiagnosticsHandler{Out: &printed},
	})
	var res Result
	prefix := filepath.Join(tree, "scripts") + string(filepath.Separator)
	for line := range strings.Lines(printed.String()) {
		line = strings.TrimSuffix(line, "\n")
		if strings.TrimSpace(line) == "" {
			continue
		}
		res.Printed = append(res.Printed, strings.ReplaceAll(line, prefix, ""))
	}
	// the reference's throws: a panic recovered by the compiler, or one of
	// the writer's two switch-key errors
	if internal, ok := errors.AsType[*runescript.InternalError](err); ok {
		res.Verdict, res.Thrown = Throw, strings.ReplaceAll(fmt.Sprint(internal.Value), "\n", `\n`)
		if _, bug := internal.Value.(runtime.Error); bug {
			res.Verdict = Panic
			res.Thrown += " @ " + panicSite(internal.Stack)
		}
		return res, nil
	}
	if key, ok := errors.AsType[*runescript.UnsupportedSwitchKeyError](err); ok {
		res.Verdict, res.Thrown = Throw, key.Error()
		return res, nil
	}
	if key, ok := errors.AsType[*runescript.SwitchKeyOutOfRangeError](err); ok {
		res.Verdict, res.Thrown = Throw, key.Error()
		return res, nil
	}
	if err != nil {
		res.Verdict = Reject
		return res, nil
	}
	res.Verdict = Accept
	res.Scripts, res.Raw, err = DumpScripts(outDir)
	return res, err
}

// panicSite is the first frame of a recovered panic's stack that is in the
// compiler, as file:line.
func panicSite(stack []byte) string {
	lines := strings.Split(string(stack), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "panic(") {
			for _, f := range lines[i+1:] {
				f = strings.TrimSpace(f)
				if at := strings.Index(f, "/pkg/pack/compiler/"); at >= 0 {
					f, _, _ = strings.Cut(f[at+1:], " ")
					return f
				}
			}
		}
	}
	return "?"
}

// DumpScripts reads script.dat / script.idx of outDir back the way the
// reference run's dump does (Engine-TS ScriptFile.decode per entry) and
// prints each script but the commands as a SCRIPT line — id, name, lookup
// key, parameter types, local and argument counts, line table,
// `opcode:operand` per instruction, switch tables — and a RAW line.
func DumpScripts(outDir string) (scripts, raw []string, err error) {
	dat, err := os.ReadFile(filepath.Join(outDir, "script.dat"))
	if err != nil {
		return nil, nil, err
	}
	idx, err := os.ReadFile(filepath.Join(outDir, "script.idx"))
	if err != nil {
		return nil, nil, err
	}
	entries := int(binary.BigEndian.Uint32(dat))
	pos := 8
	for id := range entries {
		size := int(binary.BigEndian.Uint32(idx[4+4*id:]))
		if size == 0 {
			continue
		}
		data := dat[pos : pos+size]
		pos += size
		s, err := script.Decode(data)
		if err != nil {
			return nil, nil, fmt.Errorf("script %d: %w", id, err)
		}
		if strings.HasPrefix(s.Name, "[command") {
			continue
		}
		params := make([]string, len(s.ParamTypes))
		for i, p := range s.ParamTypes {
			params[i] = strconv.Itoa(int(p))
		}
		lines := make([]string, len(s.PCs))
		for i := range s.PCs {
			lines[i] = fmt.Sprintf("%d:%d", s.PCs[i], s.Lines[i])
		}
		// script.Decode sizes its instruction arrays by the script's
		// instruction count; Engine-TS's grow as it reads. They differ on a
		// script that cannot be read back — the reference writes one for a
		// string with a character outside the BMP (vectors s-str-28,
		// s-ret-28), where fewer instructions come out than were counted.
		// The unread tail (zero entries; no real script ends in
		// `push_constant_int 0`) is dropped.
		ops := s.Opcodes
		for len(ops) > 0 && ops[len(ops)-1] == 0 && s.IntOperands[len(ops)-1] == 0 {
			ops = ops[:len(ops)-1]
		}
		code := make([]string, len(ops))
		for i, op := range ops {
			if op == script.OpPushConstantString {
				code[i] = fmt.Sprintf("%d:%s", op, jsonQuoteBytes(s.StringOperands[i]))
			} else {
				code[i] = fmt.Sprintf("%d:%d", op, s.IntOperands[i])
			}
		}
		var switches strings.Builder
		for _, table := range s.SwitchTables {
			keys := slices.Sorted(maps.Keys(table))
			cells := make([]string, len(keys))
			for i, k := range keys {
				cells[i] = fmt.Sprintf("%d->%d", k, table[k])
			}
			switches.WriteString("{" + strings.Join(cells, ",") + "}")
		}
		line := fmt.Sprintf("SCRIPT %d %s key=%d params=[%s] locals=%d/%d args=%d/%d lines=[%s] :: %s",
			id, s.Name, int32(s.LookupKey), strings.Join(params, ","), s.IntLocalCount, s.StringLocalCount,
			s.IntArgCount, s.StringArgCount, strings.Join(lines, ","), strings.Join(code, " | "))
		if switches.Len() > 0 {
			line += " SWITCH" + switches.String()
		}
		scripts = append(scripts, line)
		raw = append(raw, rawLine(id, data))
	}
	return scripts, raw, nil
}

// rawLine is `RAW <id> <digest> <file>`: the SHA-1 (its first 16 hex digits)
// of the script's bytes with the source path taken out, and the path's last
// element. The path is the one field goscape writes differently on purpose
// (relative to the scripts directory; the reference writes it as the
// compiler was given it).
func rawLine(id int, data []byte) string {
	name := bytes.IndexByte(data, 0)
	if name < 0 {
		return fmt.Sprintf("RAW %d ? ?", id)
	}
	end := bytes.IndexByte(data[name+1:], 0)
	if end < 0 {
		return fmt.Sprintf("RAW %d ? ?", id)
	}
	source := string(data[name+1 : name+1+end])
	h := sha1.New()
	h.Write(data[:name+1])
	h.Write(data[name+1+end:])
	return fmt.Sprintf("RAW %d %s %s", id, hex.EncodeToString(h.Sum(nil))[:16], path.Base(filepath.ToSlash(source)))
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
