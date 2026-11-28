// Package vectors holds what the compiler comparison (tools/compilerdiff) and
// the compiler's fixture test share: the record of one source and what a
// compiler made of it, the committed fixture's text form, the printed form of
// an emitted script, and the rules by which two results are the same.
package vectors

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/zsrv/goscape/pkg/script"
)

// The verdicts. A compiler accepts a source (it wrote scripts), rejects it
// (it printed an error diagnostic and ended with status 1) or throws (the jar:
// an uncaught exception; goscape: the compile failed with no error diagnostic,
// the error carrying the exception's text). The runner adds PackFail (the
// script index could not be brought up to date, so the compiler never ran),
// Hang (killed after the time limit) and "crash(…)" (anything else).
const (
	Accept   = "accept"
	Reject   = "reject"
	Throw    = "throw"
	PackFail = "packfail"
	Hang     = "hang"
)

// File is one source file of a multi-file source.
type File struct {
	Name string `json:"name"`
	Src  string `json:"src"`
}

// Source is one case: a label and the text of t.rs2 — or, for the cases that
// are about several files, the files (paths below the scripts directory).
type Source struct {
	Label string `json:"label"`
	Src   string `json:"src,omitzero"`
	Files []File `json:"files,omitzero"`
}

// SourceFiles returns the files of s: Files, or the one file t.rs2.
func (s Source) SourceFiles() []File {
	if len(s.Files) > 0 {
		return s.Files
	}
	return []File{{Name: "t.rs2", Src: s.Src}}
}

// Diag is one printed diagnostic. File is the source file's path below the
// scripts directory. Excerpt holds the lines printed under it (the source
// line and the caret), without their "    > " prefix.
type Diag struct {
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Col     int      `json:"col"`
	Kind    string   `json:"kind"`
	Text    string   `json:"text"`
	Excerpt []string `json:"excerpt,omitzero"`
}

// String is the fixture's form of a diagnostic of t.rs2, `line:col: KIND:
// text`; a diagnostic of another file is prefixed with the file.
func (d Diag) String() string {
	s := fmt.Sprintf("%d:%d: %s: %s", d.Line, d.Col, d.Kind, d.Text)
	if d.File != "t.rs2" {
		s = d.File + ":" + s
	}
	return s
}

// Result is what one compiler made of one source.
type Result struct {
	Label   string `json:"label"`
	Verdict string `json:"verdict"`
	Diags   []Diag `json:"diags,omitzero"`
	// Thrown is, for Throw, the exception as `class: message` (the JVM's
	// identity hashes written `@*`); for PackFail, the error.
	Thrown string `json:"thrown,omitzero"`
	// Scripts are the emitted scripts as DumpScripts prints them; Dat and
	// Idx are the SHA-256 of script.dat and script.idx.
	Scripts []string `json:"scripts,omitzero"`
	Dat     string   `json:"dat,omitzero"`
	Idx     string   `json:"idx,omitzero"`
	// Raw is what the compiler printed, cut short; it is for the reader.
	Raw string `json:"raw,omitzero"`
}

var identityHash = regexp.MustCompile(`@[0-9a-f]{3,8}\b`)

// NormalizeHash writes the identity hash the JVM prints for an object, which
// differs from run to run, as `@*`.
func NormalizeHash(s string) string { return identityHash.ReplaceAllString(s, "@*") }

// diagHead matches the first line of a printed diagnostic.
var diagHead = regexp.MustCompile(`^(.*\.rs2):(\d+):(\d+): ([A-Z_]+): (.*)$`)

// ParseDiags reads the diagnostics out of what a compiler printed: each
// `path:line:column: KIND: text` line and the "    > " lines under it. A path
// is cut to what follows scriptsDir.
func ParseDiags(printed, scriptsDir string) []Diag {
	var out []Diag
	scriptsDir = strings.TrimSuffix(scriptsDir, "/") + "/"
	for line := range strings.SplitSeq(printed, "\n") {
		if rest, ok := strings.CutPrefix(line, "    > "); ok || line == "    >" {
			if n := len(out); n > 0 && len(out[n-1].Excerpt) < 2 {
				out[n-1].Excerpt = append(out[n-1].Excerpt, rest)
			}
			continue
		}
		m := diagHead.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		file := m[1]
		if i := strings.LastIndex(file, scriptsDir); i >= 0 {
			file = file[i+len(scriptsDir):]
		}
		ln, _ := strconv.Atoi(m[2])
		col, _ := strconv.Atoi(m[3])
		out = append(out, Diag{File: file, Line: ln, Col: col, Kind: m[4], Text: NormalizeHash(m[5])})
	}
	return out
}

// HasError reports whether a diagnostic of an error kind is among diags.
func HasError(diags []Diag) bool {
	return slices.ContainsFunc(diags, func(d Diag) bool { return d.Kind == "ERROR" || d.Kind == "SYNTAX_ERROR" })
}

