package main

import (
	"cmp"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/zsrv/goscape/pkg/pack/compiler/vectors"
)

// A difference is one source the two compilers disagree on.
type difference struct {
	class    string
	ref, got vectors.Vector
}

var (
	position = regexp.MustCompile(`^(?:[^/:]+\.(?:rs2|macro):)?\d+:\d+: `)
	quoted   = regexp.MustCompile(`'[^']*'`)
	number   = regexp.MustCompile(`\d+`)
)

// shape reduces a diagnostic or a throw's message to its wording: no
// position, no quoted names, no numbers.
func shape(line string) string {
	line = position.ReplaceAllString(line, "")
	line = quoted.ReplaceAllString(line, "'…'")
	line = number.ReplaceAllString(line, "N")
	if len(line) > 110 {
		line = line[:110] + "…"
	}
	return line
}

func first(lines []string) string {
	if len(lines) == 0 {
		return "(nothing)"
	}
	if strings.HasPrefix(lines[0], "SCRIPT ") {
		return "(code)"
	}
	return shape(lines[0])
}

// classify names the way got (goscape) differs from ref (the reference), or
// returns "" where they agree on everything compared (vectors.Comparable).
func classify(ref, got vectors.Vector) string {
	switch got.Verdict {
	case vectors.GoPanic, "hang", "crash", "error":
		return fmt.Sprintf("GOSCAPE %s (reference: %s): %s", strings.ToUpper(got.Verdict), ref.Verdict, first(got.Out))
	}
	switch ref.Verdict {
	case vectors.Accept, vectors.Reject, vectors.Throw:
	default:
		return fmt.Sprintf("REFERENCE %s (goscape: %s): %s", strings.ToUpper(ref.Verdict), got.Verdict, first(ref.Out))
	}
	r, g := vectors.Comparable(ref.Verdict, ref.Out), vectors.Comparable(got.Verdict, got.Out)
	if ref.Verdict != got.Verdict {
		return fmt.Sprintf("VERDICT reference %s [%s], goscape %s [%s]", ref.Verdict, first(r), got.Verdict, first(g))
	}
	if slices.Equal(r, g) {
		return ""
	}
	i := 0
	for i < len(r) && i < len(g) && r[i] == g[i] {
		i++
	}
	at := func(lines []string) string {
		if i < len(lines) {
			return first(lines[i:])
		}
		return "(nothing more)"
	}
	kind := "DIAGNOSTIC"
	switch {
	case ref.Verdict == vectors.Throw:
		kind = "THROW TEXT"
	case at(r) == "(code)" && at(g) == "(code)":
		return "CODE"
	case at(r) == at(g):
		kind = "POSITION"
	}
	return fmt.Sprintf("%s reference [%s], goscape [%s]", kind, at(r), at(g))
}

// compare classifies every pair and returns the differences, the number of
// sources compared and the number left out because the reference itself did
// not finish on them.
func compare(ref, got []vectors.Vector) (diffs []difference, compared int, err error) {
	if len(ref) != len(got) {
		return nil, 0, fmt.Errorf("%d reference results, %d goscape results", len(ref), len(got))
	}
	for i := range ref {
		if ref[i].Label != got[i].Label {
			return nil, 0, fmt.Errorf("result %d is %s on the reference side and %s on goscape's", i, ref[i].Label, got[i].Label)
		}
		compared++
		if class := classify(ref[i], got[i]); class != "" {
			diffs = append(diffs, difference{class, ref[i], got[i]})
		}
	}
	return diffs, compared, nil
}

// report prints the differences by class, most frequent first: the count,
// the labels (up to maxLabels) and, for the first `examples` sources of a
// class, the source and what each compiler made of it.
func report(w io.Writer, diffs []difference, compared, examples, maxLabels int) {
	classes := map[string][]difference{}
	for _, d := range diffs {
		classes[d.class] = append(classes[d.class], d)
	}
	names := make([]string, 0, len(classes))
	for name := range classes {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(classes[b]), len(classes[a])), cmp.Compare(a, b))
	})
	fmt.Fprintf(w, "%d sources compared, %d differ, in %d classes\n", compared, len(diffs), len(classes))
	for _, name := range names {
		ds := classes[name]
		labels := make([]string, 0, maxLabels)
		for _, d := range ds[:min(len(ds), maxLabels)] {
			labels = append(labels, d.ref.Label)
		}
		fmt.Fprintf(w, "\n%5d  %s\n       %s\n", len(ds), name, strings.Join(labels, " "))
		for _, d := range ds[:min(len(ds), examples)] {
			fmt.Fprintf(w, "  --- %s\n", d.ref.Label)
			for line := range strings.Lines(d.ref.Src) {
				fmt.Fprintf(w, "    > %s", line)
			}
			fmt.Fprintf(w, "    reference: %s\n", d.ref.Verdict)
			for _, line := range d.ref.Out[:min(len(d.ref.Out), 8)] {
				fmt.Fprintf(w, "      %s\n", clip(line))
			}
			fmt.Fprintf(w, "    goscape:   %s\n", d.got.Verdict)
			for _, line := range d.got.Out[:min(len(d.got.Out), 8)] {
				fmt.Fprintf(w, "      %s\n", clip(line))
			}
		}
	}
}

func clip(line string) string {
	if len(line) > 600 {
		return line[:600] + "…"
	}
	return line
}
