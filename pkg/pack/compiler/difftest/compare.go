package difftest

import (
	"regexp"
	"slices"
	"strings"
)

// Classes of difference Compare reports.
const (
	ClassVerdict   = "VERDICT"    // one accepts what the other rejects or throws on
	ClassSyntaxPos = "SYNTAX-POS" // the first syntax error is somewhere else
	ClassDiag      = "DIAG"       // another diagnostic differs: line, column, kind, text or the place shown
	ClassThrow     = "THROW-TEXT" // both throw, with another message
	ClassWarn      = "WARN"       // both accept, with other diagnostics printed
	ClassCode      = "CODE"       // both accept, the decoded scripts differ
	ClassRaw       = "RAW"        // the decoded scripts are equal and their bytes are not
	ClassPanic     = "GO-PANIC"   // goscape panicked
	ClassHang      = "GO-HANG"    // goscape did not come back
	ClassRefFailed = "REF-FAILED" // the reference did not come back, or died
)

var (
	printedHead = regexp.MustCompile(`^` + regexp.QuoteMeta(SourceName) + `:(\d+:\d+): ([A-Z_]+): `)
	syntaxPos   = regexp.MustCompile(`^\d+:\d+: SYNTAX_ERROR`)
)

// comparable reduces what a diagnostics handler printed to what the two
// compilers are held to. A diagnostic is its line and the lines up to the
// next one (the place shown). Of syntax errors only the first is kept, and
// of it only the position: the wording of a syntax error and how the parser
// goes on after one are the parser generator's.
func comparable(printed []string) (out []string, firstSyntax string) {
	keep := true
	for _, l := range printed {
		if m := printedHead.FindStringSubmatch(l); m != nil {
			if m[2] != "SYNTAX_ERROR" {
				keep = true
			} else if keep = false; firstSyntax == "" {
				firstSyntax = m[1]
				out = append(out, m[1]+": SYNTAX_ERROR")
			}
		}
		if keep {
			out = append(out, l)
		}
	}
	return out, firstSyntax
}

// Compare reports how goscape's result differs from the reference's: one of
// the classes above, or "" when they are the same.
func Compare(ref, got Result) string {
	switch {
	case got.Verdict == Panic:
		return ClassPanic
	case got.Verdict == Hang || got.Verdict == Crash:
		return ClassHang
	case ref.Verdict == Hang || ref.Verdict == Crash:
		return ClassRefFailed
	case ref.Verdict != got.Verdict:
		return ClassVerdict
	}
	refPrinted, refSyntax := comparable(ref.Printed)
	gotPrinted, gotSyntax := comparable(got.Printed)
	switch {
	case refSyntax != gotSyntax:
		return ClassSyntaxPos
	case !slices.Equal(refPrinted, gotPrinted):
		if ref.Verdict == Accept {
			return ClassWarn
		}
		return ClassDiag
	case ref.Verdict == Throw && ref.Thrown != got.Thrown:
		return ClassThrow
	case !slices.Equal(ref.Scripts, got.Scripts):
		return ClassCode
	case !slices.Equal(ref.Raw, got.Raw):
		return ClassRaw
	}
	return ""
}

// Check reports whether goscape's result is what a fixture's vector records
// of the reference's: the verdict; for accept the scripts; for reject every
// diagnostic's position, kind and text — when the first is a syntax error,
// its position, and the diagnostics that are not syntax errors; for throw
// the message.
func Check(v Vector, got Result) bool {
	if got.Verdict != v.Verdict {
		return false
	}
	switch v.Verdict {
	case Accept:
		return slices.Equal(got.Scripts, v.Want)
	case Throw:
		return len(v.Want) == 1 && got.Thrown == v.Want[0]
	}
	reduce := func(diags []string) []string {
		var out []string
		syntax := false
		for _, d := range diags {
			if !syntaxPos.MatchString(d) {
				out = append(out, d)
			} else if !syntax {
				syntax = true
				out = append(out, syntaxPos.FindString(d))
			}
		}
		return out
	}
	return slices.Equal(reduce(got.Diagnostics()), reduce(v.Want))
}

// Fixture is the Want of a vector for the reference's result r.
func Fixture(r Result) []string {
	switch r.Verdict {
	case Accept:
		return r.Scripts
	case Throw:
		return []string{r.Thrown}
	}
	return r.Diagnostics()
}

// Describe prints a vector's source and the two results, for a report of a
// difference.
func Describe(label, src string, ref, got Result) string {
	var b strings.Builder
	b.WriteString(label + "\n")
	for line := range strings.Lines(src) {
		b.WriteString("    > " + line)
	}
	b.WriteString("  reference: " + ref.Verdict + "\n")
	for _, l := range ref.Lines() {
		b.WriteString("    " + l + "\n")
	}
	b.WriteString("  goscape:   " + got.Verdict + "\n")
	for _, l := range got.Lines() {
		b.WriteString("    " + l + "\n")
	}
	return b.String()
}
