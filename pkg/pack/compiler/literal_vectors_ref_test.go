package compiler

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/zsrv/goscape/pkg/pack/compiler/diagnostics"
	"github.com/zsrv/goscape/pkg/pack/compiler/runescript"
	"github.com/zsrv/goscape/pkg/script"
)

// The literal-typing and symbol-lookup fixture, testdata/vectors245.2.
//
// vectors.txt holds 9453 one-file sources and what the compiler this pin
// runs made of each: the Kotlin RuneScriptCompiler.jar that Engine-TS 3c16994c
// ships (tools/pack/PackAll.ts:51 runs `java -jar RuneScriptCompiler.jar`),
// RUN under JDK 25, one source per run, on a neptune.toml naming as `sources`
// a directory of the reference's engine.rs2 and the one source as t.rs2, and
// as `symbols` the reference tree's data/symbols/*.sym with constant.sym
// written from scripts/literals.constant the way tools/pack/CompilerSymbols.ts
// writes it and runescript.sym numbering the source's `[`-lines in order, as
// crawlConfigNames does. A
// record is
//
//	### <label>
//	<the source>
//	=== accept | reject | throw
//	<what followed>
//
// where what followed is, for accept, the scripts the jar wrote, read back
// with Engine-TS's ScriptFile.decode (id, name, lookup key, parameter types,
// local and argument counts, line table, `opcode:operand` per instruction,
// switch tables); for reject, its diagnostics as `line:column: KIND: text`;
// for throw, the exception the JVM died with (`class: message`; the jar
// prints the stack trace and exits 1 without a diagnostic, and the pack
// fails). The identity hash the JVM prints for an object is written `@*`.
//
// The sources are the ones the earlier comparisons used (p-*, k-*) and,
// beside them: integer literals in every radix and size under every kind of
// hint (x-int-*, x-def-*, y-big-*), calc, long, conditions, switch keys,
// assignments, returns, call arguments, joined strings, chars, constants,
// names that are not symbols of the wanted kind (x-name-*), interface and
// component names (y-if-*), names in another case or spelling, coords and
// string tags (n-norm-*), every type name wherever a type can be named
// (t-<type>-*), one name for each set of symbol types that share a name in
// the 245.2 content (m-<types>-*), and the broader set of the rev-225
// comparison (e-*): this pin's commands with each kind of literal as each
// argument, the names of the built-in symbol types under each hint, game
// variables, switch keys, long, letter case, type names, the character code
// of a type wherever it is written, the bytes of a string, debugproc headers,
// and the tokens more than one lexer rule matches.
//
// Then come 416 probes: the 178 that the comparison of the later pins'
// TypeScript compilers added (n-sw-*, n-enum*, n-str-*, n-chr-*, n-hdr-*,
// n-inf-*, n-star-*), run here against the jar, and 238 of this pin's own
// (o-*) that pin the same classes down on it — a switch over a name that is
// no type, the key of an enum whose input type is none, the parenthesis
// after a script's header, a jump where a value is read, an unused value,
// columns and char literals outside ASCII, string escapes, the star command,
// integers too long, and what the tree builder throws beside a syntax error.
//
// The last 493 (q-*, and the six o-jumpl-* that waited for them) put an
// expression of the type `nothing` — a jump — and one of the type `unit` — a
// call that returns no value — wherever a value is expected: a declaration,
// an assignment, a game variable, the argument of a command, a proc, a jump,
// a calc operand, a joined string, a return value, either side of a
// condition, a switch condition and key, an array index, size and element,
// the arguments of enum, of the param, queue, timer and db commands and of
// dump — in a label, a proc and a queue script.
//
// goscape is held to the verdict, to every diagnostic's position and text —
// for a syntax error only to the position of the first one, the wording being
// the parser generator's — and to the decoded scripts. The text of a throw is
// compared too: goscape's compile fails with an error that carries it.
//
// pack/ and scripts/engine.rs2 are cuts of the reference content's: the lines
// whose name occurs in a source. TestLiteralVectors_ReferenceTree runs the same
// vectors against the whole reference tree when GOSCAPE_REF245_DIR is set; the
// vectors that need what only the packed configs know (a varp's type, an
// overlay interface) carry `tree` after the verdict and are left to it.
const literalsFixture = "testdata/vectors245.2"