// DumpScripts prints the scripts of a script.dat / script.idx pair the way
// the fixture holds them — one line per script: id, name, lookup key,
// parameter types, local and argument counts, line table, `opcode:operand`
// per instruction, switch tables. The `[command,…]` declarations are left
// out. A script that cannot be read back is printed as `UNREADABLE <id>: …`.
func DumpScripts(dat, idx []byte) (out []string) {
	if len(dat) < 8 || len(idx) < 4 {
		return []string{fmt.Sprintf("UNREADABLE: script.dat of %d bytes, script.idx of %d", len(dat), len(idx))}
	}
	entries := int(binary.BigEndian.Uint32(dat))
	pos := 8
	for id := range entries {
		if 8+4*id > len(idx) {
			return append(out, fmt.Sprintf("UNREADABLE %d: script.idx ends", id))
		}
		size := int(binary.BigEndian.Uint32(idx[4+4*id:]))
		if size == 0 {
			continue
		}
		if pos+size > len(dat) {
			return append(out, fmt.Sprintf("UNREADABLE %d: script.dat ends", id))
		}
		line := dumpScript(id, dat[pos:pos+size])
		pos += size
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func dumpScript(id int, data []byte) (line string) {
	defer func() {
		if r := recover(); r != nil {
			line = fmt.Sprintf("UNREADABLE %d: %v", id, r)
		}
	}()
	s, err := script.Decode(data)
	if err != nil {
		return fmt.Sprintf("UNREADABLE %d: %v", id, err)
	}
	if strings.HasPrefix(s.Name, "[command") {
		return ""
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
	line = fmt.Sprintf("SCRIPT %d %s key=%d params=[%s] locals=%d/%d args=%d/%d lines=[%s] :: %s",
		id, s.Name, int32(s.LookupKey), strings.Join(params, ","), s.IntLocalCount, s.StringLocalCount,
		s.IntArgCount, s.StringArgCount, strings.Join(lines, ","), strings.Join(code, " | "))
	if switches.Len() > 0 {
		line += " SWITCH" + switches.String()
	}
	return line
}

// jsQuote prints a script's string operand as the fixture's first dump did:
// Engine-TS ScriptFile.decode reads it one byte per character and
// JSON.stringify quotes it.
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

// Options choose what Compare looks at beyond the fixture's rules.
type Options struct {
	// Bytes also holds the two script.dat / script.idx to the same bytes.
	Bytes bool
	// Excerpts also compares the lines printed under each diagnostic.
	Excerpts bool
}

// Compare names the class of the first difference between the reference's
// result and goscape's, or returns "". What is compared:
//
//   - the verdict;
//   - every diagnostic's file, line, column, kind and text, in order — except
//     that of a syntax error only the position counts (the wording is the
//     parser generator's) and that the syntax errors after a file's first are
//     left out (how a parser recovers is its own);
//   - for a throw, the exception's class and message;
//   - for an accept, the emitted scripts.
func Compare(ref, got Result, opt Options) string {
	if strings.HasPrefix(got.Thrown, "runtime error:") || strings.Contains(got.Thrown, "goroutine ") {
		return "GO-PANIC"
	}
	if got.Verdict == Hang {
		return "GO-HANG"
	}
	if ref.Verdict != got.Verdict {
		return fmt.Sprintf("VERDICT ref=%s go=%s", ref.Verdict, got.Verdict)
	}
	if class := CompareDiags(ref.Diags, got.Diags, opt.Excerpts); class != "" {
		return class
	}
	switch ref.Verdict {
	case Throw, PackFail:
		if ref.Thrown != got.Thrown {
			return "THROW-TEXT"
		}
	case Accept:
		if !slices.Equal(ref.Scripts, got.Scripts) {
			return "CODE"
		}
		if opt.Bytes && (ref.Dat != got.Dat || ref.Idx != got.Idx) {
			return "BYTES"
		}
	}
	return ""
}

// FirstSyntaxOnly drops the syntax errors after each file's first.
func FirstSyntaxOnly(diags []Diag) []Diag {
	seen := map[string]bool{}
	var out []Diag
	for _, d := range diags {
		if d.Kind == "SYNTAX_ERROR" {
			if seen[d.File] {
				continue
			}
			seen[d.File] = true
		}
		out = append(out, d)
	}
	return out
}

// CompareDiags compares two lists of diagnostics by Compare's rules.
func CompareDiags(ref, got []Diag, excerpts bool) string {
	ref, got = FirstSyntaxOnly(ref), FirstSyntaxOnly(got)
	for i := range max(len(ref), len(got)) {
		if i >= len(ref) || i >= len(got) {
			return "DIAG-COUNT"
		}
		r, g := ref[i], got[i]
		syntax := r.Kind == "SYNTAX_ERROR" && g.Kind == "SYNTAX_ERROR"
		switch {
		case r.File != g.File || r.Line != g.Line || r.Col != g.Col:
			if syntax {
				return "SYNTAX-POS"
			}
			return "DIAG-POS"
		case r.Kind != g.Kind:
			return "DIAG-KIND"
		case !syntax && r.Text != g.Text:
			return "DIAG-TEXT"
		case excerpts && !slices.Equal(r.Excerpt, g.Excerpt):
			return "EXCERPT"
		}
	}
	return ""
}

// UnreadableScripts: the vectors whose script the jar itself writes
// unreadable — a string with a character outside the BMP, whose second byte
// is a 0x00 that ends the string early. goscape writes the same bytes, but
// what a decoder makes of the bytes after the early terminator is the
// decoder's own: the fixture's record is Engine-TS ScriptFile.decode's
// reading, and pkg/script.Decode reads one instruction more. For these only
// the verdict is held.
var UnreadableScripts = map[string]bool{"e-s-ret-28": true}

// Record is one vector of the committed fixture: a source and what the
// reference compiler made of it, in the fixture's reduced form. Want holds,
// for accept, the scripts; for reject, the diagnostics; for throw, the one
// line `class: message`.
type Record struct {
	Label    string
	Src      string
	Verdict  string
	TreeOnly bool
	Want     []string
}

// ReadFixture parses vectors.txt:
//
//	### <label>
//	<the source>
//	=== accept | reject | throw [tree]
//	<what followed>
//
// A source the form cannot hold as it is — one that does not end in a line
// end, or has a carriage return, or a line that begins like one of the two
// markers — is written on one line as a Go string literal, and its label line
// is `### <label> quoted`.
func ReadFixture(text string) ([]Record, error) {
	var out []Record
	for rec := range strings.SplitSeq(text, "\n### ") {
		rec = strings.TrimPrefix(rec, "### ")
		if strings.TrimSpace(rec) == "" {
			continue
		}
		head, rest, _ := strings.Cut(rec, "\n")
		label, quoted := strings.CutSuffix(head, " quoted")
		src, result, ok := strings.Cut(rest, "\n=== ")
		if !ok {
			return nil, fmt.Errorf("vector %s has no verdict", label)
		}
		r := Record{Label: label, Src: src + "\n"}
		if quoted {
			s, err := strconv.Unquote(src)
			if err != nil {
				return nil, fmt.Errorf("vector %s: %w", label, err)
			}
			r.Src = s
		}
		verdict, body, _ := strings.Cut(result, "\n")
		r.Verdict, r.TreeOnly = strings.CutSuffix(verdict, " tree")
		for line := range strings.SplitSeq(body, "\n") {
			if line != "" {
				r.Want = append(r.Want, line)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// needsQuoting reports whether the fixture's plain form cannot hold src.
func needsQuoting(src string) bool {
	return !strings.HasSuffix(src, "\n") || strings.Contains(src, "\r") ||
		strings.Contains("\n"+src, "\n### ") || strings.Contains("\n"+src, "\n=== ")
}

// Format writes r as ReadFixture reads it.
func (r Record) Format() string {
	var b strings.Builder
	if needsQuoting(r.Src) {
		fmt.Fprintf(&b, "### %s quoted\n%s\n", r.Label, strconv.Quote(r.Src))
	} else {
		fmt.Fprintf(&b, "### %s\n%s", r.Label, r.Src)
	}
	b.WriteString("=== " + r.Verdict)
	if r.TreeOnly {
		b.WriteString(" tree")
	}
	b.WriteString("\n")
	for _, w := range r.Want {
		b.WriteString(w + "\n")
	}
	return b.String()
}

// FixtureForm reduces a result to what a fixture record holds of it.
func FixtureForm(res Result) (verdict string, want []string) {
	switch res.Verdict {
	case Accept:
		return res.Verdict, slices.Clone(res.Scripts)
	case Throw:
		return res.Verdict, []string{res.Thrown}
	}
	for _, d := range res.Diags {
		want = append(want, d.String())
	}
	return res.Verdict, want
}

var syntaxPos = regexp.MustCompile(`^(\S+\.rs2:)?\d+:\d+: SYNTAX_ERROR`)

// CheckRecord reports whether a result in the fixture's reduced form (see
// FixtureForm) is what the record holds, by Compare's rules: a syntax error
// is held to its position, and only the first one is looked at.
func CheckRecord(r Record, verdict string, got []string) bool {
	if verdict != r.Verdict {
		return false
	}
	if verdict == Accept && UnreadableScripts[r.Label] {
		return true
	}
	if verdict == Reject && len(r.Want) > 0 && syntaxPos.MatchString(r.Want[0]) {
		return len(got) > 0 && syntaxPos.FindString(got[0]) == syntaxPos.FindString(r.Want[0])
	}
	return slices.Equal(got, r.Want)
}
