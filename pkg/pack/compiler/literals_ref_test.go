package compiler

import (
	"bytes"
	"encoding/binary"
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

// The compiler fixture, testdata/literals225.
//
// vectors.txt holds 6725 one-file sources and what the compiler this pin
// bundles made of each: @lostcityrs/runescript 0.9.4, RUN through Engine-TS
// e1dea19f's own tools/pack/Compiler.ts (runServerCompiler), under bun, on a
// content tree made of the reference's pack/*.pack name tables, its
// engine.rs2, scripts/literals.constant and the one source as t.rs2, with
// pack/script.pack numbering the source's scripts in order (as the pack's
// regenScriptPack would). A record is
//
//	### <label>
//	<the source>
//	=== accept | reject | throw
//	<what followed>
//
// where what followed is, for accept, the scripts the reference wrote, read
// back with Engine-TS's ScriptFile.decode (id, name, lookup key, parameter
// types, local and argument counts, line table, `opcode:operand` per
// instruction, switch tables); for reject, its diagnostics as
// `line:column: KIND: text`; for throw, the message of the Error that left
// CompileServerScript.
//
// The sources, by the first letter of the label:
//
//	p, k  the sources of the first pass on this branch and of rev-244's
//	x, y  integer literals in each radix and size under every hint, calc,
//	      long, conditions, switch keys, assignments, returns, call
//	      arguments, joined strings, chars, constants, names that are not
//	      symbols of the wanted kind, interface and component names
//	m     one name for each set of symbol types sharing a name in the 225
//	      content, in every hint position
//	z     this pin's commands and types: 21 literals as each kind of command
//	      argument, 44 names under 32 type hints, game variables, switch
//	      keys, long
//	c     names in another letter case
//	t     75 type names in each place a type is written
//	u, d  where a type's character code is written (arrays, enum types,
//	      queue / timer argument strings, a debugproc's parameters)
//	s     the bytes of a string
//	l     tokens more than one lexer rule matches, and names made of them
//	n     probes: a switch over a name that is no type (and where its
//	      diagnostic stands among the others), an enum whose input type
//	      names no type, string escapes and columns after characters of
//	      more than one byte, char literals, what a `(` after a script's
//	      header opens, an integer too long for a double, a star command
//	      without its second argument list, a discarded value
//
// goscape is held to the verdict, to every diagnostic's position and text —
// for a syntax error only to the position of the first one, the wording and
// the recovery being the parser generator's — to the message of a throw, and
// to the decoded scripts.
//
// pack/ and scripts/engine.rs2 are cuts of the reference content's: the lines
// whose name occurs in a source. TestLiteralVectors_ReferenceTree runs the same
// vectors against the whole reference tree when GOSCAPE_REF225_DIR is set; the
// vectors that need what only the packed configs know (a variable's or a
// param's type, a table's columns, which inventories are protected) carry
// `tree` after the verdict and are left to it.
const literalsFixture = "testdata/literals225"

// literalsShard names the environment variable that gives a copy of the test
// binary its share of the vectors, "i/n" (see TestLiteralVectors_ReferenceTree).
const literalsShard = "GOSCAPE_LITERALS_SHARD"

// literalsOnly names the environment variable that restricts both tests to
// the vectors whose label matches a regular expression, for looking at one.
const literalsOnly = "GOSCAPE_LITERALS_ONLY"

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
	// script.pack as the pack step leaves it before the compiler runs
	// (Engine-TS tools/pack/PackFile.ts regenScriptPack / crawlConfigNames):
	// every line that starts with `[`, cut after its first `]`, numbered in
	// order of first appearance
	scripts := &runescript.CompilerTypeInfo{Map: map[string]string{}}
	seen := map[string]bool{}
	for line := range strings.Lines(src) {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		name := line[:strings.Index(line, "]")+1]
		if !seen[name] {
			scripts.Map[strconv.Itoa(len(seen))] = name
			seen[name] = true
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
		Features:    ServerFeatures(),
		Writer:      runescript.WriterConfig{Jag: &runescript.JagWriterConfig{Output: outDir}},
		Handler:     &diagnostics.BaseDiagnosticsHandler{Out: &printed},
	})
	// the reference's throws: a panic recovered by the compiler, or one of
	// the writer's two switch-key errors
	if internal, ok := errors.AsType[*runescript.InternalError](err); ok {
		return "throw", []string{fmt.Sprint(internal.Value)}, nil
	}
	if key, ok := errors.AsType[*runescript.UnsupportedSwitchKeyError](err); ok {
		return "throw", []string{key.Error()}, nil
	}
	if key, ok := errors.AsType[*runescript.SwitchKeyOutOfRangeError](err); ok {
		return "throw", []string{key.Error()}, nil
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
		out = append(out, line)
	}
	return out, nil
}

// jsonQuoteBytes prints a decoded string operand as the reference run's dump
// did: Engine-TS reads a script's string one character per byte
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
	only := regexp.MustCompile(os.Getenv(literalsOnly))
	var failed []string
	for _, v := range vectors {
		if !only.MatchString(v.label) {
			continue
		}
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
	if len(all) != 6725 {
		t.Fatalf("vectors.txt holds %d vectors, want 6725", len(all))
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
// was run on. Needs GOSCAPE_REF225_DIR (the reference `engine` directory).
//
// A compile with the whole symbol set takes a tenth of a second and
// runescript.Compile cannot run twice at once in one process (Setup changes
// an option on the shared `long` type; nothing in goscape runs two compiles
// at once), so the vectors are dealt out to copies of this test binary, one
// share each (literalsShard).
func TestLiteralVectors_ReferenceTree(t *testing.T) {
	ref := os.Getenv("GOSCAPE_REF225_DIR")
	if ref == "" {
		t.Skip("GOSCAPE_REF225_DIR not set")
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