// literalsShard names the environment variable that gives a copy of the test
// binary its share of the vectors, "i/n" (see TestLiteralVectors_ReferenceTree).
const literalsShard = "GOSCAPE_LITERALS_SHARD"

// unreadableScripts: the vectors whose script the jar itself writes
// unreadable — a string with a character outside the BMP, whose second byte
// is a 0x00 that ends the string early. goscape writes the same bytes (RUN:
// both script.dat files read back alike with Engine-TS's ScriptFile.decode),
// but what a decoder makes of the bytes after the early terminator is the
// decoder's own: pkg/script.Decode reads one instruction more than
// ScriptFile.decode does here. For these only the verdict is held.
var unreadableScripts = map[string]bool{"e-s-ret-28": true}

type literalVector struct {
	label, src, verdict string
	treeOnly            bool
	want                []string
}

func readLiteralVectors(t *testing.T) []literalVector {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(literalsFixture, "vectors.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []literalVector
	for rec := range strings.SplitSeq(string(b), "\n### ") {
		rec = strings.TrimPrefix(rec, "### ")
		if strings.TrimSpace(rec) == "" {
			continue
		}
		label, rest, _ := strings.Cut(rec, "\n")
		src, result, ok := strings.Cut(rest, "\n=== ")
		if !ok {
			t.Fatalf("vector %s has no verdict", label)
		}
		head, body, _ := strings.Cut(result, "\n")
		v := literalVector{label: label, src: src + "\n"}
		v.verdict, _, v.treeOnly = strings.Cut(head, " tree")
		for line := range strings.SplitSeq(body, "\n") {
			if line != "" {
				v.want = append(v.want, line)
			}
		}
		out = append(out, v)
	}
	return out
}

var (
	literalHeader     = regexp.MustCompile(`(?m)^\[[^\]\n]*\]`)
	literalDiagnostic = regexp.MustCompile(`(?m)^.*t\.rs2:(\d+:\d+: [A-Z_]+: .*)$`)
	literalSyntaxPos  = regexp.MustCompile(`^\d+:\d+: SYNTAX_ERROR`)
)

// compileLiteralVector compiles one source in tree (scripts/, pack/) with
// the given symbols and returns goscape's verdict and what followed, in the
// vectors' form.
func compileLiteralVector(tree string, symbols map[string]*runescript.CompilerTypeInfo, src string) (string, []string, error) {
	if err := os.WriteFile(filepath.Join(tree, "scripts", "t.rs2"), []byte(src), 0o644); err != nil {
		return "", nil, err
	}
	// script.pack as Engine-TS crawlConfigNames makes it (tools/pack/PackFile.ts):
	// every line that starts with `[`, up to its first `]`, once each, in order
	scripts := &runescript.CompilerTypeInfo{Map: map[string]string{}}
	seen := map[string]bool{}
	for _, m := range literalHeader.FindAllString(src, -1) {
		if !seen[m] {
			scripts.Map[strconv.Itoa(len(seen))] = m
			seen[m] = true
		}
	}
	symbols = maps.Clone(symbols)
	symbols["runescript"] = scripts

	outDir := filepath.Join(tree, "out")
	if err := os.RemoveAll(outDir); err != nil {
		return "", nil, err
	}
	var printed bytes.Buffer
	err := runescript.Compile(runescript.Config{
		SourcePaths: []string{filepath.Join(tree, "scripts")},
		Symbols:     symbols,
		Features:    ServerCompileFeatures(),
		Writer:      runescript.WriterConfig{Jag: &runescript.JagWriterConfig{Output: outDir}},
		Handler:     &diagnostics.BaseDiagnosticsHandler{Out: &printed},
	})
	if internal, ok := errors.AsType[*runescript.InternalError](err); ok {
		return "throw", []string{fmt.Sprint(internal.Value)}, nil
	}
	if key, ok := errors.AsType[*runescript.UnsupportedCaseKeyError](err); ok {
		return "throw", []string{fmt.Sprintf("java.lang.IllegalStateException: %v", key.Key)}, nil
	}
	if err != nil {
		var diags []string
		for _, m := range literalDiagnostic.FindAllStringSubmatch(printed.String(), -1) {
			diags = append(diags, m[1])
		}
		return "reject", diags, nil
	}
	dump, err := dumpLiteralScripts(outDir)
	return "accept", dump, err
}

// dumpLiteralScripts reads script.dat / script.idx back the way the
// reference run's dump does (Engine-TS ScriptFile.decode per entry) and
// prints each script in the vectors' form.
func dumpLiteralScripts(outDir string) ([]string, error) {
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
		s, err := script.Decode(dat[pos : pos+size])
		if err != nil {
			return nil, fmt.Errorf("script %d: %w", id, err)
		}
		pos += size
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
		code := make([]string, len(s.Opcodes))
		for i, op := range s.Opcodes {
			if op == script.OpPushConstantString {
				code[i] = fmt.Sprintf("%d:%s", op, jsQuote(s.StringOperands[i]))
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
		out = append(out, line)
	}
	return out, nil
}

// jsQuote prints a script's string operand as the reference run's dump does:
// ScriptFile.decode reads it one byte per character and JSON.stringify quotes
// it.
func jsQuote(raw string) string {
	chars := make([]rune, len(raw))
	for i := range len(raw) {
		chars[i] = rune(raw[i])
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(string(chars)); err != nil {
		return strconv.Quote(raw)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// checkLiteralVector reports how goscape's result for v differs from the
// reference's, or "".
func checkLiteralVector(v literalVector, verdict string, got []string) string {
	differs := func() string {
		return fmt.Sprintf("%s\n%s  reference: %s\n    %s\n  goscape:   %s\n    %s", v.label, indent(v.src), v.verdict,
			strings.Join(v.want, "\n    "), verdict, strings.Join(got, "\n    "))
	}
	if verdict != v.verdict {
		return differs()
	}
	if verdict == "accept" && unreadableScripts[v.label] {
		return ""
	}
	switch {
	case verdict == "throw":
		if slices.Equal(got, v.want) {
			return ""
		}
	case verdict == "reject" && len(v.want) > 0 && literalSyntaxPos.MatchString(v.want[0]):
		if len(got) > 0 && literalSyntaxPos.FindString(got[0]) == literalSyntaxPos.FindString(v.want[0]) {
			return ""
		}
	default:
		if slices.Equal(got, v.want) {
			return ""
		}
	}
	return differs()
}

func indent(s string) string {
	var b strings.Builder
	for line := range strings.Lines(s) {
		b.WriteString("    > " + line)
	}
	return b.String()
}

// runLiteralVectors compiles every vector in tree and reports the ones whose
// result is not the reference's.
func runLiteralVectors(t *testing.T, tree string, symbols map[string]*runescript.CompilerTypeInfo, vectors []literalVector) {
	t.Helper()
	var failed []string
	for _, v := range vectors {
		verdict, got, err := compileLiteralVector(tree, symbols, v.src)
		msg := ""
		if err != nil {
			msg = fmt.Sprintf("%s: %v", v.label, err)
		} else {
			msg = checkLiteralVector(v, verdict, got)
		}
		if msg == "" {
			continue
		}
		if failed = append(failed, v.label); len(failed) <= 10 {
			t.Error(msg)
		}
	}
	if len(failed) > 0 {
		t.Errorf("%d of %d vectors differ from the reference compiler: %s", len(failed), len(vectors), strings.Join(failed, " "))
	}
}

// TestLiteralVectors_ReferenceCompiler: goscape accepts and rejects what the
// compiler this pin bundles does, with its diagnostics and its code, on the
// fixture's cut of the reference symbols.
func TestLiteralVectors_ReferenceCompiler(t *testing.T) {
	all := readLiteralVectors(t)
	if len(all) != 9453 {
		t.Fatalf("vectors.txt holds %d vectors, want 9453", len(all))
	}
	vectors := slices.DeleteFunc(slices.Clone(all), func(v literalVector) bool { return v.treeOnly })

	tree := t.TempDir()
	packs, err := os.ReadDir(filepath.Join(literalsFixture, "pack"))
	if err != nil {
		t.Fatal(err)
	}
	files := []string{"scripts/engine.rs2", "scripts/literals.constant"}
	for _, p := range packs {
		files = append(files, "pack/"+p.Name())
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(literalsFixture, f))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(tree, f), string(b))
	}
	symbols, err := bridgedSymbolsCore(tree, emptyConfigLoaders())
	if err != nil {
		t.Fatal(err)
	}
	runLiteralVectors(t, tree, symbols, vectors)
}

// TestLiteralVectors_ReferenceTree: the same vectors, all of them, against
// the symbols of the whole reference tree — the tree the reference compiler
// was run on. Needs GOSCAPE_REF245_DIR (the reference `engine` directory).
//
// A compile with the whole symbol set takes a tenth of a second and
// runescript.Compile cannot run twice at once in one process (Setup changes
// options on the shared primitive types), so the vectors are dealt out to
// copies of this test binary, one share each (literalsShard).
func TestLiteralVectors_ReferenceTree(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF245_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF245_DIR not set")
	}
	vectors := readLiteralVectors(t)

	share := os.Getenv(literalsShard)
	if share == "" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		n := min(runtime.GOMAXPROCS(0), 16)
		outs, errs := make([][]byte, n), make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestLiteralVectors_ReferenceTree$")
				cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%d/%d", literalsShard, i, n))
				outs[i], errs[i] = cmd.CombinedOutput()
			})
		}
		wg.Wait()
		for i := range n {
			if errs[i] != nil {
				t.Errorf("share %d of %d: %v\n%s", i, n, errs[i], outs[i])
			}
		}
		return
	}
	var share0, shares int
	if _, err := fmt.Sscanf(share, "%d/%d", &share0, &shares); err != nil || shares <= 0 {
		t.Fatalf("%s=%q", literalsShard, share)
	}
	var mine []literalVector
	for k, v := range vectors {
		if k%shares == share0 {
			mine = append(mine, v)
		}
	}

	// the reference content is read in place: a tree of links to it
	content := filepath.Join(ref, "..", "content")
	packs, err := filepath.Glob(filepath.Join(content, "pack", "*.pack"))
	if err != nil || len(packs) == 0 {
		t.Fatalf("no pack files below %s: %v", content, err)
	}
	constants, err := os.ReadFile(filepath.Join(literalsFixture, "scripts", "literals.constant"))
	if err != nil {
		t.Fatal(err)
	}
	tree := t.TempDir()
	writeFile(t, filepath.Join(tree, "scripts", "literals.constant"), string(constants))
	links := map[string]string{filepath.Join(content, "scripts", "engine.rs2"): filepath.Join(tree, "scripts", "engine.rs2")}
	for _, p := range packs {
		if filepath.Base(p) != "script.pack" {
			links[p] = filepath.Join(tree, "pack", filepath.Base(p))
		}
	}
	if err := os.MkdirAll(filepath.Join(tree, "pack"), 0o755); err != nil {
		t.Fatal(err)
	}
	for from, to := range links {
		if err := os.Symlink(from, to); err != nil {
			t.Fatal(err)
		}
	}
	symbols, err := LoadCompilerSymbols(tree, filepath.Join(ref, "data", "pack"))
	if err != nil {
		t.Fatal(err)
	}
	runLiteralVectors(t, tree, symbols, mine)
}
